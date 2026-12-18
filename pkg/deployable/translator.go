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
	"reflect"

	"github.com/okteto/okteto/pkg/divert"
	"github.com/okteto/okteto/pkg/k8s/labels"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	istioNetworkingV1beta1 "istio.io/api/networking/v1beta1"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	istioNetworkingGroup = "networking.istio.io"
	virtualServiceKind   = "VirtualService"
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

// Modify modifies the runtime.Object by adding labels and applying transformations
func (t *Translator) Modify(obj runtime.Object) error {
	return t.modifyObject(obj)
}

// modifyObject modifies the runtime.Object by adding labels and applying transformations
func (t *Translator) modifyObject(obj runtime.Object) error {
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
		if gvk.Group == istioNetworkingGroup && gvk.Kind == virtualServiceKind {
			return t.modifyVirtualService(o)
		}
	}

	return nil
}

// modifyVirtualService applies the divert transformations to the HTTP routes of a virtual service
func (t *Translator) modifyVirtualService(obj *unstructured.Unstructured) error {
	if t.divertDriver == nil {
		return nil
	}

	routes, found, err := unstructured.NestedSlice(obj.Object, "spec", "http")
	if err != nil || !found {
		oktetoLog.Infof("skipping the divert of virtual service '%s': it has no valid HTTP routes", obj.GetName())
		return nil
	}
	changed, err := t.divertVirtualServiceRoutes(routes)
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
// a whole, so the routes it carries would lose what was added to them when the virtual service was created
func (t *Translator) ModifyVirtualServiceMergePatch(patch []byte) ([]byte, error) {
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

	changed, err := t.divertVirtualServiceRoutes(routes)
	if err != nil {
		return nil, err
	}
	if !changed {
		return patch, nil
	}
	return json.Marshal(obj)
}

// divertVirtualServiceRoutes applies the divert transformations to the given HTTP routes of a virtual service, and
// returns whether it changed any of them.
//
// The routes are read as a typed virtual service only to know which headers the divert driver sets on them. The typed
// virtual service drops the fields it doesn't know, which are the ones added to Istio after the version of its API
// that the CLI is built with: every field of a route but its headers is kept as it was sent. Routes that can't be read
// as a virtual service are left as they are: the cluster is the one that validates them.
func (t *Translator) divertVirtualServiceRoutes(routes []interface{}) (bool, error) {
	if len(routes) == 0 {
		return false, nil
	}

	specAsBytes, err := json.Marshal(map[string]interface{}{"http": routes})
	if err != nil {
		return false, fmt.Errorf("could not process the routes of a virtual service: %w", err)
	}
	spec := &istioNetworkingV1beta1.VirtualService{}
	if err := json.Unmarshal(specAsBytes, spec); err != nil {
		oktetoLog.Infof("error unmarshalling a virtual service on proxy: %s", err.Error())
		return false, nil
	}

	original, err := routeHeaders(spec)
	if err != nil {
		return false, err
	}
	t.divertDriver.UpdateVirtualService(spec)
	translated, err := routeHeaders(spec)
	if err != nil {
		return false, err
	}
	if len(original) != len(routes) || len(translated) != len(routes) {
		oktetoLog.Infof("skipping the divert of a virtual service: its routes don't match the ones that were sent")
		return false, nil
	}

	changed := false
	for i := range routes {
		route, ok := routes[i].(map[string]interface{})
		if !ok || reflect.DeepEqual(original[i], translated[i]) {
			continue
		}
		if translated[i] == nil {
			delete(route, "headers")
		} else {
			route["headers"] = translated[i]
		}
		changed = true
	}
	return changed, nil
}

// routeHeaders returns the headers of each HTTP route of a virtual service as they are sent to the cluster. It is nil
// for the routes without headers
func routeHeaders(spec *istioNetworkingV1beta1.VirtualService) ([]map[string]interface{}, error) {
	result := make([]map[string]interface{}, len(spec.Http))
	for i, route := range spec.Http {
		if route == nil || route.Headers == nil {
			continue
		}
		headersAsBytes, err := json.Marshal(route.Headers)
		if err != nil {
			return nil, fmt.Errorf("could not process the headers of a virtual service: %w", err)
		}
		if err := json.Unmarshal(headersAsBytes, &result[i]); err != nil {
			return nil, fmt.Errorf("could not process the headers of a virtual service: %w", err)
		}
	}
	return result, nil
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
