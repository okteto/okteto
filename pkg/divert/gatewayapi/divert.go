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

package gatewayapi

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/divert/k8s"
	"github.com/okteto/okteto/pkg/format"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	apiv1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	divertCRDMaxLength = 253

	// readyTimeout is how long a deploy waits for the Okteto instance to tell whether it applied the divert
	// resources. The instances that don't tell make every deploy wait for it, so it is short
	readyTimeout = 5 * time.Second
	// readyInterval is the time between two checks of the status of the divert resources
	readyInterval = 250 * time.Millisecond

	// serviceDivertKind and hostDivertKind are the kinds of divert resources, in their names
	serviceDivertKind = "service"
	hostDivertKind    = "httproute"
)

// ErrDivertNotSupported is the error of a deploy with divert in an Okteto instance without the divert resources
var ErrDivertNotSupported = errors.New("your Okteto instance doesn't support Divert with the gateway-api driver: upgrade it to a version that supports it and make sure Divert is enabled")

// DivertManager interface defines the methods for managing divert resources
type DivertManager interface {
	CreateOrUpdate(ctx context.Context, d *k8s.Divert) error
	List(ctx context.Context, namespace string) ([]*k8s.Divert, error)
	Delete(ctx context.Context, name, namespace string) error
}

// Driver implements the gateway-api divert driver
type Driver struct {
	name          string
	namespace     string
	divert        model.DivertDeploy
	divertManager DivertManager
	readyTimeout  time.Duration
	readyInterval time.Duration
}

// New returns the gateway-api divert driver. divertManager is nil when the Okteto instance doesn't have the divert
// resources: Deploy then fails with ErrDivertNotSupported
func New(divert *model.DivertDeploy, name, namespace string, divertManager DivertManager) *Driver {
	return &Driver{
		name:          name,
		namespace:     namespace,
		divert:        *divert,
		divertManager: divertManager,
		readyTimeout:  readyTimeout,
		readyInterval: readyInterval,
	}
}

func (d *Driver) Deploy(ctx context.Context) error {
	if d.divertManager == nil {
		return ErrDivertNotSupported
	}

	oktetoLog.Spinner(fmt.Sprintf("Diverting to namespace %s...", d.namespace))
	oktetoLog.StartSpinner()
	defer oktetoLog.StopSpinner()
	existing, err := d.divertManager.List(ctx, d.namespace)
	if err != nil {
		return err
	}

	diverts, err := d.divertResources()
	if err != nil {
		return err
	}
	if err := d.deployDivertResources(ctx, diverts); err != nil {
		return err
	}

	if err := d.deleteOrphanDiverts(ctx, existing, diverts); err != nil {
		return fmt.Errorf("error deleting orphan divert resources: %w", err)
	}

	pending, err := d.waitUntilApplied(ctx, diverts)
	if err != nil {
		return err
	}

	oktetoLog.StopSpinner()
	for _, div := range diverts {
		if slices.Contains(pending, div.Name) {
			oktetoLog.Information("%s configured to be diverted, but your Okteto instance hasn't confirmed it yet", describe(div))
			continue
		}
		oktetoLog.Success("%s successfully diverted", describe(div))
	}
	return nil
}

// Destroy implements the interface divert.Driver
// nolint:unparam
func (d *Driver) Destroy(_ context.Context) error {
	oktetoLog.Success("Divert from '%s' successfully destroyed", strings.Join(d.divert.SharedNamespaces(), ", "))
	return nil
}

func (d *Driver) UpdatePod(pod apiv1.PodSpec) apiv1.PodSpec {
	sharedNamespaces := d.divert.SharedNamespaces()

	if pod.DNSConfig == nil {
		pod.DNSConfig = &apiv1.PodDNSConfig{}
	}
	if pod.DNSConfig.Searches == nil {
		pod.DNSConfig.Searches = []string{}
	}
	searches := make([]string, 0, len(sharedNamespaces)+len(pod.DNSConfig.Searches))
	for _, sharedNamespace := range sharedNamespaces {
		searches = append(searches, fmt.Sprintf("%s.svc.cluster.local", sharedNamespace))
	}
	searches = append(searches, pod.DNSConfig.Searches...)
	pod.DNSConfig.Searches = searches

	// The environment variable holds every namespace that is diverted from, in the order they are declared: a pod
	// doesn't know which of the diverted services selects it
	sharedNamespace := strings.Join(sharedNamespaces, ",")

	// Add or update environment variables for all containers
	for i := range pod.InitContainers {
		updateEnvVar(&pod.InitContainers[i].Env, constants.OktetoOverlayEnvironmentEnvVar, sharedNamespace)
		updateEnvVar(&pod.InitContainers[i].Env, constants.OktetoDivertedEnvironmentEnvVar, d.namespace)
	}

	for i := range pod.Containers {
		updateEnvVar(&pod.Containers[i].Env, constants.OktetoOverlayEnvironmentEnvVar, sharedNamespace)
		updateEnvVar(&pod.Containers[i].Env, constants.OktetoDivertedEnvironmentEnvVar, d.namespace)
	}

	return pod
}

