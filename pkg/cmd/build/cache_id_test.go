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

package build

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/types"
	"github.com/stretchr/testify/require"
)

// Builds and tests made by different CLI versions only share a cache while this id stays the same
func TestCacheMountIDIsTheHashOfTheRepositoryAndTheFolder(t *testing.T) {
	require.Equal(t, "c903b7943ae4", CacheMountID("https://github.com/okteto/movies", "/go/pkg/mod"))
}

func TestCacheMountIDCleansTheFolder(t *testing.T) {
	id := CacheMountID("https://github.com/okteto/movies", "/go/pkg/mod")

	for _, folder := range []string{"/go/pkg/mod/", "/go/pkg//mod", "/go/pkg/./mod", "/go/pkg/cache/../mod"} {
		require.Equal(t, id, CacheMountID("https://github.com/okteto/movies", folder), folder)
	}
}

func TestCacheMountIDChangesWithTheRepository(t *testing.T) {
	require.NotEqual(t, CacheMountID("https://github.com/okteto/movies", "/go/pkg/mod"), CacheMountID("https://github.com/okteto/okteto", "/go/pkg/mod"))
}

func TestCacheMountIDChangesWithTheFolder(t *testing.T) {
	require.NotEqual(t, CacheMountID("https://github.com/okteto/movies", "/go/pkg/mod"), CacheMountID("https://github.com/okteto/movies", "/root/.cache"))
}

func TestCacheMountIDKeepsTheRepositoryApartFromTheFolder(t *testing.T) {
	require.NotEqual(t, CacheMountID("/src/app", "frontend/node_modules"), CacheMountID("/src/app/frontend", "node_modules"))
}

func TestCacheRepositoryOfARemoteRunWithoutGitUsesGitHubRepository(t *testing.T) {
	t.Setenv(constants.OktetoDeployRemote, "true")
	t.Setenv(model.GithubRepositoryEnvVar, "Okteto/Movies")

	require.Equal(t, "okteto/movies", CacheRepository(t.TempDir(), "/okteto/src/okteto.yml"))
}

func TestCacheRepositoryOfALocalRunWithoutGitIgnoresGitHubRepository(t *testing.T) {
	t.Setenv(constants.OktetoDeployRemote, "")
	t.Setenv(model.GithubRepositoryEnvVar, "okteto/movies")
	manifestPath := filepath.Join(t.TempDir(), "okteto.yml")

	require.Equal(t, manifestPath, CacheRepository(manifestPath, manifestPath))
}

func TestCacheRepositoryWithoutGitUsesTheAbsoluteFallback(t *testing.T) {
	t.Setenv(model.GithubRepositoryEnvVar, "")
	t.Chdir(t.TempDir())
	cwd, err := filepath.Abs(".")
	require.NoError(t, err)

	require.Equal(t, filepath.Join(cwd, "okteto.yml"), CacheRepository(cwd, "okteto.yml"))
}

func TestCacheMountTranslatorHashesTheResolvedFolder(t *testing.T) {
	cmt := newCacheMountTranslator("https://github.com/okteto/movies", nil)

	result := cmt.translate([]byte("FROM node:20\nWORKDIR /app\nRUN --mount=type=cache,target=node_modules/ npm ci\n"))

	id := CacheMountID("https://github.com/okteto/movies", "/app/node_modules")
	require.Equal(t, fmt.Sprintf("FROM node:20\nWORKDIR /app\nRUN --mount=id=%s,type=cache,target=node_modules/ npm ci\n", id), string(result))
}

func TestCacheRepositoryOfABuildWithoutGitUsesTheManifestPath(t *testing.T) {
	t.Setenv(model.GithubRepositoryEnvVar, "")
	manifestPath := filepath.Join(t.TempDir(), "okteto.yml")

	repo := cacheRepository(&types.BuildOptions{Manifest: &model.Manifest{ManifestPath: manifestPath}, Path: "api"})

	require.Equal(t, manifestPath, repo)
}

func TestCacheRepositoryOfABuildWithoutManifestOrGitUsesTheBuildFolder(t *testing.T) {
	t.Setenv(model.GithubRepositoryEnvVar, "")
	t.Chdir(t.TempDir())
	cwd, err := filepath.Abs(".")
	require.NoError(t, err)

	repo := cacheRepository(&types.BuildOptions{Path: "api"})

	require.Equal(t, filepath.Join(cwd, "api"), repo)
}
