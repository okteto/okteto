// Copyright 2025 The Okteto Authors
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
	"context"
	"testing"

	"github.com/okteto/okteto/pkg/divert"
	"github.com/okteto/okteto/pkg/divert/gatewayapi"
	"github.com/okteto/okteto/pkg/divert/istio"
	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type fakeDivertDriver struct{}

func (*fakeDivertDriver) UpdatePod(podSpec apiv1.PodSpec) apiv1.PodSpec {
	podSpec.Containers = append(podSpec.Containers, apiv1.Container{Name: "diverted"})
	return podSpec
}

// UpdateVirtualServiceRoutes sets a header on every HTTP route
func (*fakeDivertDriver) UpdateVirtualServiceRoutes(_, _ string, routes []interface{}) (bool, error) {
	for _, route := range routes {
		route.(map[string]interface{})["headers"] = map[string]interface{}{
			"request": map[string]interface{}{"add": map[string]interface{}{"x-diverted": "true"}},
		}
	}
	return len(routes) > 0, nil
}

func (*fakeDivertDriver) UpdateHTTPRoute(_ string, route metav1.Object) {
	route.SetAnnotations(map[string]string{"diverted": "true"})
}

func (*fakeDivertDriver) Deploy(_ context.Context) error {
	return nil
}

func (*fakeDivertDriver) Destroy(_ context.Context) error {
	return nil
}

func TestTranslatorModifyDeployment(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-deployment",
			Labels: map[string]string{
				"app": "test",
			},
		},
		Spec: appsv1.DeploymentSpec{
			Template: apiv1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "test",
					},
				},
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(deployment, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", deployment.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", deployment.Spec.Template.Labels[model.DeployedByLabel])

	// Verify annotations were added
	assert.Equal(t, "true", deployment.ObjectMeta.Annotations[model.OktetoSampleAnnotation])

	// Verify divert driver was applied
	assert.Len(t, deployment.Spec.Template.Spec.Containers, 2)
	assert.Equal(t, "nginx", deployment.Spec.Template.Spec.Containers[0].Name)
	assert.Equal(t, "diverted", deployment.Spec.Template.Spec.Containers[1].Name)
}

func TestTranslatorModifyStatefulSet(t *testing.T) {
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-statefulset",
		},
		Spec: appsv1.StatefulSetSpec{
			Template: apiv1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app": "test",
					},
				},
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(sts, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", sts.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", sts.Spec.Template.Labels[model.DeployedByLabel])

	// Verify divert driver was applied
	assert.Len(t, sts.Spec.Template.Spec.Containers, 2)
	assert.Equal(t, "diverted", sts.Spec.Template.Spec.Containers[1].Name)
}

