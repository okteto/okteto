// Copyright 2023 The Okteto Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package deployable

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/divert"
	"github.com/okteto/okteto/pkg/divert/gatewayapi"
	"github.com/okteto/okteto/pkg/divert/istio"
	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
	appsv1 "k8s.io/api/apps/v1"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
)

type fakeKubeConfig struct {
	config      *rest.Config
	errOnModify error
	errRead     error
}

func (f *fakeKubeConfig) Read() (*rest.Config, error) {
	if f.errRead != nil {
		return nil, f.errRead
	}
	return f.config, nil
}

func (fc *fakeKubeConfig) Modify(_ int, _, _ string) error {
	return fc.errOnModify
}

func Test_NewProxy(t *testing.T) {
	dnsErr := &net.DNSError{
		IsNotFound: true,
	}

	tests := []struct {
		expectedErr    error
		portGetter     func(string) (int, error)
		fakeKubeconfig *fakeKubeConfig
		expectedProxy  *Proxy
		name           string
	}{
		{
			name:        "err getting port, DNS not found error",
			portGetter:  func(string) (int, error) { return 0, dnsErr },
			expectedErr: dnsErr,
		},
		{
			name:        "err getting port, any error",
			portGetter:  func(string) (int, error) { return 0, assert.AnError },
			expectedErr: assert.AnError,
		},
		{
			name:       "err reading kubeconfig",
			portGetter: func(string) (int, error) { return 0, nil },
			fakeKubeconfig: &fakeKubeConfig{
				errRead: assert.AnError,
			},
			expectedErr: assert.AnError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewProxy(tt.fakeKubeconfig, tt.portGetter)
			require.Equal(t, tt.expectedProxy, got)
			require.ErrorIs(t, err, tt.expectedErr)
		})
	}
}

func TestDecodeObject_StandardResource_JSON(t *testing.T) {
	// Create a Deployment and encode it as JSON
	deployment := &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			APIVersion: "apps/v1",
			Kind:       "Deployment",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      "test-deployment",
			Namespace: "default",
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: int32Ptr(3),
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": "test"},
			},
			Template: apiv1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{"app": "test"},
				},
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	// Encode as JSON
	encoder := getEncoder("application/json")
	var encoded []byte
	buf := &bytesBuffer{buf: &encoded}
	err := encoder.Encode(deployment, buf)
	require.NoError(t, err)

	// Decode it back
	obj, err := decodeObject(encoded, "application/json")
	require.NoError(t, err)
	require.NotNil(t, obj)

	// Verify it's decoded as a typed Deployment, not unstructured
	decodedDeployment, ok := obj.(*appsv1.Deployment)
	require.True(t, ok, "expected *appsv1.Deployment, got %T", obj)
	assert.Equal(t, "test-deployment", decodedDeployment.Name)
	assert.Equal(t, "default", decodedDeployment.Namespace)
}

func TestDecodeObject_CRD_JSON(t *testing.T) {
	// Create a CRD (External resource) as JSON
	crdJSON := []byte(`{
		"apiVersion": "dev.okteto.com/v1",
		"kind": "External",
		"metadata": {
			"name": "test-external",
			"namespace": "default",
			"labels": {
				"app": "test"
			}
		},
		"spec": {
			"name": "test-external",
			"endpoints": [
				{
					"name": "endpoint1",
					"url": "https://example.com"
				}
			]
		}
	}`)

	// Decode it - should fallback to unstructured since External is not in the standard scheme
	obj, err := decodeObject(crdJSON, "application/json")
	require.NoError(t, err)
	require.NotNil(t, obj)

	// Verify it's decoded as unstructured
	unstructuredObj, ok := obj.(*unstructured.Unstructured)
	require.True(t, ok, "expected *unstructured.Unstructured, got %T", obj)
	assert.Equal(t, "External", unstructuredObj.GetKind())
	assert.Equal(t, "dev.okteto.com/v1", unstructuredObj.GetAPIVersion())
	assert.Equal(t, "test-external", unstructuredObj.GetName())
	assert.Equal(t, "default", unstructuredObj.GetNamespace())
}

