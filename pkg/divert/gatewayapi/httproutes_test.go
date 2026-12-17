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
	"context"
	"testing"

	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	k8stesting "k8s.io/client-go/testing"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclientset "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
	gatewayfake "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned/fake"
)

// httpRouteAnnotations returns the annotations of the HTTPRoutes of a namespace, by name
func httpRouteAnnotations(t *testing.T, c *gatewayfake.Clientset, namespace string) map[string]map[string]string {
	t.Helper()
	routes, err := c.GatewayV1().HTTPRoutes(namespace).List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	result := map[string]map[string]string{}
	for i := range routes.Items {
		result[routes.Items[i].Name] = routes.Items[i].Annotations
	}
	return result
}

// gatewayClientProvider returns the provider of the given client
func gatewayClientProvider(c gatewayclientset.Interface) GatewayClientProvider {
	return func() (gatewayclientset.Interface, error) {
		return c, nil
	}
}

func newHTTPRoute(name, namespace string, annotations map[string]string) *gatewayv1.HTTPRoute {
	return &gatewayv1.HTTPRoute{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Namespace:   namespace,
			Annotations: annotations,
		},
	}
}

// patchActions returns the number of patches received by the client
func patchActions(c *gatewayfake.Clientset) int {
	count := 0
	for _, action := range c.Actions() {
		if action.GetVerb() == "patch" {
			count++
		}
	}
	return count
}

func Test_injectDivertHeaderIntoHTTPRoutes(t *testing.T) {
	generated := newHTTPRoute("frontend", "cindy", nil)
	generated.OwnerReferences = []metav1.OwnerReference{{APIVersion: "okteto.com/v1", Kind: "Divert", Name: "test-httproute-frontend"}}
	mesh := newHTTPRoute("okteto-api", "cindy", nil)
	mesh.Labels = map[string]string{divertRouteLabel: "true"}
	ownedByOther := newHTTPRoute("owned", "cindy", nil)
	ownedByOther.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "Deployment", Name: "owner"}}

	c := gatewayfake.NewSimpleClientset(
		newHTTPRoute("api", "cindy", nil),
		newHTTPRoute("web", "cindy", map[string]string{"custom": "value"}),
		newHTTPRoute("stale", "cindy", map[string]string{model.OktetoDivertHeaderAnnotation: "other"}),
		newHTTPRoute("done", "cindy", map[string]string{model.OktetoDivertHeaderAnnotation: "cindy"}),
		ownedByOther,
		generated,
		mesh,
		newHTTPRoute("api", "staging", nil),
	)
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.NoError(t, err)
	require.Equal(t, map[string]map[string]string{
		"api":        {model.OktetoDivertHeaderAnnotation: "cindy"},
		"web":        {"custom": "value", model.OktetoDivertHeaderAnnotation: "cindy"},
		"stale":      {model.OktetoDivertHeaderAnnotation: "cindy"},
		"done":       {model.OktetoDivertHeaderAnnotation: "cindy"},
		"owned":      {model.OktetoDivertHeaderAnnotation: "cindy"},
		"frontend":   nil,
		"okteto-api": nil,
	}, httpRouteAnnotations(t, c, "cindy"))
	require.Equal(t, map[string]map[string]string{"api": nil}, httpRouteAnnotations(t, c, "staging"))
	require.Equal(t, 4, patchActions(c))
}

func Test_injectDivertHeaderIntoHTTPRoutes_NoRoutes(t *testing.T) {
	c := gatewayfake.NewSimpleClientset()
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.NoError(t, err)
	require.Zero(t, patchActions(c))
}

func Test_injectDivertHeaderIntoHTTPRoutes_GatewayAPINotInstalled(t *testing.T) {
	c := gatewayfake.NewSimpleClientset()
	c.PrependReactor("list", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, k8sErrors.NewNotFound(schema.GroupResource{Group: "gateway.networking.k8s.io", Resource: "httproutes"}, "")
	})
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.NoError(t, err)
}

func Test_injectDivertHeaderIntoHTTPRoutes_ClientError(t *testing.T) {
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: func() (gatewayclientset.Interface, error) {
		return nil, assert.AnError
	}}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "error creating gateway api client")
}

func Test_injectDivertHeaderIntoHTTPRoutes_ListError(t *testing.T) {
	c := gatewayfake.NewSimpleClientset()
	c.PrependReactor("list", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, assert.AnError
	})
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "error listing the httproutes of the namespace 'cindy'")
}

func Test_injectDivertHeaderIntoHTTPRoutes_PatchError(t *testing.T) {
	c := gatewayfake.NewSimpleClientset(newHTTPRoute("api", "cindy", nil))
	c.PrependReactor("patch", "httproutes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, assert.AnError
	})
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(context.Background())

	require.ErrorIs(t, err, assert.AnError)
	require.ErrorContains(t, err, "error setting the divert header of httproute cindy/api")
}

func Test_injectDivertHeaderIntoHTTPRoutes_ContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := gatewayfake.NewSimpleClientset(newHTTPRoute("api", "cindy", nil))
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoutes(ctx)

	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, patchActions(c))
}

// The patch only sets the annotation, so it doesn't revert what changed in the HTTPRoute since it was listed
func Test_injectDivertHeaderIntoHTTPRoute_KeepsConcurrentChanges(t *testing.T) {
	ctx := context.Background()
	listed := newHTTPRoute("api", "cindy", nil)
	current := newHTTPRoute("api", "cindy", map[string]string{"concurrent": "change"})
	current.Spec.Hostnames = []gatewayv1.Hostname{"api-cindy.okteto.example.com"}
	c := gatewayfake.NewSimpleClientset(current)
	d := &Driver{name: "test", namespace: "cindy", getGatewayClient: gatewayClientProvider(c)}

	err := d.injectDivertHeaderIntoHTTPRoute(ctx, c, listed)

	require.NoError(t, err)
	result, err := c.GatewayV1().HTTPRoutes("cindy").Get(ctx, "api", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, map[string]string{"concurrent": "change", model.OktetoDivertHeaderAnnotation: "cindy"}, result.Annotations)
	require.Equal(t, []gatewayv1.Hostname{"api-cindy.okteto.example.com"}, result.Spec.Hostnames)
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
