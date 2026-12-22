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
	"encoding/json"
	"fmt"

	"github.com/okteto/okteto/pkg/divert"
	"github.com/okteto/okteto/pkg/k8s/labels"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	istioNetworkingGroup = "networking.istio.io"
	virtualServiceKind   = "VirtualService"
	gatewayAPIGroup      = "gateway.networking.k8s.io"
	httpRouteKind        = "HTTPRoute"
)

// Translator modifies Kubernetes runtime.Object by adding labels and applying transformations
type Translator struct {
	name         string
	divertDriver divert.Driver
}

func newTranslator(name string, divertDriver divert.Driver) *Translator {
	return &Translator{
		name:         name,
		divertDriver: divertDriver,
	}
}

// Modify modifies the runtime.Object by adding labels and applying transformations. The namespace is the one of the
// request that sends it, which is empty for the resources that are not namespaced
func (t *Translator) Modify(obj runtime.Object, namespace string) error {
	return t.modifyObject(obj, namespace)
}

// modifyObject modifies the runtime.Object by adding labels and applying transformations
func (t *Translator) modifyObject(obj runtime.Object, namespace string) error {
	// Add metadata labels
	if err := t.addMetadataLabels(obj); err != nil {
		return err
	}

	// Handle resource-specific transformations
	switch o := obj.(type) {
	case *appsv1.Deployment:
		return t.modifyPodTemplateSpec(&o.Spec.Template)
	case *appsv1.StatefulSet:
		return t.modifyPodTemplateSpec(&o.Spec.Template)
	case *batchv1.Job:
		return t.modifyPodTemplateSpec(&o.Spec.Template)
	case *batchv1.CronJob:
		return t.modifyPodTemplateSpec(&o.Spec.JobTemplate.Spec.Template)
	case *appsv1.DaemonSet:
		return t.modifyPodTemplateSpec(&o.Spec.Template)
	case *apiv1.ReplicationController:
		if o.Spec.Template != nil {
			return t.modifyPodTemplateSpec(o.Spec.Template)
		}
	case *appsv1.ReplicaSet:
		return t.modifyPodTemplateSpec(&o.Spec.Template)
	case *unstructured.Unstructured:
		// Custom resources are not in the scheme, so they are decoded as unstructured objects
		gvk := o.GroupVersionKind()
		if gvk.Group == gatewayAPIGroup && gvk.Kind == httpRouteKind {
			t.modifyHTTPRoute(o, namespace)
		}
		if gvk.Group == istioNetworkingGroup && gvk.Kind == virtualServiceKind {
			return t.modifyVirtualService(o, namespace)
		}
	}

	return nil
}

// modifyVirtualService applies the divert transformations to the HTTP routes of a virtual service of the given
// namespace. The namespace of the request is the one the cluster writes it to; the one of the object is used if the
// request has none
func (t *Translator) modifyVirtualService(obj *unstructured.Unstructured, namespace string) error {
	if t.divertDriver == nil {
		return nil
	}

	routes, found, err := unstructured.NestedSlice(obj.Object, "spec", "http")
	if err != nil || !found {
		oktetoLog.Infof("skipping the divert of virtual service '%s': it has no valid HTTP routes", obj.GetName())
		return nil
	}
	if namespace == "" {
		namespace = obj.GetNamespace()
	}
	changed, err := t.divertDriver.UpdateVirtualServiceRoutes(obj.GetName(), namespace, routes)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return unstructured.SetNestedSlice(obj.Object, routes, "spec", "http")
}