func TestDecodeObject_StandardResource_ApplyPatchYAML(t *testing.T) {
	// Create a Deployment as YAML (server-side apply format)
	deploymentYAML := []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deployment
  namespace: default
spec:
  replicas: 3
  selector:
    matchLabels:
      app: test
  template:
    metadata:
      labels:
        app: test
    spec:
      containers:
      - name: nginx
        image: nginx:latest
`)

	// Decode it
	obj, err := decodeObject(deploymentYAML, "application/apply-patch+yaml")
	require.NoError(t, err)
	require.NotNil(t, obj)

	// Verify it's decoded as a typed Deployment
	deployment, ok := obj.(*appsv1.Deployment)
	require.True(t, ok, "expected *appsv1.Deployment, got %T", obj)
	assert.Equal(t, "test-deployment", deployment.Name)
	assert.Equal(t, int32(3), *deployment.Spec.Replicas)
}

func TestDecodeObject_InvalidData(t *testing.T) {
	// Try to decode completely invalid data
	invalidData := []byte("this is not valid kubernetes resource data")

	obj, err := decodeObject(invalidData, "application/json")
	require.Error(t, err)
	require.Nil(t, obj)
	assert.Contains(t, err.Error(), "error decoding object")
}

func TestDecodeObject_EmptyData(t *testing.T) {
	// Try to decode empty data
	obj, err := decodeObject([]byte{}, "application/json")
	require.Error(t, err)
	require.Nil(t, obj)
}

func TestGetEncoder_DifferentContentTypes(t *testing.T) {

	tests := []struct {
		name        string
		contentType string
		expectType  string
	}{
		{
			name:        "JSON encoder",
			contentType: "application/json",
			expectType:  "json",
		},
		{
			name:        "Apply patch YAML encoder",
			contentType: "application/apply-patch+yaml",
			expectType:  "json", // YAML is handled as JSON in K8s
		},
		{
			name:        "Protobuf encoder",
			contentType: "application/vnd.kubernetes.protobuf",
			expectType:  "protobuf",
		},
		{
			name:        "Unknown content type defaults to JSON",
			contentType: "application/unknown",
			expectType:  "json",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			encoder := getEncoder(tt.contentType)
			require.NotNil(t, encoder)

			// Verify we can encode a simple Deployment
			deployment := &appsv1.Deployment{
				TypeMeta: metav1.TypeMeta{
					APIVersion: "apps/v1",
					Kind:       "Deployment",
				},
				ObjectMeta: metav1.ObjectMeta{
					Name: "test",
				},
			}

			var encoded []byte
			buf := &bytesBuffer{buf: &encoded}
			err := encoder.Encode(deployment, buf)
			require.NoError(t, err)
			assert.NotEmpty(t, encoded)
		})
	}
}

// Helper type for testing encoding
type bytesBuffer struct {
	buf *[]byte
}

func (b *bytesBuffer) Write(p []byte) (n int, err error) {
	*b.buf = append(*b.buf, p...)
	return len(p), nil
}

func int32Ptr(i int32) *int32 {
	return &i
}

// TestPartialDeploymentServerSideApply tests that partial objects (minimal YAML)
// can be decoded, modified, and encoded without errors
func TestPartialDeploymentServerSideApply(t *testing.T) {
	// Simulate a very minimal server-side apply payload
	// This is the kind of partial object we might receive in a PATCH request
	partialDeploymentYAML := []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: test-deployment
  namespace: default
`)

	// Step 1: Decode
	obj, err := decodeObject(partialDeploymentYAML, "application/apply-patch+yaml")
	require.NoError(t, err)
	require.NotNil(t, obj)

	deployment, ok := obj.(*appsv1.Deployment)
	require.True(t, ok, "expected *appsv1.Deployment, got %T", obj)
	assert.Equal(t, "test-deployment", deployment.Name)
	assert.Equal(t, "default", deployment.Namespace)

	// Step 2: Modify using Translator
	translator := newTranslator("test-deployer", nil)
	err = translator.Modify(obj, "cindy")
	require.NoError(t, err)

	// Step 3: Verify labels and annotations were added correctly
	// Check metadata labels
	require.NotNil(t, deployment.Labels)
	assert.Equal(t, "test-deployer", deployment.Labels["dev.okteto.com/deployed-by"],
		"deployed-by label should be set in metadata")

	// Check metadata annotations
	require.NotNil(t, deployment.Annotations)
	assert.Equal(t, "true", deployment.Annotations["dev.okteto.com/sample"],
		"sample annotation should be set in metadata")

	// Check template labels
	require.NotNil(t, deployment.Spec.Template.Labels)
	assert.Equal(t, "test-deployer", deployment.Spec.Template.Labels["dev.okteto.com/deployed-by"],
		"deployed-by label should be set in template")

	// Step 4: Encode back
	encoder := getEncoder("application/apply-patch+yaml")
	var encoded []byte
	buf := &bytesBuffer{buf: &encoded}
	err = encoder.Encode(deployment, buf)
	require.NoError(t, err)
	assert.NotEmpty(t, encoded)
}

