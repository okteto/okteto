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
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/okteto/okteto/pkg/divert/k8s"
	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	apiv1 "k8s.io/api/core/v1"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

type fakeDivertManager struct {
	mock.Mock
}

func (f *fakeDivertManager) CreateOrUpdate(ctx context.Context, d *k8s.Divert) error {
	args := f.Called(ctx, d)
	return args.Error(0)
}

func (f *fakeDivertManager) List(ctx context.Context, namespace string) ([]*k8s.Divert, error) {
	args := f.Called(ctx, namespace)
	return args.Get(0).([]*k8s.Divert), args.Error(1)
}

func (f *fakeDivertManager) Delete(ctx context.Context, name, namespace string) error {
	args := f.Called(ctx, name, namespace)
	return args.Error(0)
}

func Test_updateEnvVar(t *testing.T) {
	tests := []struct {
		name     string
		envVars  []apiv1.EnvVar
		envName  string
		envValue string
		expected []apiv1.EnvVar
	}{
		{
			name:     "empty-env-vars",
			envVars:  []apiv1.EnvVar{},
			envName:  "TEST_VAR",
			envValue: "test-value",
			expected: []apiv1.EnvVar{
				{
					Name:  "TEST_VAR",
					Value: "test-value",
				},
			},
		},
		{
			name: "update-existing-var",
			envVars: []apiv1.EnvVar{
				{
					Name:  "EXISTING_VAR",
					Value: "existing-value",
				},
				{
					Name:  "TEST_VAR",
					Value: "old-value",
				},
			},
			envName:  "TEST_VAR",
			envValue: "new-value",
			expected: []apiv1.EnvVar{
				{
					Name:  "EXISTING_VAR",
					Value: "existing-value",
				},
				{
					Name:  "TEST_VAR",
					Value: "new-value",
				},
			},
		},
		{
			name: "add-new-var",
			envVars: []apiv1.EnvVar{
				{
					Name:  "EXISTING_VAR",
					Value: "existing-value",
				},
			},
			envName:  "NEW_VAR",
			envValue: "new-value",
			expected: []apiv1.EnvVar{
				{
					Name:  "EXISTING_VAR",
					Value: "existing-value",
				},
				{
					Name:  "NEW_VAR",
					Value: "new-value",
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envVars := tt.envVars
			updateEnvVar(&envVars, tt.envName, tt.envValue)
			assert.Equal(t, tt.expected, envVars)
		})
	}
}

func Test_UpdatePod(t *testing.T) {
	tests := []struct {
		name     string
		podSpec  apiv1.PodSpec
		expected apiv1.PodSpec
		driver   *Driver
	}{
		{
			name: "empty-pod",
			podSpec: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app",
					},
				},
			},
			expected: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app",
						Env: []apiv1.EnvVar{
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"staging.svc.cluster.local"},
				},
			},
			driver: &Driver{
				name:      "test",
				namespace: "cindy",
				divert: model.DivertDeploy{
					Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
				},
			},
		},
		{
			name: "pod-with-existing-env-vars",
			podSpec: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "old-value",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"existing-search"},
				},
			},
			expected: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"staging.svc.cluster.local", "existing-search"},
				},
			},
			driver: &Driver{
				name:      "test",
				namespace: "cindy",
				divert: model.DivertDeploy{
					Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
				},
			},
		},
		{
			name: "pod-with-multiple-containers",
			podSpec: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app1",
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
						},
					},
				},
			},
			expected: apiv1.PodSpec{
				Containers: []apiv1.Container{
					{
						Name: "app1",
						Env: []apiv1.EnvVar{
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"staging.svc.cluster.local"},
				},
			},
			driver: &Driver{
				name:      "test",
				namespace: "cindy",
				divert: model.DivertDeploy{
					Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
				},
			},
		},
		{
			name: "pod-with-init-containers",
			podSpec: apiv1.PodSpec{
				InitContainers: []apiv1.Container{
					{
						Name: "app1",
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
						},
					},
				},
			},
			expected: apiv1.PodSpec{
				InitContainers: []apiv1.Container{
					{
						Name: "app1",
						Env: []apiv1.EnvVar{
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"staging.svc.cluster.local"},
				},
			},
			driver: &Driver{
				name:      "test",
				namespace: "cindy",
				divert: model.DivertDeploy{
					Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
				},
			},
		},
		{
			name: "pod-with-init-containers-and-main-containers",
			podSpec: apiv1.PodSpec{
				InitContainers: []apiv1.Container{
					{
						Name: "app1",
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
						},
					},
				},
				Containers: []apiv1.Container{
					{
						Name: "app3",
					},
				},
			},
			expected: apiv1.PodSpec{
				InitContainers: []apiv1.Container{
					{
						Name: "app1",
						Env: []apiv1.EnvVar{
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
					{
						Name: "app2",
						Env: []apiv1.EnvVar{
							{
								Name:  "EXISTING_VAR",
								Value: "value",
							},
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				Containers: []apiv1.Container{
					{
						Name: "app3",
						Env: []apiv1.EnvVar{
							{
								Name:  "OKTETO_OVERLAY_ENVIRONMENT",
								Value: "staging",
							},
							{
								Name:  "OKTETO_DIVERTED_ENVIRONMENT",
								Value: "cindy",
							},
						},
					},
				},
				DNSConfig: &apiv1.PodDNSConfig{
					Searches: []string{"staging.svc.cluster.local"},
				},
			},
			driver: &Driver{
				name:      "test",
				namespace: "cindy",
				divert: model.DivertDeploy{
					Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.driver.UpdatePod(tt.podSpec)
			assert.Equal(t, tt.expected, result)
		})
	}
}

func Test_UpdatePod_SeveralSharedNamespaces(t *testing.T) {
	d := &Driver{
		name:      "test",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Services: []model.DivertService{
				{Name: "api", Namespace: "staging"},
				{Name: "payments", Namespace: "billing"},
				{Name: "catalog", Namespace: "staging"},
			},
			Hosts: []model.DivertHost{
				{HTTPRoute: "frontend", Namespace: "web"},
				{HTTPRoute: "api", Namespace: "staging"},
			},
		},
	}

	result := d.UpdatePod(apiv1.PodSpec{
		Containers: []apiv1.Container{{Name: "app"}},
		DNSConfig:  &apiv1.PodDNSConfig{Searches: []string{"existing-search"}},
	})

	require.Equal(t, []string{"staging.svc.cluster.local", "billing.svc.cluster.local", "web.svc.cluster.local", "existing-search"}, result.DNSConfig.Searches)
	require.Equal(t, []apiv1.EnvVar{
		{Name: "OKTETO_OVERLAY_ENVIRONMENT", Value: "staging,billing,web"},
		{Name: "OKTETO_DIVERTED_ENVIRONMENT", Value: "cindy"},
	}, result.Containers[0].Env)
}

func Test_UpdatePod_OnlyHosts(t *testing.T) {
	d := &Driver{
		name:      "test",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Hosts: []model.DivertHost{{HTTPRoute: "frontend", Namespace: "staging"}},
		},
	}

	result := d.UpdatePod(apiv1.PodSpec{Containers: []apiv1.Container{{Name: "app"}}})

	require.Equal(t, []string{"staging.svc.cluster.local"}, result.DNSConfig.Searches)
	require.Equal(t, []apiv1.EnvVar{
		{Name: "OKTETO_OVERLAY_ENVIRONMENT", Value: "staging"},
		{Name: "OKTETO_DIVERTED_ENVIRONMENT", Value: "cindy"},
	}, result.Containers[0].Env)
}

// newDivert returns the divert resource the driver of the deployment "test" in the namespace "cindy" creates
func newDivert(name string, spec k8s.DivertSpec) *k8s.Divert {
	spec.DivertKey = "cindy"
	return &k8s.Divert{
		TypeMeta: metav1.TypeMeta{
			Kind:       "Divert",
			APIVersion: "okteto.com/v1",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "cindy",
			Labels:    map[string]string{model.DeployedByLabel: "test"},
		},
		Spec: spec,
	}
}

func Test_divertResources(t *testing.T) {
	d := &Driver{
		name:      "Test",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Services: []model.DivertService{
				{Name: "api", Namespace: "staging"},
				{Name: "payments", Namespace: "billing"},
			},
			Hosts: []model.DivertHost{
				{HTTPRoute: "frontend", Namespace: "staging"},
			},
		},
	}

	diverts, err := d.divertResources()

	require.NoError(t, err)
	require.Equal(t, []*k8s.Divert{
		newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"}),
		newDivert("test.service.payments", k8s.DivertSpec{Service: "payments", SharedNamespace: "billing"}),
		newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"}),
	}, diverts)
}