// UpdateVirtualServiceRoutes does nothing: the gateway-api driver doesn't divert virtual services
func (*Driver) UpdateVirtualServiceRoutes(_, _ string, _ []interface{}) (bool, error) {
	return false, nil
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

// divertResources returns the divert resources of the services and the hosts to divert, in the order they are
// declared. The ones of the developer namespace itself are skipped: there is nothing to divert from it
func (d *Driver) divertResources() ([]*k8s.Divert, error) {
	result := make([]*k8s.Divert, 0, len(d.divert.Services)+len(d.divert.Hosts))
	for _, svc := range d.divert.Services {
		if svc.Namespace == d.namespace {
			continue
		}
		div, err := d.newDivert(serviceDivertKind, svc.Name, k8s.DivertSpec{
			Service:         svc.Name,
			SharedNamespace: svc.Namespace,
			DivertKey:       d.namespace,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, div)
	}
	for _, host := range d.divert.Hosts {
		if host.Namespace == d.namespace {
			continue
		}
		div, err := d.newDivert(hostDivertKind, host.HTTPRoute, k8s.DivertSpec{
			HTTPRoute:       host.HTTPRoute,
			SharedNamespace: host.Namespace,
			DivertKey:       d.namespace,
		})
		if err != nil {
			return nil, err
		}
		result = append(result, div)
	}
	return result, nil
}

// newDivert returns the divert resource of this deployment for the service or the HTTPRoute with the given name. It is
// named "<deployment>.<kind>.<name>": the name of the deployment has no dots and the kind is fixed, so two divert
// resources of the same deployment, or of two deployments, never get the same name. It only changes when the name of
// the deployment or the name of what it diverts changes. It is not truncated, which would bring the same names back
func (d *Driver) newDivert(kind, name string, spec k8s.DivertSpec) (*k8s.Divert, error) {
	divertName := fmt.Sprintf("%s.%s.%s", format.ResourceK8sMetaString(d.name), kind, name)
	if len(divertName) > divertCRDMaxLength {
		return nil, fmt.Errorf("the name of the %s '%s/%s' is too long to divert it from '%s': the name of its divert resource, '%s', must have at most %d characters", kind, spec.SharedNamespace, name, d.name, divertName, divertCRDMaxLength)
	}
	return &k8s.Divert{
		TypeMeta: metav1.TypeMeta{
			Kind:       k8s.DivertKind,
			APIVersion: fmt.Sprintf("%s/%s", k8s.GroupName, k8s.GroupVersion),
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      divertName,
			Namespace: d.namespace,
			Labels: map[string]string{
				model.DeployedByLabel: format.ResourceK8sMetaString(d.name),
			},
		},
		Spec: spec,
	}, nil
}

// describe returns what a divert resource diverts, to be shown to the user
func describe(div *k8s.Divert) string {
	if div.IsHost() {
		return fmt.Sprintf("Host of the HTTPRoute '%s/%s'", div.Spec.SharedNamespace, div.Spec.HTTPRoute)
	}
	return fmt.Sprintf("Service '%s/%s'", div.Spec.SharedNamespace, div.Spec.Service)
}

// divertError returns the error of a divert resource that can't be applied, to be shown to the user
func divertError(div *k8s.Divert, err error) error {
	if div.IsHost() {
		return fmt.Errorf("error diverting host %s/%s: %w", div.Spec.SharedNamespace, div.Spec.HTTPRoute, err)
	}
	return fmt.Errorf("error diverting service %s/%s: %w", div.Spec.SharedNamespace, div.Spec.Service, err)
}

func (d *Driver) deployDivertResources(ctx context.Context, diverts []*k8s.Divert) error {
	for _, div := range diverts {
		select {
		case <-ctx.Done():
			oktetoLog.Infof("deployDivert context cancelled")
			return ctx.Err()
		default:
			// As divert resources are created or updated only here, and they are scoped to the developer namespace
			// we don't handle a conflict error to retry the change. If that situation changes, we should add
			// a retry mechanism to handle conflicts.
			oktetoLog.Debugf("creating or updating divert resource '%s/%s'", div.Namespace, div.Name)
			if err := d.divertManager.CreateOrUpdate(ctx, div); err != nil {
				oktetoLog.Infof("error creating or updating divert resource '%s/%s': %s", div.Namespace, div.Name, err)
				if isHostDivertNotSupported(div, err) {
					err = fmt.Errorf("your Okteto instance doesn't support 'deploy.divert.hosts' with HTTPRoutes, upgrade it to a version that supports it and make sure the Okteto CRDs of the cluster are up to date: %w", err)
				}
				return divertError(div, err)
			}
			oktetoLog.Debugf("Divert resource '%s/%s' created or updated", div.Namespace, div.Name)
		}
	}

	return nil
}

// waitUntilApplied waits for the Okteto instance to report that it applied the given divert resources, and fails
// with its reason if it rejected one, like the divert of a service that its owner didn't share. The Okteto instances
// that don't report the status of the divert resources apply them silently, so it is not an error that some have no
// status after readyTimeout: their names are returned.
func (d *Driver) waitUntilApplied(ctx context.Context, diverts []*k8s.Divert) ([]string, error) {
	if len(diverts) == 0 {
		return nil, nil
	}

	timeout := time.NewTimer(d.readyTimeout)
	defer timeout.Stop()
	ticker := time.NewTicker(d.readyInterval)
	defer ticker.Stop()
	for {
		existing, err := d.divertManager.List(ctx, d.namespace)
		if err != nil {
			return nil, err
		}
		pending, err := checkApplied(diverts, existing)
		if err != nil {
			return nil, err
		}
		if len(pending) == 0 {
			return nil, nil
		}

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timeout.C:
			oktetoLog.Infof("the status of the divert resources was not reported after %s, continuing", d.readyTimeout)
			return pending, nil
		case <-ticker.C:
		}
	}
}

// checkApplied looks for the status of the declared divert resources in the existing ones. It returns an error if
// one was rejected, and the names of the ones whose status is still unknown
func checkApplied(declared, existing []*k8s.Divert) ([]string, error) {
	byName := make(map[string]*k8s.Divert, len(existing))
	for _, div := range existing {
		byName[div.Name] = div
	}

	var pending []string
	for _, div := range declared {
		ready := readyCondition(byName[div.Name])
		if ready == nil {
			pending = append(pending, div.Name)
			continue
		}
		if ready.Status == metav1.ConditionFalse {
			return nil, divertError(div, errors.New(ready.Message))
		}
	}
	return pending, nil
}

// readyCondition returns the Ready condition of a divert resource, or nil if the Okteto instance didn't report it for
// its current spec yet
func readyCondition(div *k8s.Divert) *metav1.Condition {
	if div == nil {
		return nil
	}
	for i := range div.Status.Conditions {
		condition := &div.Status.Conditions[i]
		if condition.Type == k8s.ReadyCondition && condition.ObservedGeneration == div.Generation {
			return condition
		}
	}
	return nil
}

// isHostDivertNotSupported returns true if the divert resource of a host was rejected because the Divert CRD of the
// cluster doesn't know about hosts yet: it drops the HTTPRoute and requires the service
func isHostDivertNotSupported(div *k8s.Divert, err error) bool {
	return div.IsHost() && k8sErrors.IsInvalid(err) && strings.Contains(err.Error(), "spec.service")
}

// deleteOrphanDiverts deletes, from the existing divert resources of the namespace, the ones created by this
// deployment that are no longer declared. The divert resources of other deployments of the namespace are not touched.
func (d *Driver) deleteOrphanDiverts(ctx context.Context, existing, diverts []*k8s.Divert) error {
	declared := make(map[string]bool, len(diverts))
	for _, div := range diverts {
		declared[div.Name] = true
	}

	divertToDelete := make([]string, 0)
	for _, div := range existing {
		if div.Labels[model.DeployedByLabel] != format.ResourceK8sMetaString(d.name) {
			continue
		}
		if declared[div.Name] {
			continue
		}

		divertToDelete = append(divertToDelete, div.Name)
	}

	for _, name := range divertToDelete {
		if err := d.divertManager.Delete(ctx, name, d.namespace); err != nil {
			oktetoLog.Infof("failed to delete divert '%s/%s': %s", d.namespace, name, err.Error())
			return err
		}

		oktetoLog.Debugf("deleted divert '%s/%s'", d.namespace, name)
	}

	return nil
}
