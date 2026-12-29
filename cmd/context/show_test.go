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

package context

import (
	"encoding/json"
	"testing"

	"github.com/okteto/okteto/pkg/okteto"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func TestNewContextInfo(t *testing.T) {
	current := okteto.Context{Name: "https://okteto.example.com", Namespace: "dev", RecommendedCLIVersion: "3.27.0"}

	info := newContextInfo(current, "3.26.1")

	expected := map[string]any{
		"name":                  "https://okteto.example.com",
		"namespace":             "dev",
		"cliVersion":            "3.26.1",
		"recommendedCliVersion": "3.27.0",
	}

	jsonOutput, err := json.Marshal(info)
	require.NoError(t, err)
	var fromJSON map[string]any
	require.NoError(t, json.Unmarshal(jsonOutput, &fromJSON))
	require.Equal(t, expected, fromJSON)

	yamlOutput, err := yaml.Marshal(info)
	require.NoError(t, err)
	var fromYAML map[string]any
	require.NoError(t, yaml.Unmarshal(yamlOutput, &fromYAML))
	require.Equal(t, expected, fromYAML)
}

func TestNewContextInfo_WithoutRecommendedVersion(t *testing.T) {
	info := newContextInfo(okteto.Context{Name: "minikube"}, "3.27.0")

	output, err := json.Marshal(info)
	require.NoError(t, err)
	require.JSONEq(t, `{"name":"minikube","namespace":"","cliVersion":"3.27.0"}`, string(output))
}