func Test_divertResources_SkipsTheDeveloperNamespace(t *testing.T) {
	d := &Driver{
		name:      "test",
		namespace: "staging",
		divert: model.DivertDeploy{
			Services: []model.DivertService{
				{Name: "api", Namespace: "staging"},
				{Name: "payments", Namespace: "billing"},
			},
			Hosts: []model.DivertHost{
				{HTTPRoute: "frontend", Namespace: "staging"},
			},
		},
	}

	diverts, err := d.divertResources()

	require.NoError(t, err)
	require.Len(t, diverts, 1)
	require.Equal(t, "test.service.payments", diverts[0].Name)
	require.Equal(t, k8s.DivertSpec{Service: "payments", SharedNamespace: "billing", DivertKey: "staging"}, diverts[0].Spec)
}

func Test_divertResources_Empty(t *testing.T) {
	d := &Driver{name: "test", namespace: "cindy"}

	diverts, err := d.divertResources()

	require.NoError(t, err)
	require.Empty(t, diverts)
}

// A service and an HTTPRoute, or two deployments, whose names joined with dashes are the same get different divert
// resources
func Test_divertResources_NamesDontCollide(t *testing.T) {
	service := &Driver{
		name:      "test",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Services: []model.DivertService{{Name: "httproute-frontend", Namespace: "staging"}, {Name: "b-c", Namespace: "staging"}},
			Hosts:    []model.DivertHost{{HTTPRoute: "frontend", Namespace: "staging"}},
		},
	}
	otherDeployment := &Driver{
		name:      "test-b",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Services: []model.DivertService{{Name: "c", Namespace: "staging"}},
		},
	}

	diverts, err := service.divertResources()
	require.NoError(t, err)
	others, err := otherDeployment.divertResources()
	require.NoError(t, err)

	names := []string{}
	for _, div := range append(diverts, others...) {
		names = append(names, div.Name)
	}
	require.Equal(t, []string{"test.service.httproute-frontend", "test.service.b-c", "test.httproute.frontend", "test-b.service.c"}, names)
}

