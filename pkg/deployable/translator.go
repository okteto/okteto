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

// modifyVirtualService applies the divert transformations to the spec of a virtual service
func (t *Translator) modifyVirtualService(obj *unstructured.Unstructured) error {
	if t.divertDriver == nil {
		return nil
	}

	rawSpec, found, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || !found {
		oktetoLog.Infof("skipping the divert of virtual service '%s': it has no valid spec", obj.GetName())
		return nil
	}
	translatedSpec, err := t.divertVirtualServiceSpec(rawSpec)
	if err != nil {
		return err
	}
	if translatedSpec == nil {
		return nil
	}
	return unstructured.SetNestedMap(obj.Object, translatedSpec, "spec")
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
	if !ok || len(routes) == 0 {
		return patch, nil
	}

	translatedSpec, err := t.divertVirtualServiceSpec(map[string]interface{}{"http": routes})
	if err != nil {
		return nil, err
	}
	if translatedSpec == nil {
		return patch, nil
	}
	spec["http"] = translatedSpec["http"]
	return json.Marshal(obj)
}

// divertVirtualServiceSpec returns the given fields of the spec of a virtual service with the divert transformations.
// It returns nil when they can't be read as a virtual service, which is then sent as it is: the cluster is the one
// that validates it
func (t *Translator) divertVirtualServiceSpec(rawSpec map[string]interface{}) (map[string]interface{}, error) {
	specAsBytes, err := json.Marshal(rawSpec)
	if err != nil {
		return nil, fmt.Errorf("could not process virtual service's spec: %w", err)
	}
	spec := &istioNetworkingV1beta1.VirtualService{}
	if err := json.Unmarshal(specAsBytes, spec); err != nil {
		oktetoLog.Infof("error unmarshalling a virtual service on proxy: %s", err.Error())
		return nil, nil
	}

	t.divertDriver.UpdateVirtualService(spec)

	specAsBytes, err = json.Marshal(spec)
	if err != nil {
		return nil, fmt.Errorf("could not process virtual service's spec: %w", err)
	}
	var translatedSpec map[string]interface{}
	if err := json.Unmarshal(specAsBytes, &translatedSpec); err != nil {
		return nil, fmt.Errorf("could not process virtual service's spec: %w", err)
	}
	return translatedSpec, nil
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