// Requests going through the proxy must keep the user agent of the client doing them (kubectl, helm, the CLI...),
// so the API server keeps using their field manager. The cluster config has a user agent to ensure it doesn't
// override the one of the incoming request
func TestProxyHandlerKeepsUserAgent(t *testing.T) {
	var receivedUserAgent string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedUserAgent = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	clusterConfig := &rest.Config{
		Host:      upstream.URL,
		UserAgent: "okteto/test",
		TLSClientConfig: rest.TLSClientConfig{
			Insecure: true,
		},
	}
	ph := &proxyHandler{}
	handler, err := ph.getProxyHandler("session-token", clusterConfig)
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/namespaces/test/configmaps", nil)
	req.Header.Set("Authorization", "Bearer session-token")
	req.Header.Set("User-Agent", "kubectl/v1.34.0 (darwin/arm64) kubernetes/abcdef")
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "kubectl/v1.34.0 (darwin/arm64) kubernetes/abcdef", receivedUserAgent)
}

// virtualServiceUpstream is the cluster that a proxy handler forwards to: it keeps the last request it received
type virtualServiceUpstream struct {
	server        *httptest.Server
	body          string
	contentLength int64
}

// newVirtualServiceUpstream returns a cluster, and the request handler of a proxy with the given divert driver that
// forwards to it
func newVirtualServiceUpstream(t *testing.T, driver divert.Driver) (*virtualServiceUpstream, http.Handler) {
	t.Helper()

	upstream := &virtualServiceUpstream{}
	upstream.server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		upstream.body = string(body)
		upstream.contentLength = r.ContentLength
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.server.Close)

	ph := &proxyHandler{translator: newTranslator("test", driver)}
	handler, err := ph.getProxyHandler("session-token", &rest.Config{
		Host:            upstream.server.URL,
		TLSClientConfig: rest.TLSClientConfig{Insecure: true},
	})
	require.NoError(t, err)
	return upstream, handler
}

// newVirtualServiceRequest returns a request of a client of the proxy to a virtual service
func newVirtualServiceRequest(method, path, contentType, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer session-token")
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return req
}

const (
	virtualServicesTestPath = "/apis/networking.istio.io/v1/namespaces/cindy/virtualservices"
	// A route with a field that the typed virtual service of the CLI may not know
	virtualServiceTestRoutes = `[{"name":"api","mirrors":[{"destination":{"host":"shadow"}}],"route":[{"destination":{"host":"api"}}]}]`
	// The same route with the divert header of the namespace "cindy"
	virtualServiceTestDivertedRoutes = `[{"name":"api","headers":{"request":{"add":{"baggage":"okteto-divert=cindy"}}},"mirrors":[{"destination":{"host":"shadow"}}],"route":[{"destination":{"host":"api"}}]}]`
)