// The name of a divert resource is not truncated, which could give two of them the same name
func Test_divertResources_NameTooLong(t *testing.T) {
	d := &Driver{
		name:      "test",
		namespace: "cindy",
		divert: model.DivertDeploy{
			Hosts: []model.DivertHost{{HTTPRoute: strings.Repeat("a", 240), Namespace: "staging"}},
		},
	}

	diverts, err := d.divertResources()

	require.ErrorContains(t, err, "too long")
	require.Nil(t, diverts)
}

func Test_describe(t *testing.T) {
	tests := []struct {
		name     string
		spec     k8s.DivertSpec
		expected string
	}{
		{
			name:     "service",
			spec:     k8s.DivertSpec{Service: "api", SharedNamespace: "staging"},
			expected: "Service 'staging/api'",
		},
		{
			name:     "host",
			spec:     k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"},
			expected: "Host of the HTTPRoute 'staging/frontend'",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, describe(&k8s.Divert{Spec: tt.spec}))
		})
	}
}

func Test_Deploy(t *testing.T) {
	ctx := context.Background()
	orphan := newDivert("test-old", k8s.DivertSpec{Service: "old", SharedNamespace: "staging"})
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{orphan}, nil).Once()
	dm.On("CreateOrUpdate", mock.Anything, newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})).Return(nil).Once()
	dm.On("CreateOrUpdate", mock.Anything, newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})).Return(nil).Once()
	dm.On("Delete", mock.Anything, "test-old", "cindy").Return(nil).Once()
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{
		withReady(newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"}), metav1.ConditionTrue, "applied"),
		withReady(newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"}), metav1.ConditionTrue, "applied"),
	}, nil).Once()

	d := New(&model.DivertDeploy{
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
		Hosts:    []model.DivertHost{{HTTPRoute: "frontend", Namespace: "staging"}},
	}, "test", "cindy", dm)

	err := d.Deploy(ctx)

	require.NoError(t, err)
	dm.AssertExpectations(t)
}