// ModifyVirtualServiceMergePatch applies the divert transformations to the HTTP routes of a JSON merge patch of a
// virtual service, which is what a client-side apply sends to update it. A merge patch replaces the list of routes as
// a whole, so the routes it carries would lose what was added to them when the virtual service was created. The name
// and namespace are the ones of the virtual service that the patch updates
func (t *Translator) ModifyVirtualServiceMergePatch(name, namespace string, patch []byte) ([]byte, error) {
	if t.divertDriver == nil {
		return patch, nil
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(patch, &obj); err != nil {
		// The patch is sent as it is: the cluster is the one that validates it
		oktetoLog.Infof("error unmarshalling the patch of a virtual service on proxy: %s", err.Error())
		return patch, nil
	}
	spec, ok := obj["spec"].(map[string]interface{})
	if !ok {
		return patch, nil
	}
	routes, ok := spec["http"].([]interface{})
	if !ok {
		return patch, nil
	}

	changed, err := t.divertDriver.UpdateVirtualServiceRoutes(name, namespace, routes)
	if err != nil {
		return nil, err
	}
	if !changed {
		return patch, nil
	}
	return json.Marshal(obj)
}

// addMetadataLabels adds the deployed-by label to the object's metadata
func (t *Translator) addMetadataLabels(obj runtime.Object) error {
	accessor := meta.NewAccessor()

	// Get existing labels
	existingLabels, err := accessor.Labels(obj)
	if err != nil {
		return fmt.Errorf("could not get labels: %w", err)
	}

	// Add deployed-by label
	if existingLabels == nil {
		existingLabels = make(map[string]string)
	}
	existingLabels[model.DeployedByLabel] = t.name

	// Set labels back
	if err := accessor.SetLabels(obj, existingLabels); err != nil {
		return fmt.Errorf("could not set labels: %w", err)
	}

	// Get existing annotations
	existingAnnotations, err := accessor.Annotations(obj)
	if err != nil {
		return fmt.Errorf("could not get annotations: %w", err)
	}

	// Add okteto sample annotation
	if existingAnnotations == nil {
		existingAnnotations = make(map[string]string)
	}
	existingAnnotations[model.OktetoSampleAnnotation] = "true"

	// Set annotations back
	if err := accessor.SetAnnotations(obj, existingAnnotations); err != nil {
		return fmt.Errorf("could not set annotations: %w", err)
	}

	return nil
}

// modifyHTTPRoute applies the divert transformations to an HTTPRoute deployed by the manifest, if the driver is set
func (t *Translator) modifyHTTPRoute(route *unstructured.Unstructured, namespace string) {
	if t.divertDriver != nil {
		t.divertDriver.UpdateHTTPRoute(namespace, route)
	}
}

// ModifyHTTPRouteMergePatch applies the divert transformations to a JSON merge patch of an HTTPRoute, which is what a
// client-side apply sends to update it. An HTTPRoute that existed before the manifest had a divert section gets the
// divert header annotation with it. The name and namespace are the ones of the HTTPRoute that the patch updates
func (t *Translator) ModifyHTTPRouteMergePatch(name, namespace string, patch []byte) ([]byte, error) {
	if t.divertDriver == nil {
		return patch, nil
	}

	var obj map[string]interface{}
	if err := json.Unmarshal(patch, &obj); err != nil {
		// The patch is sent as it is: the cluster is the one that validates it
		oktetoLog.Infof("error unmarshalling the patch of an HTTPRoute on proxy: %s", err.Error())
		return patch, nil
	}
	if obj == nil {
		return patch, nil
	}

	// The driver gets the metadata of the patch without its annotations, so the ones it sets are the ones to add. They
	// are added to the patch as it was sent: its null annotations are the ones it removes, and they have to stay null
	patched := &unstructured.Unstructured{Object: obj}
	route := &metav1.ObjectMeta{
		Name:            name,
		Namespace:       namespace,
		Labels:          patched.GetLabels(),
		OwnerReferences: patched.GetOwnerReferences(),
	}
	t.divertDriver.UpdateHTTPRoute(namespace, route)
	if len(route.Annotations) == 0 {
		return patch, nil
	}
	annotations := childObject(childObject(obj, "metadata"), "annotations")
	for key, value := range route.Annotations {
		annotations[key] = value
	}
	oktetoLog.Infof("added the divert header annotation to the patch of HTTPRoute '%s/%s'", namespace, name)
	return json.Marshal(obj)
}

// childObject returns the object in the given field of a JSON object, which is created if it is missing or null
func childObject(obj map[string]interface{}, field string) map[string]interface{} {
	child, ok := obj[field].(map[string]interface{})
	if !ok {
		child = map[string]interface{}{}
		obj[field] = child
	}
	return child
}

// modifyPodTemplateSpec modifies a PodTemplateSpec by adding labels and applying divert transformations
func (t *Translator) modifyPodTemplateSpec(template *apiv1.PodTemplateSpec) error {
	// Add labels to template metadata
	if template.Labels == nil {
		template.Labels = make(map[string]string)
	}
	template.Labels[model.DeployedByLabel] = t.name
	labels.SetInMetadata(&template.ObjectMeta, model.DeployedByLabel, t.name)

	// Apply divert transformations if driver is set
	if t.divertDriver != nil {
		template.Spec = t.divertDriver.UpdatePod(template.Spec)
	}

	return nil
}
