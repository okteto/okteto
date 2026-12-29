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

package istio

import (
	"context"
	"os"
	"testing"

	"github.com/okteto/okteto/pkg/k8s/virtualservices"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/types"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8sTypes "k8s.io/apimachinery/pkg/types"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8sTesting "k8s.io/client-go/testing"
)

func TestMain(m *testing.M) {
	okteto.CurrentStore = &okteto.ContextStore{
		Contexts: map[string]*okteto.Context{
			"test": {},
		},
		CurrentContext: "test",
	}
	okteto.AddOktetoContext("test", &types.User{Registry: "registry.demo.okteto.dev"}, "okteto", "cindy")
	os.Exit(m.Run())
}

// newTestVirtualService returns a virtual service of the shared namespace as the cluster returns it. Its route has
// fields that a typed virtual service may not know: the ones added to Istio after the version of its API that the
// CLI is built with, and one that no version knows
func newTestVirtualService(namespace, destination string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "networking.istio.io/v1beta1",
			"kind":       "VirtualService",
			"metadata": map[string]interface{}{
				"name":            "service-a",
				"namespace":       namespace,
				"uid":             "d2d0a2a3-6c5e-4c0c-9a54-1c9d5e2f6b11",
				"resourceVersion": "version",
				"labels":          map[string]interface{}{"l1": "v1"},
				"annotations":     map[string]interface{}{"a1": "v1"},
			},
			"spec": map[string]interface{}{
				"gateways": []interface{}{"ingress-http"},
				"hosts":    []interface{}{"service-a.staging.svc.cluster.local", "service-a.staging.com"},
				"tls":      []interface{}{map[string]interface{}{"route": []interface{}{}}},
				"http": []interface{}{
					map[string]interface{}{
						"name":  "ingress-gateway-http-app-service",
						"match": []interface{}{map[string]interface{}{"gateways": []interface{}{"ingress-http"}, "port": int64(80)}},
						"route": []interface{}{
							map[string]interface{}{
								"destination": map[string]interface{}{
									"host":   destination,
									"port":   map[string]interface{}{"number": int64(80)},
									"subset": "stable",
								},
								"weight": int64(100),
							},
						},
						"mirrors": []interface{}{
							map[string]interface{}{"destination": map[string]interface{}{"host": "shadow"}},
						},
						"rewrite":             map[string]interface{}{"uriRegexRewrite": map[string]interface{}{"match": "^/v1/(.*)$", "rewrite": "/$1"}},
						"fieldOfAFutureIstio": map[string]interface{}{"enabled": true},
					},
				},
			},
		},
	}
}

// newTestDivertedHost returns the copy that the developer namespace "cindy" gets of the virtual service of
// newTestVirtualService, with the given destination
func newTestDivertedHost(destination string) *unstructured.Unstructured {
	result := newTestVirtualService("cindy", destination)
	result.SetLabels(map[string]string{
		"l1":                             "v1",
		model.DeployedByLabel:            "test",
		model.OktetoAutoCreateAnnotation: "true",
	})
	unstructured.RemoveNestedField(result.Object, "metadata", "uid")
	unstructured.RemoveNestedField(result.Object, "metadata", "resourceVersion")
	spec := result.Object["spec"].(map[string]interface{})
	delete(spec, "tls")
	spec["hosts"] = []interface{}{"service-a-cindy.demo.okteto.dev", "service-a.cindy.svc.cluster.local"}
	route := spec["http"].([]interface{})[0].(map[string]interface{})
	route["headers"] = map[string]interface{}{
		"request": map[string]interface{}{"add": map[string]interface{}{"baggage": "okteto-divert=cindy"}},
	}
	route["mirrors"] = []interface{}{
		map[string]interface{}{"destination": map[string]interface{}{"host": "shadow.staging.svc.cluster.local"}},
	}
	return result
}

// newTestDriver returns a driver of the developer namespace "cindy", and the client of a cluster with the given
// virtual services
func newTestDriver(divert model.DivertDeploy, virtualServices ...*unstructured.Unstructured) (*Driver, *dynamicfake.FakeDynamicClient) {
	objects := make([]runtime.Object, 0, len(virtualServices))
	for _, vs := range virtualServices {
		objects = append(objects, vs)
	}
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
		runtime.NewScheme(),
		map[schema.GroupVersionResource]string{virtualservices.Resource: "VirtualServiceList"},
		objects...,
	)
	return New(&divert, "test", "cindy", nil, client), client
}