func Test_Deploy_RejectedDivert(t *testing.T) {
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{}, nil).Once()
	dm.On("CreateOrUpdate", mock.Anything, mock.Anything).Return(nil).Once()
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{
		withReady(newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"}), metav1.ConditionFalse, "Service 'staging/api' is not shared"),
	}, nil).Once()
	d := New(&model.DivertDeploy{Services: []model.DivertService{{Name: "api", Namespace: "staging"}}}, "test", "cindy", dm)

	err := d.Deploy(context.Background())

	require.EqualError(t, err, "error diverting service staging/api: Service 'staging/api' is not shared")
	dm.AssertExpectations(t)
}

// withReady returns the divert resource with the Ready condition that the Okteto instance reports for its spec
func withReady(div *k8s.Divert, status metav1.ConditionStatus, message string) *k8s.Divert {
	div.Generation = 2
	div.Status.Conditions = []metav1.Condition{{
		Type:               k8s.ReadyCondition,
		Status:             status,
		Message:            message,
		ObservedGeneration: div.Generation,
	}}
	return div
}

// newWaitingDriver returns a driver that waits a short time for the status of its divert resources
func newWaitingDriver(dm DivertManager) *Driver {
	d := New(&model.DivertDeploy{}, "test", "cindy", dm)
	d.readyTimeout = 200 * time.Millisecond
	d.readyInterval = time.Millisecond
	return d
}

func Test_waitUntilApplied_Nothing(t *testing.T) {
	dm := &fakeDivertManager{}

	pending, err := newWaitingDriver(dm).waitUntilApplied(context.Background(), nil)

	require.NoError(t, err)
	require.Empty(t, pending)
	dm.AssertNotCalled(t, "List", mock.Anything, mock.Anything)
}

func Test_waitUntilApplied_RejectedHost(t *testing.T) {
	host := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})
	rejected := withReady(host.DeepCopy(), metav1.ConditionFalse, "HTTPRoute 'staging/frontend' not found")
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{rejected}, nil).Once()

	pending, err := newWaitingDriver(dm).waitUntilApplied(context.Background(), []*k8s.Divert{host})

	require.EqualError(t, err, "error diverting host staging/frontend: HTTPRoute 'staging/frontend' not found")
	require.Empty(t, pending)
}

func Test_waitUntilApplied_WaitsForTheStatus(t *testing.T) {
	api := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	// The status of the spec that the divert resource had before
	stale := withReady(api.DeepCopy(), metav1.ConditionFalse, "Service 'staging/api' is not shared")
	stale.Generation = 3
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{}, nil).Once()
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{api.DeepCopy()}, nil).Once()
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{stale}, nil).Once()
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{withReady(api.DeepCopy(), metav1.ConditionTrue, "applied")}, nil).Once()

	pending, err := newWaitingDriver(dm).waitUntilApplied(context.Background(), []*k8s.Divert{api})

	require.NoError(t, err)
	require.Empty(t, pending)
	dm.AssertExpectations(t)
}

func Test_waitUntilApplied_InstanceWithoutStatus(t *testing.T) {
	api := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{api.DeepCopy()}, nil)
	d := newWaitingDriver(dm)
	d.readyTimeout = 20 * time.Millisecond

	pending, err := d.waitUntilApplied(context.Background(), []*k8s.Divert{api})

	require.NoError(t, err)
	require.Equal(t, []string{"test.service.api"}, pending)
}

// Only the divert resources without a status are not confirmed
func Test_waitUntilApplied_SomeWithoutStatus(t *testing.T) {
	api := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	web := newDivert("test.service.web", k8s.DivertSpec{Service: "web", SharedNamespace: "staging"})
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{withReady(api.DeepCopy(), metav1.ConditionTrue, "applied"), web.DeepCopy()}, nil)
	d := newWaitingDriver(dm)
	d.readyTimeout = 20 * time.Millisecond

	pending, err := d.waitUntilApplied(context.Background(), []*k8s.Divert{api, web})

	require.NoError(t, err)
	require.Equal(t, []string{"test.service.web"}, pending)
}

func Test_waitUntilApplied_ListError(t *testing.T) {
	api := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{}, assert.AnError).Once()

	pending, err := newWaitingDriver(dm).waitUntilApplied(context.Background(), []*k8s.Divert{api})

	require.ErrorIs(t, err, assert.AnError)
	require.Empty(t, pending)
}

func Test_waitUntilApplied_ContextCancelled(t *testing.T) {
	api := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{api.DeepCopy()}, nil)
	d := newWaitingDriver(dm)
	d.readyTimeout = time.Minute
	d.readyInterval = time.Minute

	pending, err := d.waitUntilApplied(ctx, []*k8s.Divert{api})

	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, pending)
}

