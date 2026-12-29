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
	"github.com/okteto/okteto/pkg/divert/k8s"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// divertRouteLabel is the label of the HTTPRoutes the divert controller creates to route the traffic between services
const divertRouteLabel = "divert.okteto.com/route"

// UpdateHTTPRoute sets the divert header annotation of an HTTPRoute deployed by the manifest with the divert section,
// so the requests to its hosts carry the divert key of the developer namespace. The HTTPRoutes managed by the divert
// controller are skipped: it is the one that decides the headers they set. So are all of them when the manifest is
// deployed in the shared namespace itself: nothing is diverted from it, so there is no divert key to carry.
//
// Only the HTTPRoutes of the developer namespace get it: the requests of an HTTPRoute of another namespace are not
// only the ones of the developer. The namespace is the one the HTTPRoute is deployed to, or the one of the HTTPRoute
// if it is empty. An HTTPRoute without namespace is deployed to the developer namespace
func (d *Driver) UpdateHTTPRoute(namespace string, route metav1.Object) {
	if isManagedByDivertController(route) || !d.divert.IsDivertedFrom(d.namespace) {
		return
	}
	if namespace == "" {
		namespace = route.GetNamespace()
	}
	if namespace != "" && namespace != d.namespace {
		oktetoLog.Infof("the divert header annotation is not added to HTTPRoute '%s/%s': it is not in namespace '%s'", namespace, route.GetName(), d.namespace)
		return
	}

	annotations := route.GetAnnotations()
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[model.OktetoDivertHeaderAnnotation] = d.namespace
	route.SetAnnotations(annotations)
}

// isManagedByDivertController returns true for the HTTPRoutes the divert controller creates: the ones that route the
// traffic between services, and the ones it generates for the diverted hosts, which are owned by a divert resource
func isManagedByDivertController(route metav1.Object) bool {
	if _, ok := route.GetLabels()[divertRouteLabel]; ok {
		return true
	}
	for _, owner := range route.GetOwnerReferences() {
		if owner.Kind == k8s.DivertKind {
			return true
		}
	}
	return false
}
