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
	"fmt"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/k8s/virtualservices"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	apiv1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	UPDATE_CONFLICT_RETRIES = 20
)

// Driver istio struct for the divert driver
type Driver struct {
	client kubernetes.Interface
	// vsClient reads and writes virtual services as they are in the cluster, with every field
	vsClient  dynamic.Interface
	name      string
	namespace string
	divert    model.DivertDeploy
}

// DivertTransformation represents the annotation for the okteto mutation webhook to divert a virtual service
type DivertTransformation struct {
	Namespace string   `json:"namespace"`
	Routes    []string `json:"routes,omitempty"`
}

func New(divert *model.DivertDeploy, name, namespace string, c kubernetes.Interface, vsClient dynamic.Interface) *Driver {
	return &Driver{
		name:      name,
		namespace: namespace,
		divert:    *divert,
		client:    c,
		vsClient:  vsClient,
	}
}

func (d *Driver) Deploy(ctx context.Context) error {
	for i := range d.divert.VirtualServices {
		oktetoLog.Spinner(fmt.Sprintf("Diverting virtual service %s/%s...", d.divert.VirtualServices[i].Namespace, d.divert.VirtualServices[i].Name))
		oktetoLog.StartSpinner()
		defer oktetoLog.StopSpinner()
		if err := d.divertVirtualService(ctx, d.divert.VirtualServices[i]); err != nil {
			return err
		}
		oktetoLog.StopSpinner()
		oktetoLog.Success("Virtual service '%s/%s' successfully diverted", d.divert.VirtualServices[i].Namespace, d.divert.VirtualServices[i].Name)
	}

	for i := range d.divert.Hosts {
		select {
		case <-ctx.Done():
			oktetoLog.Infof("deployDivert context cancelled")
			return ctx.Err()
		default:
			oktetoLog.Spinner(fmt.Sprintf("Diverting host %s/%s...", d.divert.Hosts[i].Namespace, d.divert.Hosts[i].VirtualService))
			oktetoLog.StartSpinner()
			defer oktetoLog.StopSpinner()
			if err := d.retryTranslateDivertHost(ctx, d.divert.Hosts[i]); err != nil {
				return err
			}
			oktetoLog.StopSpinner()
			oktetoLog.Success("Host '%s/%s' successfully diverted", d.divert.Hosts[i].Namespace, d.divert.Hosts[i].VirtualService)
		}
	}

	return nil
}

func (d *Driver) Destroy(ctx context.Context) error {
	for i := range d.divert.VirtualServices {
		oktetoLog.Spinner(fmt.Sprintf("Restoring virtual service %s/%s...", d.divert.VirtualServices[i].Namespace, d.divert.VirtualServices[i].Name))
		oktetoLog.StartSpinner()
		defer oktetoLog.StopSpinner()
		if err := d.restoreVirtualService(ctx, d.divert.VirtualServices[i]); err != nil {
			return err
		}
		oktetoLog.StopSpinner()
		oktetoLog.Success("Virtual service '%s/%s' successfully restored", d.divert.VirtualServices[i].Namespace, d.divert.VirtualServices[i].Name)
	}
	return nil
}

func (d *Driver) UpdatePod(pod apiv1.PodSpec) apiv1.PodSpec {
	// Add or update environment variables for all containers
	// The overlay environment is empty, as it always was: each virtual service that the istio driver diverts declares
	// its own namespace, and its manifest has never accepted 'divert.namespace'
	for i := range pod.InitContainers {
		updateEnvVar(&pod.InitContainers[i].Env, constants.OktetoOverlayEnvironmentEnvVar, "")
		updateEnvVar(&pod.InitContainers[i].Env, constants.OktetoDivertedEnvironmentEnvVar, d.namespace)
	}

	for i := range pod.Containers {
		updateEnvVar(&pod.Containers[i].Env, constants.OktetoOverlayEnvironmentEnvVar, "")
		updateEnvVar(&pod.Containers[i].Env, constants.OktetoDivertedEnvironmentEnvVar, d.namespace)
	}
	return pod
}

// UpdateHTTPRoute implements the interface divert.Driver. The istio driver doesn't change HTTPRoutes
func (*Driver) UpdateHTTPRoute(_ string, _ metav1.Object) {}

