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

//go:build !windows

package build

import (
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/types"
	"github.com/stretchr/testify/require"
)

const moviesRepo = "https://github.com/okteto/movies"

// newGitRepo creates a git repository whose origin is url
func newGitRepo(t *testing.T, url string) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{url}})
	require.NoError(t, err)
	return dir
}

func TestCacheRepositoryGivesEveryURLOfARepoTheSameID(t *testing.T) {
	urls := []string{
		"https://github.com/okteto/movies.git",
		"http://github.com/okteto/movies",
		"git@github.com:okteto/movies.git",
		"ssh://git@github.com/okteto/movies.git",
		"ssh://git@github.com:2222/okteto/movies.git",
		"https://user:pass@github.com/Okteto/Movies/",
	}

	for _, url := range urls {
		require.Equal(t, moviesRepo, CacheRepository(newGitRepo(t, url), "okteto.yml"), url)
	}
}

// git-urls stops the path of an ssh URL at the %, and leaves the rest in the query
func TestCacheRepositoryKeepsAzureRepositoriesApart(t *testing.T) {
	api := CacheRepository(newGitRepo(t, "git@ssh.dev.azure.com:v3/acme/My%20Project/api"), "okteto.yml")
	web := CacheRepository(newGitRepo(t, "git@ssh.dev.azure.com:v3/acme/My%20Project/web"), "okteto.yml")

	require.NotEqual(t, api, web)
}

func TestCacheRepositoryPrefersTheGitRemoteToGitHubRepository(t *testing.T) {
	t.Setenv(model.GithubRepositoryEnvVar, "okteto/other")

	require.Equal(t, moviesRepo, CacheRepository(newGitRepo(t, moviesRepo), "okteto.yml"))
}

func TestCacheRepositoryOfABuildUsesItsManifest(t *testing.T) {
	dir := newGitRepo(t, moviesRepo)
	t.Chdir(t.TempDir())

	repo := cacheRepository(&types.BuildOptions{Manifest: &model.Manifest{ManifestPath: filepath.Join(dir, "okteto.yml")}})

	require.Equal(t, moviesRepo, repo)
}

func TestCacheRepositoryOfABuildWithoutAManifestUsesTheWorkingDirectory(t *testing.T) {
	t.Chdir(newGitRepo(t, moviesRepo))

	repo := cacheRepository(&types.BuildOptions{Path: "api"})

	require.Equal(t, moviesRepo, repo)
}
