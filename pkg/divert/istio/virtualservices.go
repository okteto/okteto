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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	istioNetworkingV1beta1 "istio.io/api/networking/v1beta1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func (d *Driver) getDivertAnnotationName() string {
	divertHash := sha256.Sum256([]byte(fmt.Sprintf("%s-%s", d.namespace, d.name)))

	return fmt.Sprintf(constants.OktetoDivertAnnotationTemplate, hex.EncodeToString(divertHash[:20]))
}

func (d *Driver) getDeprecatedDivertAnnotationName() string {
	return fmt.Sprintf(constants.OktetoDeprecatedDivertAnnotationTemplate, d.namespace, d.name)
}

// divertAnnotationPatch returns the JSON merge patch that adds, to a virtual service, the annotation that makes Okteto
// divert the given routes to the developer namespace
func (d *Driver) divertAnnotationPatch(routes []string) ([]byte, error) {
	annotation, err := json.Marshal(DivertTransformation{
		Namespace: d.namespace,
		Routes:    routes,
	})
	if err != nil {
		return nil, err
	}
	return annotationsPatch(map[string]interface{}{d.getDivertAnnotationName(): string(annotation)})
}

// restoreAnnotationPatch returns the JSON merge patch that removes the divert annotations of a virtual service
func (d *Driver) restoreAnnotationPatch() ([]byte, error) {
	return annotationsPatch(map[string]interface{}{
		d.getDivertAnnotationName():           nil,
		d.getDeprecatedDivertAnnotationName(): nil,
	})
}

// annotationsPatch returns the JSON merge patch that sets the given annotations, and removes the ones that are nil
func annotationsPatch(annotations map[string]interface{}) ([]byte, error) {
	return json.Marshal(map[string]interface{}{
		"metadata": map[string]interface{}{"annotations": annotations},
	})
}

// translateDivertHost returns the copy, for the developer namespace, of a virtual service of the shared namespace:
// it has its own hosts, its routes add the divert header to the requests, and they still go to the services of the
// shared namespace. The virtual service is not read as a typed one, so every other field is kept as it is
func (d *Driver) translateDivertHost(vs *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	result := vs.DeepCopy()
	resultLabels := result.GetLabels()
	if resultLabels == nil {
		resultLabels = map[string]string{}
	}
	resultLabels[model.DeployedByLabel] = d.name
	resultLabels[model.OktetoAutoCreateAnnotation] = "true"
	result.SetLabels(resultLabels)
	result.SetNamespace(d.namespace)
	result.SetResourceVersion("")
	unstructured.RemoveNestedField(result.Object, "metadata", "uid")
	unstructured.RemoveNestedField(result.Object, "spec", "tls")
	hosts := []string{
		fmt.Sprintf("%s-%s.%s", result.GetName(), d.namespace, okteto.GetSubdomain()),
		fmt.Sprintf("%s.%s.svc.cluster.local", result.GetName(), d.namespace),
	}
	if err := unstructured.SetNestedStringSlice(result.Object, hosts, "spec", "hosts"); err != nil {
		return nil, fmt.Errorf("could not set the hosts of virtual service '%s/%s': %w", vs.GetNamespace(), vs.GetName(), err)
	}

	routes, found, err := unstructured.NestedSlice(result.Object, "spec", "http")
	if err != nil {
		return nil, fmt.Errorf("could not read the routes of virtual service '%s/%s': %w", vs.GetNamespace(), vs.GetName(), err)
	}
	if !found {
		return result, nil
	}
	for i := range routes {
		route, ok := routes[i].(map[string]interface{})
		if !ok {
			continue
		}
		if err := d.injectDivertHeaderIntoRoute(route); err != nil {
			return nil, fmt.Errorf("could not set the divert header of virtual service '%s/%s': %w", vs.GetNamespace(), vs.GetName(), err)
		}
		if err := qualifyDestinations(route, vs.GetNamespace()); err != nil {
			return nil, fmt.Errorf("could not set the destinations of virtual service '%s/%s': %w", vs.GetNamespace(), vs.GetName(), err)
		}
	}
	if err := unstructured.SetNestedSlice(result.Object, routes, "spec", "http"); err != nil {
		return nil, fmt.Errorf("could not set the routes of virtual service '%s/%s': %w", vs.GetNamespace(), vs.GetName(), err)
	}
	return result, nil
}

// injectDivertHeaderIntoRoute makes an HTTP route add the divert header of the developer namespace to its requests
func (d *Driver) injectDivertHeaderIntoRoute(route map[string]interface{}) error {
	value := fmt.Sprintf("%s=%s", constants.OktetoDivertHeaderName, d.namespace)
	return unstructured.SetNestedField(route, value, "headers", "request", "add", constants.OktetoDivertBaggageHeader)
}

// qualifyDestinations adds the given namespace to the destinations of an HTTP route that are the name of a service,
// which is relative to the namespace of its virtual service
func qualifyDestinations(route map[string]interface{}, namespace string) error {
	destinations, ok := route["route"].([]interface{})
	if !ok {
		return nil
	}
	for i := range destinations {
		destination, ok := destinations[i].(map[string]interface{})
		if !ok {
			continue
		}
		host, found, err := unstructured.NestedString(destination, "destination", "host")
		if err != nil {
			return err
		}
		if !found || strings.Contains(host, ".") {
			continue
		}
		if err := unstructured.SetNestedField(destination, fmt.Sprintf("%s.%s.svc.cluster.local", host, namespace), "destination", "host"); err != nil {
			return err
		}
	}
	return nil
}

func (d *Driver) injectDivertHeader(vsSpec *istioNetworkingV1beta1.VirtualService) {
	for i := range vsSpec.Http {
		if vsSpec.Http[i].Headers == nil {
			vsSpec.Http[i].Headers = &istioNetworkingV1beta1.Headers{}
		}
		if vsSpec.Http[i].Headers.Request == nil {
			vsSpec.Http[i].Headers.Request = &istioNetworkingV1beta1.Headers_HeaderOperations{}
		}
		if vsSpec.Http[i].Headers.Request.Add == nil {
			vsSpec.Http[i].Headers.Request.Add = map[string]string{}
		}
		vsSpec.Http[i].Headers.Request.Add[constants.OktetoDivertBaggageHeader] = fmt.Sprintf("%s=%s", constants.OktetoDivertHeaderName, d.namespace)
	}
}