// UpdateVirtualServiceRoutes makes the HTTP routes of a virtual service add the divert header of the developer
// namespace to their requests. The header is set on the routes as they were sent, so nothing has to be parsed and
// every other field is kept. A route that is not an object, or whose headers can't hold the divert header, is left as
// it is: the cluster is the one that validates it.
//
// Only the virtual services of the developer namespace get it: the requests of a virtual service of another namespace
// are not only the ones of the developer
func (d *Driver) UpdateVirtualServiceRoutes(name, namespace string, routes []interface{}) (bool, error) {
	if namespace != d.namespace {
		oktetoLog.Infof("the divert header is not added to virtual service '%s/%s': it is not in namespace '%s'", namespace, name, d.namespace)
		return false, nil
	}
	value := fmt.Sprintf("%s=%s", constants.OktetoDivertHeaderName, d.namespace)
	changed := false
	for i := range routes {
		route, ok := routes[i].(map[string]interface{})
		if !ok {
			continue
		}
		current, found, err := unstructured.NestedString(route, "headers", "request", "add", constants.OktetoDivertBaggageHeader)
		if err == nil && found && current == value {
			continue
		}
		if err := d.injectDivertHeaderIntoRoute(route); err != nil {
			oktetoLog.Infof("could not set the divert header of an HTTP route of a virtual service: %s", err.Error())
			continue
		}
		changed = true
	}
	return changed, nil
}

// divertVirtualService adds the annotation that makes Okteto divert the routes of a virtual service of the shared
// namespace. It is a patch with only the annotation, so the rest of the virtual service is not sent, nor changed
func (d *Driver) divertVirtualService(ctx context.Context, divertVS model.DivertVirtualService) error {
	patch, err := d.divertAnnotationPatch(divertVS.Routes)
	if err != nil {
		return err
	}
	return virtualservices.Patch(ctx, divertVS.Name, divertVS.Namespace, patch, d.vsClient)
}

// restoreVirtualService removes the divert annotations of a virtual service of the shared namespace
func (d *Driver) restoreVirtualService(ctx context.Context, divertVS model.DivertVirtualService) error {
	patch, err := d.restoreAnnotationPatch()
	if err != nil {
		return err
	}
	return virtualservices.Patch(ctx, divertVS.Name, divertVS.Namespace, patch, d.vsClient)
}

func (d *Driver) retryTranslateDivertHost(ctx context.Context, divertHost model.DivertHost) error {
	var err error
	for retries := 0; retries < UPDATE_CONFLICT_RETRIES; retries++ {
		vs, err := virtualservices.Get(ctx, divertHost.VirtualService, divertHost.Namespace, d.vsClient)
		if err != nil {
			return err
		}
		translatedVS, err := d.translateDivertHost(vs)
		if err != nil {
			return err
		}

		devVS, err := virtualservices.Get(ctx, divertHost.VirtualService, d.namespace, d.vsClient)
		if k8sErrors.IsNotFound(err) {
			err = virtualservices.Create(ctx, translatedVS, d.vsClient)
			if err == nil {
				return nil
			}
			if k8sErrors.IsAlreadyExists(err) {
				return nil
			}
			return err
		}
		if err != nil {
			return err
		}

		if devVS.GetLabels()[model.OktetoAutoCreateAnnotation] != "true" {
			oktetoLog.Infof("Ignoring host '%s/%s', virtual service '%s/%s'", divertHost.Namespace, divertHost.VirtualService, d.namespace, divertHost.VirtualService)
			return nil
		}

		translatedVS.SetResourceVersion(devVS.GetResourceVersion())
		err = virtualservices.Update(ctx, translatedVS, d.vsClient)
		if err == nil {
			return nil
		}
		if !k8sErrors.IsConflict(err) {
			return err
		}
	}
	return err
}

// updateEnvVar adds or updates an environment variable in the given env var slice
func updateEnvVar(envVars *[]apiv1.EnvVar, name, value string) {
	for i := range *envVars {
		if (*envVars)[i].Name == name {
			(*envVars)[i].Value = value
			return
		}
	}
	*envVars = append(*envVars, apiv1.EnvVar{
		Name:  name,
		Value: value,
	})
}