func Test_Deploy_ListError(t *testing.T) {
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{}, assert.AnError).Once()

	d := New(&model.DivertDeploy{
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}, "test", "cindy", dm)

	err := d.Deploy(context.Background())

	require.ErrorIs(t, err, assert.AnError)
	dm.AssertNotCalled(t, "CreateOrUpdate", mock.Anything, mock.Anything)
}

func Test_Deploy_DeleteOrphanError(t *testing.T) {
	orphan := newDivert("test-old", k8s.DivertSpec{Service: "old", SharedNamespace: "staging"})
	dm := &fakeDivertManager{}
	dm.On("List", mock.Anything, "cindy").Return([]*k8s.Divert{orphan}, nil).Once()
	dm.On("CreateOrUpdate", mock.Anything, mock.Anything).Return(nil).Once()
	dm.On("Delete", mock.Anything, "test-old", "cindy").Return(assert.AnError).Once()

	d := New(&model.DivertDeploy{
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}, "test", "cindy", dm)

	err := d.Deploy(context.Background())

	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "error deleting orphan divert resources")
}

func Test_deployDivertResources_Success(t *testing.T) {
	ctx := context.Background()
	service := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	host := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	dm.On("CreateOrUpdate", mock.Anything, service).Return(nil).Once()
	dm.On("CreateOrUpdate", mock.Anything, host).Return(nil).Once()

	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(ctx, []*k8s.Divert{service, host})

	require.NoError(t, err)
	dm.AssertExpectations(t)
}

func Test_deployDivertResources_Nothing(t *testing.T) {
	dm := &fakeDivertManager{}
	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(context.Background(), nil)

	require.NoError(t, err)
	dm.AssertNotCalled(t, "CreateOrUpdate", mock.Anything, mock.Anything)
}

func Test_deployDivertResources_ServiceError(t *testing.T) {
	service := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	other := newDivert("test.service.payments", k8s.DivertSpec{Service: "payments", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	dm.On("CreateOrUpdate", mock.Anything, service).Return(assert.AnError).Once()

	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(context.Background(), []*k8s.Divert{service, other})

	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "error diverting service staging/api")
	dm.AssertNumberOfCalls(t, "CreateOrUpdate", 1)
}

func Test_deployDivertResources_HostError(t *testing.T) {
	host := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	dm.On("CreateOrUpdate", mock.Anything, host).Return(assert.AnError).Once()

	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(context.Background(), []*k8s.Divert{host})

	require.ErrorIs(t, err, assert.AnError)
	require.EqualError(t, err, fmt.Sprintf("error diverting host staging/frontend: %s", assert.AnError))
}

// serviceRequiredError returns the error of a cluster whose Divert CRD doesn't know about hosts
func serviceRequiredError(name string) error {
	return k8sErrors.NewInvalid(
		schema.GroupKind{Group: "okteto.com", Kind: "Divert"},
		name,
		field.ErrorList{field.Required(field.NewPath("spec", "service"), "")},
	)
}

func Test_deployDivertResources_HostNotSupportedByTheCluster(t *testing.T) {
	host := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})
	rejected := serviceRequiredError(host.Name)

	dm := &fakeDivertManager{}
	dm.On("CreateOrUpdate", mock.Anything, host).Return(rejected).Once()

	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(context.Background(), []*k8s.Divert{host})

	require.ErrorIs(t, err, rejected)
	require.ErrorContains(t, err, "error diverting host staging/frontend: your Okteto instance doesn't support 'deploy.divert.hosts' with HTTPRoutes, upgrade it to a version that supports it and make sure the Okteto CRDs of the cluster are up to date")
}

func Test_isHostDivertNotSupported(t *testing.T) {
	host := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})
	service := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	tests := []struct {
		name     string
		divert   *k8s.Divert
		err      error
		expected bool
	}{
		{
			name:     "host rejected because the service is required",
			divert:   host,
			err:      serviceRequiredError(host.Name),
			expected: true,
		},
		{
			name:   "host rejected because of another field",
			divert: host,
			err: k8sErrors.NewInvalid(
				schema.GroupKind{Group: "okteto.com", Kind: "Divert"},
				host.Name,
				field.ErrorList{field.Required(field.NewPath("spec", "divertKey"), "")},
			),
			expected: false,
		},
		{
			name:     "host with another error",
			divert:   host,
			err:      assert.AnError,
			expected: false,
		},
		{
			name:     "service rejected because the service is required",
			divert:   service,
			err:      serviceRequiredError(service.Name),
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, isHostDivertNotSupported(tt.divert, tt.err))
		})
	}
}

