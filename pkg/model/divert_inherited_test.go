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

package model

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/stretchr/testify/require"
)

func TestInheritedDivert_RoundTrip(t *testing.T) {
	tests := []struct {
		divert *DivertDeploy
		name   string
	}{
		{
			name: "gateway-api",
			divert: &DivertDeploy{
				Driver:   constants.OktetoDivertGatewayAPIDriver,
				Services: []DivertService{{Name: "api", Namespace: "staging"}},
				Hosts:    []DivertHost{{HTTPRoute: "web", Namespace: "staging"}},
			},
		},
		{
			name: "istio",
			divert: &DivertDeploy{
				Driver:          constants.OktetoDivertIstioDriver,
				VirtualServices: []DivertVirtualService{{Name: "api", Namespace: "staging", Routes: []string{"main"}}},
				Hosts:           []DivertHost{{VirtualService: "web", Namespace: "staging"}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			envVar, err := tt.divert.InheritedEnvVar("dev")
			require.NoError(t, err)
			name, value, found := strings.Cut(envVar, "=")
			require.True(t, found)
			require.Equal(t, constants.OktetoInheritedDivertEnvVar, name)
			t.Setenv(name, value)

			inherited, namespace, err := GetInheritedDivert()

			require.NoError(t, err)
			require.Equal(t, tt.divert, inherited)
			require.Equal(t, "dev", namespace)
		})
	}
}

func TestGetInheritedDivert_None(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "not set", value: ""},
		// "e30=" is the base64 of "{}"
		{name: "no divert", value: "e30="},
		// "eyJkaXZlcnQiOnt9LCJuYW1lc3BhY2UiOiJkZXYifQ==" is the base64 of {"divert":{},"namespace":"dev"}
		{name: "empty divert", value: "eyJkaXZlcnQiOnt9LCJuYW1lc3BhY2UiOiJkZXYifQ=="},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(constants.OktetoInheritedDivertEnvVar, tt.value)

			inherited, namespace, err := GetInheritedDivert()

			require.NoError(t, err)
			require.Nil(t, inherited)
			require.Empty(t, namespace)
		})
	}
}

func TestGetInheritedDivert_Invalid(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{name: "not base64", value: "not base64!"},
		// "bm90IGpzb24=" is the base64 of "not json"
		{name: "not json", value: "bm90IGpzb24="},
		{name: "invalid divert", value: base64.StdEncoding.EncodeToString([]byte(`{"namespace":"dev","divert":{"driver":"gateway-api","services":[{"name":"api"}]}}`))},
		{name: "unknown driver", value: base64.StdEncoding.EncodeToString([]byte(`{"namespace":"dev","divert":{"driver":"unknown","services":[{"name":"api","namespace":"staging"}]}}`))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(constants.OktetoInheritedDivertEnvVar, tt.value)

			inherited, _, err := GetInheritedDivert()

			require.ErrorContains(t, err, constants.OktetoInheritedDivertEnvVar)
			require.Nil(t, inherited)
		})
	}
}