func TestTranslatorModifyJob(t *testing.T) {
	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-job",
		},
		Spec: batchv1.JobSpec{
			Template: apiv1.PodTemplateSpec{
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "busybox", Image: "busybox:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(job, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", job.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", job.Spec.Template.Labels[model.DeployedByLabel])

	// Verify divert driver was applied
	assert.Len(t, job.Spec.Template.Spec.Containers, 2)
	assert.Equal(t, "diverted", job.Spec.Template.Spec.Containers[1].Name)
}

func TestTranslatorModifyCronJob(t *testing.T) {
	cronJob := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-cronjob",
		},
		Spec: batchv1.CronJobSpec{
			Schedule: "*/5 * * * *",
			JobTemplate: batchv1.JobTemplateSpec{
				Spec: batchv1.JobSpec{
					Template: apiv1.PodTemplateSpec{
						Spec: apiv1.PodSpec{
							Containers: []apiv1.Container{
								{Name: "hello", Image: "busybox:latest"},
							},
						},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(cronJob, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", cronJob.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", cronJob.Spec.JobTemplate.Spec.Template.Labels[model.DeployedByLabel])

	// Verify divert driver was applied
	assert.Len(t, cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers, 2)
	assert.Equal(t, "diverted", cronJob.Spec.JobTemplate.Spec.Template.Spec.Containers[1].Name)
}

func TestTranslatorModifyDaemonSet(t *testing.T) {
	ds := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-daemonset",
		},
		Spec: appsv1.DaemonSetSpec{
			Template: apiv1.PodTemplateSpec{
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "fluentd", Image: "fluentd:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(ds, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", ds.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", ds.Spec.Template.Labels[model.DeployedByLabel])
}

func TestTranslatorModifyReplicaSet(t *testing.T) {
	rs := &appsv1.ReplicaSet{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-replicaset",
		},
		Spec: appsv1.ReplicaSetSpec{
			Template: apiv1.PodTemplateSpec{
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(rs, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", rs.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", rs.Spec.Template.Labels[model.DeployedByLabel])
}

func TestTranslatorModifyReplicationController(t *testing.T) {
	rc := &apiv1.ReplicationController{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-rc",
		},
		Spec: apiv1.ReplicationControllerSpec{
			Template: &apiv1.PodTemplateSpec{
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(rc, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", rc.ObjectMeta.Labels[model.DeployedByLabel])
	assert.Equal(t, "test-deployer", rc.Spec.Template.Labels[model.DeployedByLabel])
}

func TestTranslatorModifyPod(t *testing.T) {
	pod := &apiv1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-pod",
		},
		Spec: apiv1.PodSpec{
			Containers: []apiv1.Container{
				{Name: "nginx", Image: "nginx:latest"},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(pod, "cindy")
	require.NoError(t, err)

	// Verify labels and annotations were added
	assert.Equal(t, "test-deployer", pod.Labels[model.DeployedByLabel])
	assert.Equal(t, "true", pod.Annotations[model.OktetoSampleAnnotation])
}

func TestTranslatorWithoutDivertDriver(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name: "test-deployment",
		},
		Spec: appsv1.DeploymentSpec{
			Template: apiv1.PodTemplateSpec{
				Spec: apiv1.PodSpec{
					Containers: []apiv1.Container{
						{Name: "nginx", Image: "nginx:latest"},
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(deployment, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	assert.Equal(t, "test-deployer", deployment.ObjectMeta.Labels[model.DeployedByLabel])

	// Verify no divert modifications (only original container)
	assert.Len(t, deployment.Spec.Template.Spec.Containers, 1)
	assert.Equal(t, "nginx", deployment.Spec.Template.Spec.Containers[0].Name)
}

func TestTranslatorModifyUnstructured(t *testing.T) {
	// Create an unstructured object representing a CRD (like Okteto's External resource)
	unstructuredObj := &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "dev.okteto.com/v1",
			"kind":       "External",
			"metadata": map[string]interface{}{
				"name":      "test-external",
				"namespace": "default",
				"labels": map[string]interface{}{
					"app": "test",
				},
			},
			"spec": map[string]interface{}{
				"name": "test-external",
				"endpoints": []interface{}{
					map[string]interface{}{
						"name": "endpoint1",
						"url":  "https://example.com",
					},
				},
			},
		},
	}

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(unstructuredObj, "cindy")
	require.NoError(t, err)

	// Verify labels were added
	labels := unstructuredObj.GetLabels()
	assert.Equal(t, "test-deployer", labels[model.DeployedByLabel])
	assert.Equal(t, "test", labels["app"]) // Original label preserved

	// Verify annotations were added
	annotations := unstructuredObj.GetAnnotations()
	assert.Equal(t, "true", annotations[model.OktetoSampleAnnotation])
}

func newUnstructured(apiVersion, kind string) *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": apiVersion,
			"kind":       kind,
			"metadata": map[string]interface{}{
				"name":      "api",
				"namespace": "default",
			},
		},
	}
}

func newUnstructuredVirtualService() *unstructured.Unstructured {
	return &unstructured.Unstructured{
		Object: map[string]interface{}{
			"apiVersion": "networking.istio.io/v1beta1",
			"kind":       "VirtualService",
			"metadata": map[string]interface{}{
				"name":      "test-vs",
				"namespace": "default",
			},
			"spec": map[string]interface{}{
				"hosts": []interface{}{"test.example.com"},
				"http": []interface{}{
					map[string]interface{}{
						"route": []interface{}{
							map[string]interface{}{
								"destination": map[string]interface{}{
									"host": "test",
									"port": map[string]interface{}{"number": int64(8080)},
								},
							},
						},
						// Fields added to Istio after the version of its API that the CLI was built with for years,
						// and one that no version knows: the typed virtual service drops the ones it doesn't know
						"mirrors": []interface{}{
							map[string]interface{}{
								"destination": map[string]interface{}{"host": "shadow"},
								"percentage":  map[string]interface{}{"value": int64(10)},
							},
						},
						"rewrite": map[string]interface{}{
							"uriRegexRewrite": map[string]interface{}{"match": "^/v1/(.*)$", "rewrite": "/$1"},
						},
						"fieldOfAFutureIstio": map[string]interface{}{"enabled": true},
					},
				},
			},
		},
	}
}

func TestTranslatorModifyUnstructuredHTTPRoute(t *testing.T) {
	tests := []struct {
		name         string
		obj          *unstructured.Unstructured
		divertDriver divert.Driver
		expected     map[string]string
	}{
		{
			name:         "httproute with divert",
			obj:          newUnstructured("gateway.networking.k8s.io/v1", "HTTPRoute"),
			divertDriver: &fakeDivertDriver{},
			expected:     map[string]string{"diverted": "true"},
		},
		{
			name:         "httproute of an older version with divert",
			obj:          newUnstructured("gateway.networking.k8s.io/v1beta1", "HTTPRoute"),
			divertDriver: &fakeDivertDriver{},
			expected:     map[string]string{"diverted": "true"},
		},
		{
			name:     "httproute without divert",
			obj:      newUnstructured("gateway.networking.k8s.io/v1", "HTTPRoute"),
			expected: map[string]string{model.OktetoSampleAnnotation: "true"},
		},
		{
			name:         "other kind of the gateway api with divert",
			obj:          newUnstructured("gateway.networking.k8s.io/v1", "GRPCRoute"),
			divertDriver: &fakeDivertDriver{},
			expected:     map[string]string{model.OktetoSampleAnnotation: "true"},
		},
		{
			name:         "httproute of another group with divert",
			obj:          newUnstructured("example.com/v1", "HTTPRoute"),
			divertDriver: &fakeDivertDriver{},
			expected:     map[string]string{model.OktetoSampleAnnotation: "true"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			translator := newTranslator("test-deployer", tt.divertDriver)

			err := translator.Modify(tt.obj, "cindy")

			require.NoError(t, err)
			require.Equal(t, tt.expected, tt.obj.GetAnnotations())
			require.Equal(t, "test-deployer", tt.obj.GetLabels()[model.DeployedByLabel])
		})
	}
}

func TestTranslatorModifyVirtualService(t *testing.T) {
	vs := newUnstructuredVirtualService()
	expected := newUnstructuredVirtualService()
	expected.SetLabels(map[string]string{model.DeployedByLabel: "test-deployer"})
	expected.SetAnnotations(map[string]string{model.OktetoSampleAnnotation: "true"})
	routes, _, err := unstructured.NestedSlice(expected.Object, "spec", "http")
	require.NoError(t, err)
	routes[0].(map[string]interface{})["headers"] = map[string]interface{}{
		"request": map[string]interface{}{"add": map[string]interface{}{"x-diverted": "true"}},
	}
	require.NoError(t, unstructured.SetNestedSlice(expected.Object, routes, "spec", "http"))

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err = translator.Modify(vs, "cindy")
	require.NoError(t, err)

	// Every route gets the headers of the divert driver, and every other field is kept as it was, also the ones that
	// the typed virtual service doesn't know
	assert.Equal(t, expected.Object, vs.Object)
}

func TestTranslatorModifyVirtualServiceWithTheIstioDriver(t *testing.T) {
	vs := newUnstructuredVirtualService()
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)

	translator := newTranslator("test-deployer", driver)
	err := translator.Modify(vs, "cindy")
	require.NoError(t, err)

	routes, _, err := unstructured.NestedSlice(vs.Object, "spec", "http")
	require.NoError(t, err)
	require.Len(t, routes, 1)
	route := routes[0].(map[string]interface{})
	assert.Equal(t, map[string]interface{}{
		"request": map[string]interface{}{"add": map[string]interface{}{"baggage": "okteto-divert=cindy"}},
	}, route["headers"])
	assert.Contains(t, route, "mirrors")
	assert.Contains(t, route, "fieldOfAFutureIstio")
}

// The gateway-api driver does nothing to a virtual service, so it reaches the cluster as it was sent
func TestTranslatorModifyVirtualServiceWithTheGatewayAPIDriver(t *testing.T) {
	vs := newUnstructuredVirtualService()
	expected := newUnstructuredVirtualService()
	driver := gatewayapi.New(&model.DivertDeploy{}, "test", "cindy", nil)

	translator := newTranslator("test-deployer", driver)
	err := translator.Modify(vs, "cindy")
	require.NoError(t, err)

	assert.Equal(t, expected.Object["spec"], vs.Object["spec"])
}

// The headers that a route already has are kept with the ones of the divert driver
func TestTranslatorModifyVirtualServiceKeepsTheHeadersOfTheRoute(t *testing.T) {
	vs := newUnstructuredVirtualService()
	routes, _, err := unstructured.NestedSlice(vs.Object, "spec", "http")
	require.NoError(t, err)
	routes[0].(map[string]interface{})["headers"] = map[string]interface{}{
		"request":  map[string]interface{}{"add": map[string]interface{}{"x-team": "api"}, "remove": []interface{}{"x-internal"}},
		"response": map[string]interface{}{"set": map[string]interface{}{"cache-control": "no-store"}},
	}
	require.NoError(t, unstructured.SetNestedSlice(vs.Object, routes, "spec", "http"))
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)

	translator := newTranslator("test-deployer", driver)
	err = translator.Modify(vs, "cindy")
	require.NoError(t, err)

	routes, _, err = unstructured.NestedSlice(vs.Object, "spec", "http")
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{
		"request": map[string]interface{}{
			"add":    map[string]interface{}{"x-team": "api", "baggage": "okteto-divert=cindy"},
			"remove": []interface{}{"x-internal"},
		},
		"response": map[string]interface{}{"set": map[string]interface{}{"cache-control": "no-store"}},
	}, routes[0].(map[string]interface{})["headers"])
}

func TestTranslatorModifyVirtualServiceWithoutRoutes(t *testing.T) {
	vs := newUnstructuredVirtualService()
	unstructured.RemoveNestedField(vs.Object, "spec", "http")
	expected := vs.DeepCopy()

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(vs, "cindy")
	require.NoError(t, err)

	assert.Equal(t, expected.Object["spec"], vs.Object["spec"])
}

func TestTranslatorModifyVirtualServiceWithoutDivertDriver(t *testing.T) {
	vs := newUnstructuredVirtualService()

	translator := newTranslator("test-deployer", nil)
	err := translator.Modify(vs, "cindy")
	require.NoError(t, err)

	hosts, _, err := unstructured.NestedStringSlice(vs.Object, "spec", "hosts")
	require.NoError(t, err)
	assert.Equal(t, []string{"test.example.com"}, hosts)
}

func TestTranslatorModifyVirtualServiceOfAnotherGroup(t *testing.T) {
	vs := newUnstructuredVirtualService()
	vs.SetAPIVersion("example.com/v1")

	translator := newTranslator("test-deployer", &fakeDivertDriver{})
	err := translator.Modify(vs, "cindy")
	require.NoError(t, err)

	hosts, _, err := unstructured.NestedStringSlice(vs.Object, "spec", "hosts")
	require.NoError(t, err)
	assert.Equal(t, []string{"test.example.com"}, hosts)
}

func TestTranslatorModifyVirtualServiceMergePatch(t *testing.T) {
	patch := []byte(`{"metadata":{"annotations":{"team":"api"}},"spec":{"gateways":null,"http":[{"name":"api","timeout":"20s","route":[{"destination":{"host":"echo","port":{"number":80}}}]},{"name":"web","mirrors":[{"destination":{"host":"shadow"},"percentage":{"value":10}}],"rewrite":{"uriRegexRewrite":{"match":"^/v1/(.*)$","rewrite":"/$1"}},"fieldOfAFutureIstio":{"enabled":true},"route":[{"destination":{"host":"web"}}]}]}}`)
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)

	translator := newTranslator("test-deployer", driver)
	result, err := translator.ModifyVirtualServiceMergePatch("api", "cindy", patch)
	require.NoError(t, err)

	// Every route gets the divert header, and the rest of the patch is kept, including the fields it deletes and the
	// ones that the typed virtual service doesn't know
	assert.JSONEq(t, `{
		"metadata": {"annotations": {"team": "api"}},
		"spec": {
			"gateways": null,
			"http": [
				{
					"name": "api",
					"timeout": "20s",
					"headers": {"request": {"add": {"baggage": "okteto-divert=cindy"}}},
					"route": [{"destination": {"host": "echo", "port": {"number": 80}}}]
				},
				{
					"name": "web",
					"headers": {"request": {"add": {"baggage": "okteto-divert=cindy"}}},
					"mirrors": [{"destination": {"host": "shadow"}, "percentage": {"value": 10}}],
					"rewrite": {"uriRegexRewrite": {"match": "^/v1/(.*)$", "rewrite": "/$1"}},
					"fieldOfAFutureIstio": {"enabled": true},
					"route": [{"destination": {"host": "web"}}]
				}
			]
		}
	}`, string(result))
}

func TestTranslatorModifyVirtualServiceMergePatchLeftAsItIs(t *testing.T) {
	istioDriver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)
	tests := []struct {
		driver divert.Driver
		name   string
		patch  string
	}{
		{
			name:   "without divert driver",
			driver: nil,
			patch:  `{"spec":{"http":[{"route":[{"destination":{"host":"echo"}}]}]}}`,
		},
		{
			name:   "gateway-api driver",
			driver: gatewayapi.New(&model.DivertDeploy{}, "test", "cindy", nil),
			patch:  `{"spec":{"http":[{"mirrors":[{"destination":{"host":"shadow"}}],"route":[{"destination":{"host":"echo"}}]}]}}`,
		},
		{
			name:   "patch without spec",
			driver: istioDriver,
			patch:  `{"metadata":{"annotations":{"team":"api"}}}`,
		},
		{
			name:   "patch that doesn't change the routes",
			driver: istioDriver,
			patch:  `{"spec":{"hosts":["echo.example.com"]}}`,
		},
		{
			name:   "patch that deletes the routes",
			driver: istioDriver,
			patch:  `{"spec":{"http":null}}`,
		},
		{
			name:   "routes that are not objects",
			driver: istioDriver,
			patch:  `{"spec":{"http":["echo"]}}`,
		},
		{
			name:   "route whose headers can't hold the divert header",
			driver: istioDriver,
			patch:  `{"spec":{"http":[{"headers":"echo"}]}}`,
		},
		{
			name:   "routes that already have the divert header",
			driver: istioDriver,
			patch:  `{"spec":{"http":[{"headers":{"request":{"add":{"baggage":"okteto-divert=cindy"}}}}]}}`,
		},
		{
			name:   "invalid patch",
			driver: istioDriver,
			patch:  `{"spec":`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			translator := newTranslator("test-deployer", tt.driver)

			result, err := translator.ModifyVirtualServiceMergePatch("api", "cindy", []byte(tt.patch))

			require.NoError(t, err)
			assert.Equal(t, tt.patch, string(result))
		})
	}
}

// The namespace of the object is used when the request has none
func TestTranslatorModifyVirtualServiceWithTheNamespaceOfTheObject(t *testing.T) {
	vs := newUnstructuredVirtualService()
	vs.SetNamespace("cindy")
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)

	translator := newTranslator("test-deployer", driver)
	err := translator.Modify(vs, "")
	require.NoError(t, err)

	routes, _, err := unstructured.NestedSlice(vs.Object, "spec", "http")
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{
		"request": map[string]interface{}{"add": map[string]interface{}{"baggage": "okteto-divert=cindy"}},
	}, routes[0].(map[string]interface{})["headers"])
}

func TestTranslatorModifyVirtualServiceOfAnotherNamespace(t *testing.T) {
	vs := newUnstructuredVirtualService()
	expected := newUnstructuredVirtualService()
	driver := istio.New(&model.DivertDeploy{}, "test", "cindy", nil, nil)

	translator := newTranslator("test-deployer", driver)
	err := translator.Modify(vs, "staging")
	require.NoError(t, err)

	assert.Equal(t, expected.Object["spec"], vs.Object["spec"])
}

// The patches that the proxy can't add the annotation to are sent as they are
func TestModifyHTTPRouteMergePatchSendsOtherPatchesAsTheyAre(t *testing.T) {
	for _, patch := range []string{`null`, `[]`, `{"spec":`} {
		t.Run(patch, func(t *testing.T) {
			translator := &Translator{divertDriver: &fakeDivertDriver{}}

			result, err := translator.ModifyHTTPRouteMergePatch("web", "cindy", []byte(patch))

			require.NoError(t, err)
			require.Equal(t, patch, string(result))
		})
	}
}
