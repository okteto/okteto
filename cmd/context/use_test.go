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

package context

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/okteto/okteto/internal/test"
	"github.com/okteto/okteto/internal/test/client"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/env"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func Test_setSecrets(t *testing.T) {
	key := "key"
	expectedValue := "value"
	var tests = []struct {
		envs    map[string]string
		name    string
		secrets []env.Var
	}{
		{
			name: "create new env var from secret",
			secrets: []env.Var{
				{
					Name:  key,
					Value: expectedValue,
				},
			},
			envs: map[string]string{},
		},
		{
			name: "not overwrite env var from secret",
			secrets: []env.Var{
				{
					Name:  key,
					Value: "random-value",
				},
			},
			envs: map[string]string{
				key: expectedValue,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.envs {
				t.Setenv(k, v)
			}
			exportPlatformVariablesToEnv(tt.secrets)
			assert.Equal(t, expectedValue, os.Getenv(key))
		})
	}
}

func Test_exportPlatformVariablesToEnvKeepsEmptyLocalVar(t *testing.T) {
	t.Setenv("key", "")

	exportPlatformVariablesToEnv([]env.Var{{Name: "key", Value: "value"}})

	value, exists := os.LookupEnv("key")
	require.True(t, exists)
	require.Empty(t, value)
}

func Test_Run_VanillaK8sContextWithOktetoToken(t *testing.T) {
	t.Setenv(constants.KubeConfigEnvVar, "")
	t.Setenv(model.OktetoURLEnvVar, "")
	t.Setenv(model.OktetoContextEnvVar, "")
	t.Setenv(model.OktetoTokenEnvVar, "invalid-or-unrelated-token")

	file, err := test.CreateKubeconfig(test.KubeconfigFields{
		Name:           []string{"gke_vanilla_cluster"},
		Namespace:      []string{"dev"},
		CurrentContext: "gke_vanilla_cluster",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(file) })

	tests := []struct {
		name       string
		ctxStore   *okteto.ContextStore
		overrideNs string
		expectedNs string
	}{
		{
			name: "switch from okteto context to new vanilla cluster with OKTETO_TOKEN set",
			ctxStore: &okteto.ContextStore{
				CurrentContext: "https://okteto.example.com",
				Contexts: map[string]*okteto.Context{
					"https://okteto.example.com": {
						Name:      "https://okteto.example.com",
						Namespace: "fran",
						Token:     "valid-token",
						IsOkteto:  true,
					},
				},
			},
			expectedNs: "dev",
		},
		{
			name: "switch to existing vanilla cluster preserves stored namespace with OKTETO_TOKEN set",
			ctxStore: &okteto.ContextStore{
				CurrentContext: "https://okteto.example.com",
				Contexts: map[string]*okteto.Context{
					"https://okteto.example.com": {
						Name:      "https://okteto.example.com",
						Namespace: "fran",
						Token:     "valid-token",
						IsOkteto:  true,
					},
					"gke_vanilla_cluster": {
						Name:      "gke_vanilla_cluster",
						Namespace: "custom-ns",
						IsOkteto:  false,
					},
				},
			},
			expectedNs: "custom-ns",
		},
		{
			name: "explicit namespace overrides stored namespace on existing vanilla cluster",
			ctxStore: &okteto.ContextStore{
				CurrentContext: "https://okteto.example.com",
				Contexts: map[string]*okteto.Context{
					"https://okteto.example.com": {
						Name:      "https://okteto.example.com",
						Namespace: "fran",
						Token:     "valid-token",
						IsOkteto:  true,
					},
					"gke_vanilla_cluster": {
						Name:      "gke_vanilla_cluster",
						Namespace: "custom-ns",
						IsOkteto:  false,
					},
				},
			},
			overrideNs: "dev",
			expectedNs: "dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(model.OktetoNamespaceEnvVar, "")
			t.Setenv(model.OktetoDomainEnvVar, "")
			prevStore := okteto.CurrentStore
			t.Cleanup(func() { okteto.CurrentStore = prevStore })
			okteto.CurrentStore = tt.ctxStore

			// Failing Okteto client ensures initOktetoContext is never called for a vanilla k8s context.
			fakeOktetoClient := &client.FakeOktetoClient{
				Users: client.NewFakeUsersClient(&types.User{}, errors.New("unexpected okteto API call")),
			}
			fakeObjects := []runtime.Object{
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "dev"}},
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "custom-ns"}},
			}
			ctxController := newFakeContextCommand(fakeOktetoClient, &types.User{}, fakeObjects)

			err := ctxController.Run(context.Background(), &Options{
				Context:      "gke_vanilla_cluster",
				Namespace:    tt.overrideNs,
				IsCtxCommand: true,
				Save:         true,
			})
			require.NoError(t, err)
			assert.Equal(t, "gke_vanilla_cluster", okteto.GetContext().Name)
			assert.Equal(t, tt.expectedNs, okteto.GetContext().Namespace)
			assert.False(t, okteto.GetContext().IsOkteto)
			assert.Empty(t, okteto.GetContext().Token)
		})
	}
}