// writes returns what a client sent to the cluster to change it
func writes(client *dynamicfake.FakeDynamicClient) []k8sTesting.Action {
	result := []k8sTesting.Action{}
	for _, action := range client.Actions() {
		if action.GetVerb() != "get" {
			result = append(result, action)
		}
	}
	return result
}

func Test_divertAnnotationPatch(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})

	patch, err := d.divertAnnotationPatch([]string{"route-a", "route-b"})

	require.NoError(t, err)
	require.JSONEq(t, `{"metadata":{"annotations":{"divert.okteto.com/2615052508acbfaddeba0eeded4131631ea31a02":"{\"namespace\":\"cindy\",\"routes\":[\"route-a\",\"route-b\"]}"}}}`, string(patch))
}

func Test_divertAnnotationPatch_AllRoutes(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})

	patch, err := d.divertAnnotationPatch(nil)

	require.NoError(t, err)
	require.JSONEq(t, `{"metadata":{"annotations":{"divert.okteto.com/2615052508acbfaddeba0eeded4131631ea31a02":"{\"namespace\":\"cindy\"}"}}}`, string(patch))
}

func Test_restoreAnnotationPatch(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})

	patch, err := d.restoreAnnotationPatch()

	require.NoError(t, err)
	require.JSONEq(t, `{"metadata":{"annotations":{"divert.okteto.com/2615052508acbfaddeba0eeded4131631ea31a02":null,"divert.okteto.com/cindy-test":null}}}`, string(patch))
}

func Test_translateDivertHost(t *testing.T) {
	tests := []struct {
		name                string
		destination         string
		expectedDestination string
	}{
		{
			name:                "service of the same namespace",
			destination:         "service-a",
			expectedDestination: "service-a.staging.svc.cluster.local",
		},
		{
			name:                "service of another namespace",
			destination:         "service-a.staging2.svc.cluster.local",
			expectedDestination: "service-a.staging2.svc.cluster.local",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := newTestDriver(model.DivertDeploy{})
			vs := newTestVirtualService("staging", tt.destination)
			original := vs.DeepCopy()

			result, err := d.translateDivertHost(vs)

			require.NoError(t, err)
			// Every field is kept, also the ones that a typed virtual service doesn't know
			require.Equal(t, newTestDivertedHost(tt.expectedDestination).Object, result.Object)
			require.Equal(t, original.Object, vs.Object)
		})
	}
}

func Test_translateDivertHost_WithoutRoutes(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})
	vs := newTestVirtualService("staging", "service-a")
	unstructured.RemoveNestedField(vs.Object, "spec", "http")

	result, err := d.translateDivertHost(vs)

	require.NoError(t, err)
	require.NotContains(t, result.Object["spec"], "http")
	require.Equal(t, "cindy", result.GetNamespace())
}

func Test_translateDivertHost_KeepsTheHeadersOfTheRoute(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})
	vs := newTestVirtualService("staging", "service-a")
	route := vs.Object["spec"].(map[string]interface{})["http"].([]interface{})[0].(map[string]interface{})
	route["headers"] = map[string]interface{}{
		"request":  map[string]interface{}{"add": map[string]interface{}{"x-team": "api", "baggage": "team=api"}},
		"response": map[string]interface{}{"remove": []interface{}{"x-internal"}},
	}

	result, err := d.translateDivertHost(vs)

	require.NoError(t, err)
	routes, _, err := unstructured.NestedSlice(result.Object, "spec", "http")
	require.NoError(t, err)
	require.Equal(t, map[string]interface{}{
		"request":  map[string]interface{}{"add": map[string]interface{}{"x-team": "api", "baggage": "team=api,okteto-divert=cindy"}},
		"response": map[string]interface{}{"remove": []interface{}{"x-internal"}},
	}, routes[0].(map[string]interface{})["headers"])
}

