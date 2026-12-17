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
	"encoding/json"
	"fmt"

	"github.com/okteto/okteto/pkg/divert/k8s"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	k8sErrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayclientset "sigs.k8s.io/gateway-api/pkg/client/clientset/versioned"
)

// divertRouteLabel is the label of the HTTPRoutes the divert controller creates to route the traffic between services
const divertRouteLabel = "divert.okteto.com/route"

// injectDivertHeaderIntoHTTPRoutes applies the divert header annotation to the HTTPRoutes of the developer namespace, so the requests
// to their hosts carry the divert key of the namespace. The HTTPRoutes managed by the divert controller are skipped:
// it is the one that decides the headers they set.
func (d *Driver) injectDivertHeaderIntoHTTPRoutes(ctx context.Context) error {
	gatewayClient, err := d.getGatewayClient()
	if err != nil {
		return fmt.Errorf("error creating gateway api client: %w", err)
	}

	routes, err := gatewayClient.GatewayV1().HTTPRoutes(d.namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		// The Gateway API is not installed in the cluster: there are no HTTPRoutes to divert
		if k8sErrors.IsNotFound(err) {
			oktetoLog.Infof("skipping the divert header of httproutes: %s", err)
			return nil
		}
		return fmt.Errorf("error listing the httproutes of the namespace '%s': %w", d.namespace, err)
	}

	for i := range routes.Items {
		if err := ctx.Err(); err != nil {
			return err
		}
		route := &routes.Items[i]
		if isManagedByDivertController(route) {
			continue
		}
		if err := d.injectDivertHeaderIntoHTTPRoute(ctx, gatewayClient, route); err != nil {
			return fmt.Errorf("error setting the divert header of httproute %s/%s: %w", route.Namespace, route.Name, err)
		}
	}
	return nil
}

// injectDivertHeaderIntoHTTPRoute applies the divert header annotation to an HTTPRoute of the developer namespace.
// It uses a merge patch so the API server applies the annotation over the latest version of the HTTPRoute
func (d *Driver) injectDivertHeaderIntoHTTPRoute(ctx context.Context, gatewayClient gatewayclientset.Interface, route *gatewayv1.HTTPRoute) error {
	if route.Annotations[model.OktetoDivertHeaderAnnotation] == d.namespace {
		return nil
	}

	patch, err := json.Marshal(map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				model.OktetoDivertHeaderAnnotation: d.namespace,
			},
		},
	})
	if err != nil {
		return err
	}

	oktetoLog.Infof("patching httproute %s/%s", route.Namespace, route.Name)
	_, err = gatewayClient.GatewayV1().HTTPRoutes(d.namespace).Patch(ctx, route.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// isManagedByDivertController returns true for the HTTPRoutes the divert controller creates: the ones that route the
// traffic between services, and the ones it generates for the diverted hosts, which are owned by a divert resource
func isManagedByDivertController(route *gatewayv1.HTTPRoute) bool {
	if _, ok := route.Labels[divertRouteLabel]; ok {
		return true
	}
	for i := range route.OwnerReferences {
		if route.OwnerReferences[i].Kind == k8s.DivertKind {
			return true
		}
	}
	return false
}