// A client-side apply updates a virtual service with a merge patch: the cluster gets it with the divert header
func TestProxyHandlerDivertsVirtualServiceMergePatch(t *testing.T) {
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
	upstream, handler := newVirtualServiceUpstream(t, driver)
	patch := `{"metadata":{"annotations":{"team":"api"}},"spec":{"gateways":null,"http":` + virtualServiceTestRoutes + `}}`
	req := newVirtualServiceRequest(http.MethodPatch, virtualServicesTestPath+"/api", "application/merge-patch+json", patch)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"metadata":{"annotations":{"team":"api"}},"spec":{"gateways":null,"http":`+virtualServiceTestDivertedRoutes+`}}`, upstream.body)
	require.Greater(t, len(upstream.body), len(patch))
	require.Equal(t, int64(len(upstream.body)), upstream.contentLength)
}

func TestProxyHandlerKeepsVirtualServiceMergePatchWithoutDivert(t *testing.T) {
	upstream, handler := newVirtualServiceUpstream(t, nil)
	patch := `{"spec":{"http":` + virtualServiceTestRoutes + `}}`
	req := newVirtualServiceRequest(http.MethodPatch, virtualServicesTestPath+"/api", "application/merge-patch+json", patch)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, patch, upstream.body)
	require.Equal(t, int64(len(patch)), upstream.contentLength)
}

// Helm 3 creates a virtual service with a POST, Helm 4 with a server-side apply, and "kubectl replace" updates it with a
// PUT: all of them get the divert header, also if only the path of the request has the namespace
func TestProxyHandlerDivertsVirtualService(t *testing.T) {
	const (
		metadata                 = `{"name":"api","namespace":"cindy"}`
		metadataWithoutNamespace = `{"name":"api"}`
	)
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		metadata    string
	}{
		{
			name:        "create",
			method:      http.MethodPost,
			path:        virtualServicesTestPath,
			contentType: "application/json",
			metadata:    metadata,
		},
		{
			name:        "create without namespace in the object",
			method:      http.MethodPost,
			path:        virtualServicesTestPath,
			contentType: "application/json",
			metadata:    metadataWithoutNamespace,
		},
		{
			name:        "update",
			method:      http.MethodPut,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/json",
			metadata:    metadata,
		},
		{
			name:        "server-side apply",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/apply-patch+yaml",
			metadata:    metadata,
		},
		{
			name:        "server-side apply without namespace in the object",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/apply-patch+yaml",
			metadata:    metadataWithoutNamespace,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
			upstream, handler := newVirtualServiceUpstream(t, driver)
			virtualService := `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":` + tt.metadata + `,"spec":{"hosts":["api"],"http":` + virtualServiceTestRoutes + `}}`
			req := newVirtualServiceRequest(tt.method, tt.path, tt.contentType, virtualService)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			sent := &unstructured.Unstructured{}
			require.NoError(t, yaml.Unmarshal([]byte(upstream.body), &sent.Object))
			routes, err := json.Marshal(sent.Object["spec"].(map[string]interface{})["http"])
			require.NoError(t, err)
			require.JSONEq(t, virtualServiceTestDivertedRoutes, string(routes))
			require.Equal(t, int64(len(upstream.body)), upstream.contentLength)
		})
	}
}

func TestIsVirtualServiceMergePatch(t *testing.T) {
	const virtualServicePath = "/apis/networking.istio.io/v1/namespaces/cindy/virtualservices/api"
	tests := []struct {
		name        string
		method      string
		contentType string
		path        string
		expected    bool
	}{
		{
			name:        "merge patch of a virtual service",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        virtualServicePath,
			expected:    true,
		},
		{
			name:        "merge patch of a virtual service of another version",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        "/apis/networking.istio.io/v1beta1/namespaces/cindy/virtualservices/api",
			expected:    true,
		},
		{
			name:        "server-side apply of a virtual service",
			method:      http.MethodPatch,
			contentType: "application/apply-patch+yaml",
			path:        virtualServicePath,
			expected:    false,
		},
		{
			name:        "json patch of a virtual service",
			method:      http.MethodPatch,
			contentType: "application/json-patch+json",
			path:        virtualServicePath,
			expected:    false,
		},
		{
			name:        "update of a virtual service",
			method:      http.MethodPut,
			contentType: "application/json",
			path:        virtualServicePath,
			expected:    false,
		},
		{
			name:        "merge patch of the status of a virtual service",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        virtualServicePath + "/status",
			expected:    false,
		},
		{
			name:        "merge patch of a destination rule",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        "/apis/networking.istio.io/v1/namespaces/cindy/destinationrules/api",
			expected:    false,
		},
		{
			name:        "merge patch of a virtual service of another group",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        "/apis/example.com/v1/namespaces/cindy/virtualservices/api",
			expected:    false,
		},
		{
			name:        "merge patch of a deployment",
			method:      http.MethodPatch,
			contentType: "application/merge-patch+json",
			path:        "/apis/apps/v1/namespaces/cindy/deployments/api",
			expected:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(tt.method, tt.path, nil)
			r.Header.Set("Content-Type", tt.contentType)

			assert.Equal(t, tt.expected, isVirtualServiceMergePatch(r))
		})
	}
}

