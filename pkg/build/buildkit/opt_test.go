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

package buildkit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/moby/buildkit/session/secrets"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/types"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func Test_replaceSecretsSourceEnvWithTempFile(t *testing.T) {
	t.Parallel()
	fakeFs := afero.NewMemMapFs()
	localSrcFile, err := afero.TempFile(fakeFs, t.TempDir(), "")
	require.NoError(t, err)

	tests := []struct {
		fs                      afero.Fs
		buildOptions            *types.BuildOptions
		name                    string
		secretTempFolder        string
		expectedErr             bool
		expectedReplacedSecrets bool
	}{
		{
			name:             "valid secret format",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{fmt.Sprintf("id=mysecret,src=%s", localSrcFile.Name())},
			},
			expectedErr:             false,
			expectedReplacedSecrets: true,
		},
		{
			name:             "valid secret format, reorder the fields",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{fmt.Sprintf("src=%s,id=mysecret", localSrcFile.Name())},
			},
			expectedErr:             false,
			expectedReplacedSecrets: true,
		},
		{
			name:             "valid secret format, only id",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{"id=mysecret"},
			},
			expectedErr: false,
		},
		{
			name:             "valid secret format, only source",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{fmt.Sprintf("src=%s", localSrcFile.Name())},
			},
			expectedErr:             false,
			expectedReplacedSecrets: true,
		},
		{
			name:             "invalid secret, local file does not exist",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{"id=mysecret,src=/file/invalid"},
			},
			expectedErr:             true,
			expectedReplacedSecrets: false,
		},
		{
			name:             "invalid secret, no = found",
			fs:               fakeFs,
			secretTempFolder: t.TempDir(),
			buildOptions: &types.BuildOptions{
				Secrets: []string{"mysecret"},
			},
			expectedErr:             true,
			expectedReplacedSecrets: false,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := &SolveOptBuilder{
				fs: tt.fs,
				secretMgr: &secretManager{
					fs:               tt.fs,
					secretTempFolder: tt.secretTempFolder,
				},
			}
			initialSecrets := make([]string, len(tt.buildOptions.Secrets))
			copy(initialSecrets, tt.buildOptions.Secrets)
			err := b.replaceSecretsSourceEnvWithTempFile(tt.buildOptions)
			require.Truef(t, tt.expectedErr == (err != nil), "not expected error")

			if tt.expectedReplacedSecrets {
				require.NotEqualValues(t, initialSecrets, tt.buildOptions.Secrets)
			} else {
				require.EqualValues(t, initialSecrets, tt.buildOptions.Secrets)
			}
		})
	}
}

func TestNewSecretProvidersWithoutSecrets(t *testing.T) {
	providers, err := newSecretProviders(&types.BuildOptions{})

	require.NoError(t, err)
	require.Empty(t, providers)
}

// A raw secret's file can change while the build runs, like a token the kubelet refreshes
func TestNewSecretProvidersReadsTheRawSecretsWhenTheyAreMounted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte("first"), 0600))
	providers, err := newSecretProviders(&types.BuildOptions{RawSecrets: []string{fmt.Sprintf("id=token,src=%s", path)}})
	require.NoError(t, err)
	require.Len(t, providers, 1)
	require.NoError(t, os.WriteFile(path, []byte("refreshed"), 0600))

	got, err := providers[0].(secrets.SecretsServer).GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "token"})

	require.NoError(t, err)
	require.Equal(t, "refreshed", string(got.Data))
}

func TestNewSecretProvidersServesSecretsAndRawSecrets(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret")
	rawPath := filepath.Join(dir, "raw")
	require.NoError(t, os.WriteFile(secretPath, []byte("secret"), 0600))
	require.NoError(t, os.WriteFile(rawPath, []byte("raw"), 0600))
	providers, err := newSecretProviders(&types.BuildOptions{
		Secrets:    []string{fmt.Sprintf("id=secret,src=%s", secretPath)},
		RawSecrets: []string{fmt.Sprintf("id=raw,src=%s", rawPath)},
	})
	require.NoError(t, err)
	require.Len(t, providers, 1)
	server := providers[0].(secrets.SecretsServer)

	secret, err := server.GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "secret"})
	require.NoError(t, err)
	raw, err := server.GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "raw"})
	require.NoError(t, err)

	require.Equal(t, "secret", string(secret.Data))
	require.Equal(t, "raw", string(raw.Data))
}

func TestNewSecretProvidersServesInMemorySecretsWithTheOthers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw")
	require.NoError(t, os.WriteFile(path, []byte("raw"), 0600))
	providers, err := newSecretProviders(&types.BuildOptions{
		RawSecrets:      []string{fmt.Sprintf("id=raw,src=%s", path)},
		InMemorySecrets: map[string][]byte{"in-memory": []byte("in-memory-value")},
	})
	require.NoError(t, err)
	require.Len(t, providers, 1)
	server := providers[0].(secrets.SecretsServer)

	inMemory, err := server.GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "in-memory"})
	require.NoError(t, err)
	raw, err := server.GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "raw"})
	require.NoError(t, err)

	require.Equal(t, "in-memory-value", string(inMemory.Data))
	require.Equal(t, "raw", string(raw.Data))
}