func Test_qualifyDestinations(t *testing.T) {
	destination := func(host string) map[string]interface{} {
		return map[string]interface{}{"destination": map[string]interface{}{"host": host}}
	}
	tests := []struct {
		name     string
		route    map[string]interface{}
		expected map[string]interface{}
	}{
		{
			name:     "routes",
			route:    map[string]interface{}{"route": []interface{}{destination("api"), destination("api.other.svc.cluster.local")}},
			expected: map[string]interface{}{"route": []interface{}{destination("api.staging.svc.cluster.local"), destination("api.other.svc.cluster.local")}},
		},
		{
			name:     "mirrors",
			route:    map[string]interface{}{"mirrors": []interface{}{destination("shadow"), destination("shadow.other.svc.cluster.local")}},
			expected: map[string]interface{}{"mirrors": []interface{}{destination("shadow.staging.svc.cluster.local"), destination("shadow.other.svc.cluster.local")}},
		},
		{
			name:     "single mirror",
			route:    map[string]interface{}{"mirror": map[string]interface{}{"host": "shadow", "subset": "v2"}},
			expected: map[string]interface{}{"mirror": map[string]interface{}{"host": "shadow.staging.svc.cluster.local", "subset": "v2"}},
		},
		{
			name:     "single mirror to another namespace",
			route:    map[string]interface{}{"mirror": map[string]interface{}{"host": "shadow.other.svc.cluster.local"}},
			expected: map[string]interface{}{"mirror": map[string]interface{}{"host": "shadow.other.svc.cluster.local"}},
		},
		{
			name:     "null mirrors",
			route:    map[string]interface{}{"mirror": nil, "mirrors": nil},
			expected: map[string]interface{}{"mirror": nil, "mirrors": nil},
		},
		{
			name:     "no destinations",
			route:    map[string]interface{}{"redirect": map[string]interface{}{"uri": "/new"}},
			expected: map[string]interface{}{"redirect": map[string]interface{}{"uri": "/new"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := qualifyDestinations(tt.route, "staging")

			require.NoError(t, err)
			require.Equal(t, tt.expected, tt.route)
		})
	}
}

func Test_addDivertToBaggage(t *testing.T) {
	tests := []struct {
		name     string
		baggage  string
		expected string
	}{
		{name: "empty", baggage: "", expected: "okteto-divert=cindy"},
		{name: "other member", baggage: "team=api", expected: "team=api,okteto-divert=cindy"},
		{name: "members with spaces and properties", baggage: "team=api;ttl=1 , region=eu", expected: "team=api;ttl=1,region=eu,okteto-divert=cindy"},
		{name: "already diverted", baggage: "team=api,okteto-divert=cindy", expected: "team=api,okteto-divert=cindy"},
		{name: "diverted to another namespace", baggage: "okteto-divert = dave,team=api", expected: "team=api,okteto-divert=cindy"},
		{name: "similar key", baggage: "x-okteto-divert=dave", expected: "x-okteto-divert=dave,okteto-divert=cindy"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, _ := newTestDriver(model.DivertDeploy{})

			require.Equal(t, tt.expected, d.addDivertToBaggage(tt.baggage))
		})
	}
}

func Test_translateDivertHost_InvalidRoutes(t *testing.T) {
	d, _ := newTestDriver(model.DivertDeploy{})
	vs := newTestVirtualService("staging", "service-a")
	vs.Object["spec"].(map[string]interface{})["http"] = "not-a-list"

	_, err := d.translateDivertHost(vs)

	require.ErrorContains(t, err, "could not read the routes of virtual service 'staging/service-a'")
}

// The shared virtual service is not sent to the cluster: only its divert annotation is
func TestDeploy_VirtualService(t *testing.T) {
	divert := model.DivertDeploy{VirtualServices: []model.DivertVirtualService{{Name: "service-a", Namespace: "staging", Routes: []string{"route-a"}}}}
	d, client := newTestDriver(divert, newTestVirtualService("staging", "service-a"))
	expectedPatch, err := d.divertAnnotationPatch([]string{"route-a"})
	require.NoError(t, err)

	err = d.Deploy(context.Background())

	require.NoError(t, err)
	require.Equal(t, []k8sTesting.Action{
		k8sTesting.NewPatchAction(virtualservices.Resource, "staging", "service-a", k8sTypes.MergePatchType, expectedPatch),
	}, client.Actions())
	vs, err := virtualservices.Get(context.Background(), "service-a", "staging", client)
	require.NoError(t, err)
	expected := newTestVirtualService("staging", "service-a")
	expected.SetAnnotations(map[string]string{
		"a1":                        "v1",
		d.getDivertAnnotationName(): `{"namespace":"cindy","routes":["route-a"]}`,
	})
	require.Equal(t, expected.Object, vs.Object)
}