// A route with a value that no Istio API that the CLI knows has, as a value added by a later Istio, doesn't keep the
// routes of its virtual service from getting the divert header
func TestProxyHandlerDivertsVirtualServiceWithUnknownValues(t *testing.T) {
	routes := `[{"name":"old","redirect":{"uri":"/new","derivePort":"FROM_FORWARDED_PORT"}},{"name":"app","route":[{"destination":{"host":"web"}}]}]`
	divertedRoutes := `[{"name":"old","headers":{"request":{"add":{"baggage":"okteto-divert=cindy"}}},"redirect":{"uri":"/new","derivePort":"FROM_FORWARDED_PORT"}},{"name":"app","headers":{"request":{"add":{"baggage":"okteto-divert=cindy"}}},"route":[{"destination":{"host":"web"}}]}]`
	virtualService := `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":{"name":"api","namespace":"cindy"},"spec":{"hosts":["api"],"http":` + routes + `}}`
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
	}{
		{
			name:        "create",
			method:      http.MethodPost,
			path:        virtualServicesTestPath,
			contentType: "application/json",
			body:        virtualService,
		},
		{
			name:        "server-side apply",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/apply-patch+yaml",
			body:        virtualService,
		},
		{
			name:        "merge patch",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/merge-patch+json",
			body:        `{"spec":{"http":` + routes + `}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
			upstream, handler := newVirtualServiceUpstream(t, driver)
			req := newVirtualServiceRequest(tt.method, tt.path, tt.contentType, tt.body)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			sent := &unstructured.Unstructured{}
			require.NoError(t, yaml.Unmarshal([]byte(upstream.body), &sent.Object))
			sentRoutes, err := json.Marshal(sent.Object["spec"].(map[string]interface{})["http"])
			require.NoError(t, err)
			require.JSONEq(t, divertedRoutes, string(sentRoutes))
			require.Equal(t, int64(len(upstream.body)), upstream.contentLength)
		})
	}
}

// A virtual service of another namespace doesn't get the divert header: its requests are not only the ones of the
// developer, and the header would send the ones of everybody to the services that the developer diverts
func TestProxyHandlerDoesntDivertVirtualServiceOfAnotherNamespace(t *testing.T) {
	const otherNamespacePath = "/apis/networking.istio.io/v1/namespaces/staging/virtualservices"
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
	}{
		{
			name:        "create",
			method:      http.MethodPost,
			path:        otherNamespacePath,
			contentType: "application/json",
			body:        `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":{"name":"api","namespace":"staging"},"spec":{"hosts":["api"],"http":` + virtualServiceTestRoutes + `}}`,
		},
		{
			name:        "create without the namespace in the object",
			method:      http.MethodPost,
			path:        otherNamespacePath,
			contentType: "application/json",
			body:        `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":{"name":"api"},"spec":{"hosts":["api"],"http":` + virtualServiceTestRoutes + `}}`,
		},
		{
			name:        "server-side apply",
			method:      http.MethodPatch,
			path:        otherNamespacePath + "/api",
			contentType: "application/apply-patch+yaml",
			body:        `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":{"name":"api","namespace":"staging"},"spec":{"hosts":["api"],"http":` + virtualServiceTestRoutes + `}}`,
		},
		{
			name:        "merge patch",
			method:      http.MethodPatch,
			path:        otherNamespacePath + "/api",
			contentType: "application/merge-patch+json",
			body:        `{"spec":{"http":` + virtualServiceTestRoutes + `}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
			upstream, handler := newVirtualServiceUpstream(t, driver)
			req := newVirtualServiceRequest(tt.method, tt.path, tt.contentType, tt.body)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			sent := &unstructured.Unstructured{}
			require.NoError(t, yaml.Unmarshal([]byte(upstream.body), &sent.Object))
			routes, err := json.Marshal(sent.Object["spec"].(map[string]interface{})["http"])
			require.NoError(t, err)
			require.JSONEq(t, virtualServiceTestRoutes, string(routes))
		})
	}
}

func TestRequestNamespace(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		expected string
	}{
		{name: "core resource", path: "/api/v1/namespaces/cindy/configmaps/app", expected: "cindy"},
		{name: "core collection", path: "/api/v1/namespaces/cindy/configmaps", expected: "cindy"},
		{name: "group resource", path: "/apis/networking.istio.io/v1/namespaces/cindy/virtualservices/api", expected: "cindy"},
		{name: "group collection", path: "/apis/networking.istio.io/v1/namespaces/cindy/virtualservices", expected: "cindy"},
		{name: "namespace", path: "/api/v1/namespaces/cindy", expected: ""},
		{name: "cluster resource", path: "/apis/rbac.authorization.k8s.io/v1/clusterroles/admin", expected: ""},
		{name: "not the Kubernetes API", path: "/version", expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			require.Equal(t, tt.expected, requestNamespace(req))
		})
	}
}

// A route whose headers, or the request or added headers within them, are null gets the divert header as one without
// them
func TestProxyHandlerDivertsVirtualServiceRoutesWithNullHeaders(t *testing.T) {
	routes := `[{"name":"a","headers":null,"route":[{"destination":{"host":"web"}}]},{"name":"b","headers":{"request":null},"route":[{"destination":{"host":"web"}}]},{"name":"c","headers":{"request":{"add":null}},"route":[{"destination":{"host":"web"}}]},{"name":"d","route":[{"destination":{"host":"web"}}]}]`
	divertHeaders := `{"request":{"add":{"baggage":"okteto-divert=cindy"}}}`
	divertedRoutes := `[{"name":"a","headers":` + divertHeaders + `,"route":[{"destination":{"host":"web"}}]},{"name":"b","headers":` + divertHeaders + `,"route":[{"destination":{"host":"web"}}]},{"name":"c","headers":` + divertHeaders + `,"route":[{"destination":{"host":"web"}}]},{"name":"d","headers":` + divertHeaders + `,"route":[{"destination":{"host":"web"}}]}]`
	virtualService := `{"apiVersion":"networking.istio.io/v1","kind":"VirtualService","metadata":{"name":"api","namespace":"cindy"},"spec":{"hosts":["api"],"http":` + routes + `}}`
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
	}{
		{
			name:        "create",
			method:      http.MethodPost,
			path:        virtualServicesTestPath,
			contentType: "application/json",
			body:        virtualService,
		},
		{
			name:        "server-side apply",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/apply-patch+yaml",
			body:        virtualService,
		},
		{
			name:        "merge patch",
			method:      http.MethodPatch,
			path:        virtualServicesTestPath + "/api",
			contentType: "application/merge-patch+json",
			body:        `{"spec":{"http":` + routes + `}}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
			upstream, handler := newVirtualServiceUpstream(t, driver)
			req := newVirtualServiceRequest(tt.method, tt.path, tt.contentType, tt.body)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			sent := &unstructured.Unstructured{}
			require.NoError(t, yaml.Unmarshal([]byte(upstream.body), &sent.Object))
			sentRoutes, err := json.Marshal(sent.Object["spec"].(map[string]interface{})["http"])
			require.NoError(t, err)
			require.JSONEq(t, divertedRoutes, string(sentRoutes))
		})
	}
}