func TestNewSecretProvidersWithOnlyInMemorySecretsReportsOthersAsNotFound(t *testing.T) {
	providers, err := newSecretProviders(&types.BuildOptions{InMemorySecrets: map[string][]byte{"in-memory": []byte("in-memory-value")}})
	require.NoError(t, err)
	require.Len(t, providers, 1)

	_, err = providers[0].(secrets.SecretsServer).GetSecret(context.Background(), &secrets.GetSecretRequest{ID: "other"})

	require.Equal(t, codes.NotFound, status.Code(err))
}

// compressionEnvVarNames are all the env vars read by imageExportAttrs, cleared before each test case
var compressionEnvVarNames = []string{
	BuildCompressionEnvVar,
	BuildCompressionLevelEnvVar,
	BuildForceCompressionEnvVar,
	AlphaBuildCompressionEnvVar,
	AlphaBuildCompressionLevelEnvVar,
	AlphaBuildForceCompressionEnvVar,
	OciMediaTypesEnvVar,
}

func TestImageExportAttrs(t *testing.T) {
	tests := []struct {
		envs     map[string]string
		expected map[string]string
		name     string
	}{
		{
			name: "no compression env vars",
			envs: map[string]string{},
			expected: map[string]string{
				"name":           "registry.okteto.dev/ns/app:1.0",
				"push":           "true",
				"oci-mediatypes": "true",
			},
		},
		{
			name: "only new env vars",
			envs: map[string]string{
				BuildCompressionEnvVar:      "zstd",
				BuildCompressionLevelEnvVar: "3",
				BuildForceCompressionEnvVar: "true",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "zstd",
				"compression-level": "3",
				"force-compression": "true",
			},
		},
		{
			name: "only deprecated alpha env vars",
			envs: map[string]string{
				AlphaBuildCompressionEnvVar:      "zstd",
				AlphaBuildCompressionLevelEnvVar: "3",
				AlphaBuildForceCompressionEnvVar: "true",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "zstd",
				"compression-level": "3",
				"force-compression": "true",
			},
		},
		{
			name: "new and alpha env vars with the same value",
			envs: map[string]string{
				BuildCompressionEnvVar:           "zstd",
				BuildCompressionLevelEnvVar:      "3",
				BuildForceCompressionEnvVar:      "true",
				AlphaBuildCompressionEnvVar:      "zstd",
				AlphaBuildCompressionLevelEnvVar: "3",
				AlphaBuildForceCompressionEnvVar: "true",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "zstd",
				"compression-level": "3",
				"force-compression": "true",
			},
		},
		{
			name: "new and alpha env vars with different values, new wins",
			envs: map[string]string{
				BuildCompressionEnvVar:           "zstd",
				BuildCompressionLevelEnvVar:      "3",
				BuildForceCompressionEnvVar:      "true",
				AlphaBuildCompressionEnvVar:      "gzip",
				AlphaBuildCompressionLevelEnvVar: "9",
				AlphaBuildForceCompressionEnvVar: "false",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "zstd",
				"compression-level": "3",
				"force-compression": "true",
			},
		},
		{
			name: "empty new env var falls back to alpha",
			envs: map[string]string{
				BuildCompressionEnvVar:      "",
				AlphaBuildCompressionEnvVar: "zstd",
			},
			expected: map[string]string{
				"name":           "registry.okteto.dev/ns/app:1.0",
				"push":           "true",
				"oci-mediatypes": "true",
				"compression":    "zstd",
			},
		},
		{
			name: "each pair resolved independently",
			envs: map[string]string{
				BuildCompressionEnvVar:           "zstd",
				AlphaBuildCompressionLevelEnvVar: "5",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "zstd",
				"compression-level": "5",
			},
		},
		{
			name: "invalid values are passed as-is",
			envs: map[string]string{
				BuildCompressionEnvVar:           "brotli",
				BuildCompressionLevelEnvVar:      "high",
				AlphaBuildForceCompressionEnvVar: "maybe",
			},
			expected: map[string]string{
				"name":              "registry.okteto.dev/ns/app:1.0",
				"push":              "true",
				"oci-mediatypes":    "true",
				"compression":       "brotli",
				"compression-level": "high",
				"force-compression": "maybe",
			},
		},
		{
			name: "oci media types disabled",
			envs: map[string]string{
				OciMediaTypesEnvVar:    "false",
				BuildCompressionEnvVar: "gzip",
			},
			expected: map[string]string{
				"name":           "registry.okteto.dev/ns/app:1.0",
				"push":           "true",
				"oci-mediatypes": "false",
				"compression":    "gzip",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range compressionEnvVarNames {
				t.Setenv(name, "")
			}
			for k, v := range tt.envs {
				t.Setenv(k, v)
			}
			b := &SolveOptBuilder{logger: io.NewIOController()}

			require.Equal(t, tt.expected, b.imageExportAttrs("registry.okteto.dev/ns/app:1.0"))
		})
	}
}