func TestDeploy_VirtualServiceNotFound(t *testing.T) {
	divert := model.DivertDeploy{VirtualServices: []model.DivertVirtualService{{Name: "service-a", Namespace: "staging"}}}
	d, _ := newTestDriver(divert)

	err := d.Deploy(context.Background())

	require.True(t, k8sErrors.IsNotFound(err))
}

func TestDestroy_VirtualService(t *testing.T) {
	divert := model.DivertDeploy{VirtualServices: []model.DivertVirtualService{{Name: "service-a", Namespace: "staging"}}}
	d, _ := newTestDriver(divert)
	diverted := newTestVirtualService("staging", "service-a")
	diverted.SetAnnotations(map[string]string{
		"a1":                                  "v1",
		d.getDivertAnnotationName():           `{"namespace":"cindy"}`,
		d.getDeprecatedDivertAnnotationName(): `{"namespace":"cindy"}`,
	})
	d, client := newTestDriver(divert, diverted)
	expectedPatch, err := d.restoreAnnotationPatch()
	require.NoError(t, err)

	err = d.Destroy(context.Background())

	require.NoError(t, err)
	require.Equal(t, []k8sTesting.Action{
		k8sTesting.NewPatchAction(virtualservices.Resource, "staging", "service-a", k8sTypes.MergePatchType, expectedPatch),
	}, client.Actions())
	vs, err := virtualservices.Get(context.Background(), "service-a", "staging", client)
	require.NoError(t, err)
	require.Equal(t, newTestVirtualService("staging", "service-a").Object, vs.Object)
}

func TestDestroy_VirtualServiceNotFound(t *testing.T) {
	divert := model.DivertDeploy{VirtualServices: []model.DivertVirtualService{{Name: "service-a", Namespace: "staging"}}}
	d, _ := newTestDriver(divert)

	err := d.Destroy(context.Background())

	require.True(t, k8sErrors.IsNotFound(err))
}

func TestDeploy_Host(t *testing.T) {
	divert := model.DivertDeploy{Hosts: []model.DivertHost{{VirtualService: "service-a", Namespace: "staging"}}}
	d, client := newTestDriver(divert, newTestVirtualService("staging", "service-a"))

	err := d.Deploy(context.Background())

	require.NoError(t, err)
	expected := newTestDivertedHost("service-a.staging.svc.cluster.local")
	require.Equal(t, []k8sTesting.Action{
		k8sTesting.NewCreateAction(virtualservices.Resource, "cindy", expected),
	}, writes(client))
	shared, err := virtualservices.Get(context.Background(), "service-a", "staging", client)
	require.NoError(t, err)
	require.Equal(t, newTestVirtualService("staging", "service-a").Object, shared.Object)
}

// The copy of a previous deploy is updated with the virtual service of the shared namespace as it is now
func TestDeploy_HostAlreadyDiverted(t *testing.T) {
	divert := model.DivertDeploy{Hosts: []model.DivertHost{{VirtualService: "service-a", Namespace: "staging"}}}
	previous := newTestDivertedHost("old-service.staging.svc.cluster.local")
	previous.SetResourceVersion("previous-version")
	d, client := newTestDriver(divert, newTestVirtualService("staging", "service-a"), previous)

	err := d.Deploy(context.Background())

	require.NoError(t, err)
	expected := newTestDivertedHost("service-a.staging.svc.cluster.local")
	expected.SetResourceVersion("previous-version")
	require.Equal(t, []k8sTesting.Action{
		k8sTesting.NewUpdateAction(virtualservices.Resource, "cindy", expected),
	}, writes(client))
}

// A virtual service of the developer namespace that Okteto didn't create is not replaced
func TestDeploy_HostWithItsOwnVirtualService(t *testing.T) {
	divert := model.DivertDeploy{Hosts: []model.DivertHost{{VirtualService: "service-a", Namespace: "staging"}}}
	own := newTestVirtualService("cindy", "service-a")
	d, client := newTestDriver(divert, newTestVirtualService("staging", "service-a"), own)

	err := d.Deploy(context.Background())

	require.NoError(t, err)
	require.Empty(t, writes(client))
}

func TestDeploy_HostNotFound(t *testing.T) {
	divert := model.DivertDeploy{Hosts: []model.DivertHost{{VirtualService: "service-a", Namespace: "staging"}}}
	d, client := newTestDriver(divert)

	err := d.Deploy(context.Background())

	require.True(t, k8sErrors.IsNotFound(err))
	require.Empty(t, writes(client))
}