// The HTTPRoutes of the developer namespace get the divert header annotation, also when a client-side apply updates
// them with a merge patch, which an HTTPRoute that existed before the manifest had a divert section only gets. The ones
// of another namespace are sent as they are
func TestProxyHandlerDivertsHTTPRoutesOfTheDeveloperNamespace(t *testing.T) {
	httpRoute := func(namespace string) string {
		return `{"apiVersion":"gateway.networking.k8s.io/v1","kind":"HTTPRoute","metadata":{"name":"web","namespace":"` + namespace + `"},"spec":{"hostnames":["web.example.com"]}}`
	}
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
		expected    map[string]interface{}
	}{
		{
			name:        "create",
			method:      http.MethodPost,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes",
			contentType: "application/json",
			body:        httpRoute("cindy"),
			expected:    map[string]interface{}{model.OktetoDivertHeaderAnnotation: "cindy", model.OktetoSampleAnnotation: "true"},
		},
		{
			name:        "merge patch",
			method:      http.MethodPatch,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web",
			contentType: "application/merge-patch+json",
			body:        `{"metadata":{"annotations":{"team":"web"}},"spec":{"hostnames":["web.example.com"]}}`,
			expected:    map[string]interface{}{model.OktetoDivertHeaderAnnotation: "cindy", "team": "web"},
		},
		{
			name:        "merge patch without annotations",
			method:      http.MethodPatch,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web",
			contentType: "application/merge-patch+json",
			body:        `{"spec":{"hostnames":["web.example.com"]}}`,
			expected:    map[string]interface{}{model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			// null is how a merge patch removes an annotation
			name:        "merge patch that removes an annotation",
			method:      http.MethodPatch,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web",
			contentType: "application/merge-patch+json",
			body:        `{"metadata":{"annotations":{"old":null,"team":"web"}},"spec":{"hostnames":["web.example.com"]}}`,
			expected:    map[string]interface{}{model.OktetoDivertHeaderAnnotation: "cindy", "old": nil, "team": "web"},
		},
		{
			name:        "merge patch that removes the annotations",
			method:      http.MethodPatch,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web",
			contentType: "application/merge-patch+json",
			body:        `{"metadata":{"annotations":null},"spec":{"hostnames":["web.example.com"]}}`,
			expected:    map[string]interface{}{model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			name:        "create in another namespace",
			method:      http.MethodPost,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/staging/httproutes",
			contentType: "application/json",
			body:        httpRoute("staging"),
			expected:    map[string]interface{}{model.OktetoSampleAnnotation: "true"},
		},
		{
			name:        "merge patch in another namespace",
			method:      http.MethodPatch,
			path:        "/apis/gateway.networking.k8s.io/v1/namespaces/staging/httproutes/web",
			contentType: "application/merge-patch+json",
			body:        `{"metadata":{"annotations":{"team":"web"}},"spec":{"hostnames":["web.example.com"]}}`,
			expected:    map[string]interface{}{"team": "web"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			driver := gatewayapi.New(&model.DivertDeploy{
				Driver:   constants.OktetoDivertGatewayAPIDriver,
				Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
			}, "test", "cindy", nil)
			upstream, handler := newVirtualServiceUpstream(t, driver)
			req := newVirtualServiceRequest(tt.method, tt.path, tt.contentType, tt.body)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			sent := &unstructured.Unstructured{}
			require.NoError(t, yaml.Unmarshal([]byte(upstream.body), &sent.Object))
			annotations, _, err := unstructured.NestedMap(sent.Object, "metadata", "annotations")
			require.NoError(t, err)
			require.Equal(t, tt.expected, annotations)
			require.Equal(t, []interface{}{"web.example.com"}, sent.Object["spec"].(map[string]interface{})["hostnames"])
			require.Equal(t, int64(len(upstream.body)), upstream.contentLength)
		})
	}
}

func TestIsHTTPRouteMergePatch(t *testing.T) {
	tests := []struct {
		name        string
		method      string
		path        string
		contentType string
		expected    bool
	}{
		{name: "merge patch", method: http.MethodPatch, path: "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web", contentType: "application/merge-patch+json", expected: true},
		{name: "server-side apply", method: http.MethodPatch, path: "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes/web", contentType: "application/apply-patch+yaml", expected: false},
		{name: "create", method: http.MethodPost, path: "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/httproutes", contentType: "application/merge-patch+json", expected: false},
		{name: "other resource of the group", method: http.MethodPatch, path: "/apis/gateway.networking.k8s.io/v1/namespaces/cindy/grpcroutes/web", contentType: "application/merge-patch+json", expected: false},
		{name: "virtual service", method: http.MethodPatch, path: "/apis/networking.istio.io/v1/namespaces/cindy/virtualservices/web", contentType: "application/merge-patch+json", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			req.Header.Set("Content-Type", tt.contentType)
			require.Equal(t, tt.expected, isHTTPRouteMergePatch(req))
		})
	}
}
