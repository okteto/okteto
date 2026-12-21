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

package divert

import (
	"context"
	"fmt"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/divert/gatewayapi"
	"github.com/okteto/okteto/pkg/divert/istio"
	"github.com/okteto/okteto/pkg/divert/k8s"
	"github.com/okteto/okteto/pkg/divert/noop"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/k8s/virtualservices"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	apiv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type Driver interface {
	Deploy(ctx context.Context) error
	Destroy(ctx context.Context) error
	UpdatePod(spec apiv1.PodSpec) apiv1.PodSpec
	// UpdateVirtualServiceRoutes applies the divert transformations to the HTTP routes of the virtual service with the
	// given name and namespace, as they were sent: every field it doesn't change is kept, also the ones that no version
	// of the Istio API that the CLI knows has. It returns whether it changed any route
	UpdateVirtualServiceRoutes(name, namespace string, routes []interface{}) (bool, error)
	// UpdateHTTPRoute modifies an HTTPRoute that is being deployed by the manifest with the divert section to the given
	// namespace
	UpdateHTTPRoute(namespace string, route metav1.Object)
}

func New(divert *model.DivertDeploy, name, namespace string, c kubernetes.Interface, _ *io.Controller) (Driver, error) {
	if !okteto.IsOkteto() {
		return nil, oktetoErrors.ErrDivertNotSupported
	}

	switch divert.Driver {
	// Loading the manifest translates the legacy nginx driver into gateway-api, but older CLIs send nginx to
	// the remote runner in OKTETO_DEPLOYABLE, which isn't loaded as a manifest
	case constants.OktetoDivertGatewayAPIDriver, constants.OktetoDivertLegacyNginxDriver:
		if divert.Driver == constants.OktetoDivertLegacyNginxDriver {
			oktetoLog.Infof("divert driver '%s' received, using the '%s' driver", constants.OktetoDivertLegacyNginxDriver, constants.OktetoDivertGatewayAPIDriver)
		}

		// Without the divert resources in the Okteto instance there is nothing that can divert: the driver has no
		// manager, and its Deploy fails. The rest of the driver doesn't need them
		if !okteto.GetContext().DivertCRDSEnabled {
			return gatewayapi.New(divert, name, namespace, nil), nil
		}

		divertClient, err := k8s.GetDivertClient()
		if err != nil {
			return nil, fmt.Errorf("error creating divert client: %w", err)
		}
		return gatewayapi.New(divert, name, namespace, NewManager(divertClient)), nil
	case constants.OktetoDivertIstioDriver:
		vsClient, err := virtualservices.GetClient()
		if err != nil {
			return nil, fmt.Errorf("error creating istio client: %w", err)
		}

		return istio.New(divert, name, namespace, c, vsClient), nil
	default:
		return nil, fmt.Errorf("the divert driver '%s' isn't supported", divert.Driver)
	}
}

// NewNoop returns a new noop driver for divert. Useful for cases in which divert is not defined
// in the manifest but the flow needs a driver
func NewNoop() Driver {
	return &noop.Driver{}
}
