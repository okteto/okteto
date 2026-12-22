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

package stack

import (
	"context"
	"testing"

	"github.com/okteto/okteto/pkg/k8s/httproutes"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type fakeHTTPRouteClient struct {
	err      error
	deployed []*gatewayv1.HTTPRoute
}

func (f *fakeHTTPRouteClient) Deploy(_ context.Context, httpRoute *gatewayv1.HTTPRoute) error {
	f.deployed = append(f.deployed, httpRoute)
	return f.err
}

func newTestHTTPRouteDeployer(client httpRouteClient, divert Divert) *httpRouteDeployer {
	return &httpRouteDeployer{
		client:          client,
		divert:          divert,
		stackName:       "test",
		namespace:       "cindy",
		clusterMetadata: types.ClusterMetadata{GatewayName: "okteto-gateway", GatewayNamespace: "okteto"},
	}
}

func Test_httpRouteDeployer_DeployComposeEndpoint(t *testing.T) {
	endpoint := model.Endpoint{Rules: []model.EndpointRule{{Path: "/", Service: "api", Port: 8080}}}
	tests := []struct {
		name     string
		divert   Divert
		expected string
	}{
		{
			name:     "with divert",
			divert:   &fakeDivert{},
			expected: "true",
		},
		{
			name:     "without divert",
			divert:   nil,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeHTTPRouteClient{}
			d := newTestHTTPRouteDeployer(client, tt.divert)

			err := d.DeployComposeEndpoint(context.Background(), "api", endpoint, &model.Stack{Name: "test", Namespace: "cindy"})

			require.NoError(t, err)
			require.Len(t, client.deployed, 1)
			require.Equal(t, "api", client.deployed[0].Name)
			require.Equal(t, "cindy", client.deployed[0].Namespace)
			require.Equal(t, tt.expected, client.deployed[0].Annotations["diverted"])
		})
	}
}

func Test_httpRouteDeployer_DeployServiceEndpoint(t *testing.T) {
	stack := &model.Stack{
		Name:      "test",
		Namespace: "cindy",
		Services:  model.ComposeServices{"api": &model.Service{}},
	}
	tests := []struct {
		name     string
		divert   Divert
		expected string
	}{
		{
			name:     "with divert",
			divert:   &fakeDivert{},
			expected: "true",
		},
		{
			name:     "without divert",
			divert:   nil,
			expected: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeHTTPRouteClient{}
			d := newTestHTTPRouteDeployer(client, tt.divert)

			err := d.DeployServiceEndpoint(context.Background(), "api", "api", model.Port{ContainerPort: 8080}, stack)

			require.NoError(t, err)
			require.Len(t, client.deployed, 1)
			require.Equal(t, "api", client.deployed[0].Name)
			require.Equal(t, "cindy", client.deployed[0].Namespace)
			require.Equal(t, tt.expected, client.deployed[0].Annotations["diverted"])
		})
	}
}

func Test_httpRouteDeployer_DeployError(t *testing.T) {
	client := &fakeHTTPRouteClient{err: assert.AnError}
	d := newTestHTTPRouteDeployer(client, &fakeDivert{})

	err := d.DeployComposeEndpoint(context.Background(), "api", model.Endpoint{}, &model.Stack{Name: "test", Namespace: "cindy"})

	require.ErrorIs(t, err, assert.AnError)
}

func Test_NewHTTPRouteDeployer(t *testing.T) {
	divert := &fakeDivert{}
	metadata := types.ClusterMetadata{GatewayName: "okteto-gateway", GatewayNamespace: "okteto"}

	client := &httproutes.Client{}

	d := NewHTTPRouteDeployer(client, "test", "cindy", metadata, divert)

	require.Equal(t, &httpRouteDeployer{client: client, divert: divert, stackName: "test", namespace: "cindy", clusterMetadata: metadata}, d)
}