func Test_deployDivertResources_ContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	dm := &fakeDivertManager{}
	d := &Driver{name: "test", namespace: "cindy", divertManager: dm}

	err := d.deployDivertResources(ctx, []*k8s.Divert{
		newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"}),
	})

	require.ErrorIs(t, err, context.Canceled)
	dm.AssertNotCalled(t, "CreateOrUpdate", mock.Anything, mock.Anything)
}

func Test_deleteOrphanDiverts_Success(t *testing.T) {
	ctx := context.Background()
	declaredService := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	declaredHost := newDivert("test.httproute.frontend", k8s.DivertSpec{HTTPRoute: "frontend", SharedNamespace: "staging"})
	orphanService := newDivert("test-old", k8s.DivertSpec{Service: "old", SharedNamespace: "staging"})
	orphanHost := newDivert("test-httproute-old", k8s.DivertSpec{HTTPRoute: "old", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	dm.On("Delete", mock.Anything, "test-old", "cindy").Return(nil).Once()
	dm.On("Delete", mock.Anything, "test-httproute-old", "cindy").Return(nil).Once()

	d := &Driver{
		name:          "test",
		namespace:     "cindy",
		divertManager: dm,
	}
	existing := []*k8s.Divert{declaredService, declaredHost, orphanService, orphanHost}

	err := d.deleteOrphanDiverts(ctx, existing, []*k8s.Divert{declaredService, declaredHost})

	require.NoError(t, err)
	dm.AssertExpectations(t)
	dm.AssertNumberOfCalls(t, "Delete", 2)
}

func Test_deleteOrphanDiverts_KeepsTheOnesOfOtherDeployments(t *testing.T) {
	other := newDivert("other-api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})
	other.Labels = map[string]string{model.DeployedByLabel: "other"}
	unlabeled := newDivert("manual", k8s.DivertSpec{Service: "manual", SharedNamespace: "staging"})
	unlabeled.Labels = nil

	dm := &fakeDivertManager{}
	d := &Driver{
		name:          "test",
		namespace:     "cindy",
		divertManager: dm,
	}

	err := d.deleteOrphanDiverts(context.Background(), []*k8s.Divert{other, unlabeled}, nil)

	require.NoError(t, err)
	dm.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func Test_deleteOrphanDiverts_NoOrphans(t *testing.T) {
	declared := newDivert("test.service.api", k8s.DivertSpec{Service: "api", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	d := &Driver{
		name:          "test",
		namespace:     "cindy",
		divertManager: dm,
	}

	err := d.deleteOrphanDiverts(context.Background(), []*k8s.Divert{declared}, []*k8s.Divert{declared})

	require.NoError(t, err)
	dm.AssertNotCalled(t, "Delete", mock.Anything, mock.Anything, mock.Anything)
}

func Test_deleteOrphanDiverts_DeleteError(t *testing.T) {
	orphan := newDivert("test-old", k8s.DivertSpec{Service: "old", SharedNamespace: "staging"})

	dm := &fakeDivertManager{}
	dm.On("Delete", mock.Anything, "test-old", "cindy").Return(assert.AnError).Once()

	d := &Driver{
		name:          "test",
		namespace:     "cindy",
		divertManager: dm,
	}

	err := d.deleteOrphanDiverts(context.Background(), []*k8s.Divert{orphan}, nil)

	require.ErrorIs(t, err, assert.AnError)
	dm.AssertExpectations(t)
}

// An Okteto instance without the divert resources can't divert: the deploy fails instead of reporting a divert that
// nobody applies
func Test_Deploy_InstanceWithoutDivertResources(t *testing.T) {
	d := New(&model.DivertDeploy{
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}, "test", "cindy", nil)

	err := d.Deploy(context.Background())

	require.ErrorIs(t, err, ErrDivertNotSupported)
}

func Test_Destroy_InstanceWithoutDivertResources(t *testing.T) {
	d := New(&model.DivertDeploy{
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}, "test", "cindy", nil)

	err := d.Destroy(context.Background())

	require.NoError(t, err)
}
