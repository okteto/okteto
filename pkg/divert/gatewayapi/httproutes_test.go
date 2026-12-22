// Copyright 2026 The Okteto Authors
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
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func Test_UpdateHTTPRoute(t *testing.T) {
	tests := []struct {
		name     string
		route    *gatewayv1.HTTPRoute
		expected map[string]string
	}{
		{
			name:     "without annotations",
			route:    &gatewayv1.HTTPRoute{},
			expected: map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			name:     "keeps the other annotations",
			route:    &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"custom": "value"}}},
			expected: map[string]string{"custom": "value", model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			name: "replaces a stale divert header",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{model.OktetoDivertHeaderAnnotation: "other"},
			}},
			expected: map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			name: "owned by another resource",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				OwnerReferences: []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "owner"}},
			}},
			expected: map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"},
		},
		{
			name: "skips the routes between services of the divert controller",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				Labels:      map[string]string{divertRouteLabel: "true"},
				Annotations: map[string]string{"custom": "value"},
			}},
			expected: map[string]string{"custom": "value"},
		},
		{
			name: "skips the routes owned by a divert resource",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				OwnerReferences: []metav1.OwnerReference{{APIVersion: "okteto.com/v1", Kind: "Divert", Name: "test-httproute-frontend"}},
			}},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &Driver{name: "test", namespace: "cindy"}

			d.UpdateHTTPRoute("cindy", tt.route)

			require.Equal(t, tt.expected, tt.route.Annotations)
		})
	}
}

// A manifest deployed in the shared namespace itself diverts nothing, so its HTTPRoutes carry no divert key
func Test_UpdateHTTPRoute_SharedNamespace(t *testing.T) {
	route := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"custom": "value"}}}
	d := New(&model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
		Hosts:    []model.DivertHost{{HTTPRoute: "web", Namespace: "staging"}},
	}, "test", "staging", nil)

	d.UpdateHTTPRoute("staging", route)

	require.Equal(t, map[string]string{"custom": "value"}, route.Annotations)
}

// A shared namespace that diverts from another one is also a developer namespace of that one
func Test_UpdateHTTPRoute_SharedNamespaceThatDivertsFromAnotherOne(t *testing.T) {
	route := &gatewayv1.HTTPRoute{}
	d := New(&model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}, {Name: "billing", Namespace: "payments"}},
	}, "test", "staging", nil)

	d.UpdateHTTPRoute("staging", route)

	require.Equal(t, map[string]string{model.OktetoDivertHeaderAnnotation: "staging"}, route.Annotations)
}

func Test_UpdateHTTPRoute_Unstructured(t *testing.T) {
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":        "api",
			"annotations": map[string]any{"custom": "value"},
		},
	}}
	d := &Driver{name: "test", namespace: "cindy"}

	d.UpdateHTTPRoute("cindy", route)

	require.Equal(t, map[string]string{"custom": "value", model.OktetoDivertHeaderAnnotation: "cindy"}, route.GetAnnotations())
}

func Test_UpdateHTTPRoute_UnstructuredManagedByDivertController(t *testing.T) {
	route := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "gateway.networking.k8s.io/v1",
		"kind":       "HTTPRoute",
		"metadata": map[string]any{
			"name":   "okteto-api",
			"labels": map[string]any{divertRouteLabel: "true"},
		},
	}}
	d := &Driver{name: "test", namespace: "cindy"}

	d.UpdateHTTPRoute("cindy", route)

	require.Empty(t, route.GetAnnotations())
}

func Test_isManagedByDivertController(t *testing.T) {
	tests := []struct {
		name     string
		route    *gatewayv1.HTTPRoute
		expected bool
	}{
		{
			name:     "route of the user",
			route:    &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "api"}}},
			expected: false,
		},
		{
			name:     "route between services",
			route:    &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{divertRouteLabel: "true"}}},
			expected: true,
		},
		{
			name: "route owned by a divert resource",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment"}, {Kind: "Divert"}},
			}},
			expected: true,
		},
		{
			name: "route owned by another resource",
			route: &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{
				OwnerReferences: []metav1.OwnerReference{{Kind: "Deployment"}},
			}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, isManagedByDivertController(tt.route))
		})
	}
}

// An HTTPRoute of another namespace doesn't get the annotation: its requests are not only the ones of the developer
func Test_UpdateHTTPRoute_AnotherNamespace(t *testing.T) {
	route := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "web", Annotations: map[string]string{"custom": "value"}}}
	d := &Driver{name: "test", namespace: "cindy"}

	d.UpdateHTTPRoute("staging", route)

	require.Equal(t, map[string]string{"custom": "value"}, route.Annotations)
}

// Without the namespace it is deployed to, the namespace of the HTTPRoute is used
func Test_UpdateHTTPRoute_NamespaceOfTheHTTPRoute(t *testing.T) {
	other := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "staging"}}
	own := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "cindy"}}
	d := &Driver{name: "test", namespace: "cindy"}

	d.UpdateHTTPRoute("", other)
	d.UpdateHTTPRoute("", own)

	require.Empty(t, other.Annotations)
	require.Equal(t, map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"}, own.Annotations)
}

// An HTTPRoute without namespace is deployed to the developer namespace
func Test_UpdateHTTPRoute_WithoutNamespace(t *testing.T) {
	route := &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "web"}}
	d := &Driver{name: "test", namespace: "cindy"}

	d.UpdateHTTPRoute("", route)

	require.Equal(t, map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"}, route.Annotations)
}
