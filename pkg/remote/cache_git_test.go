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

package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/require"
)

const moviesRepo = "https://github.com/okteto/movies"

// newGitRepo creates a git repository whose origin is the movies repo, written another way
func newGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	require.NoError(t, err)
	_, err = repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{"git@github.com:Okteto/Movies.git"}})
	require.NoError(t, err)
	return dir
}

func TestTestCachesShareTheIDAcrossTestsManifestsAndBuilds(t *testing.T) {
	dir := newGitRepo(t)
	caches := []string{"/go/pkg/mod", "/root/.cache/"}

	unit := renderTestDockerfile(t, dir, &Params{
		Caches:                      testCaches(caches...),
		TestName:                    "unit",
		Manifest:                    &model.Manifest{Name: "movies", ManifestPath: filepath.Join(dir, "okteto.yml")},
		ContextAbsolutePathOverride: dir,
	})
	e2e := renderTestDockerfile(t, filepath.Join(dir, "e2e"), &Params{
		Caches:                      testCaches(caches...),
		TestName:                    "e2e",
		Manifest:                    &model.Manifest{Name: "movies-e2e", ManifestPath: filepath.Join(dir, "e2e", "okteto.yml")},
		ContextAbsolutePathOverride: filepath.Join(dir, "e2e", "tests"),
	})

	want := map[string]string{
		"/go/pkg/mod":   buildCmd.CacheMountID(moviesRepo, "/go/pkg/mod"),
		"/root/.cache/": buildCmd.CacheMountID(moviesRepo, "/root/.cache"),
	}
	require.Equal(t, want, extractCacheIDs(unit, caches))
	require.Equal(t, want, extractCacheIDs(e2e, caches))
}

func TestRelativeTestCachesAreCountedFromTheRepositoryRoot(t *testing.T) {
	dir := newGitRepo(t)
	app := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(filepath.Join(app, "frontend"), 0755))
	require.NoError(t, os.MkdirAll(filepath.Join(app, "backend"), 0755))
	manifest := &model.Manifest{Name: "movies", ManifestPath: filepath.Join(app, "okteto.yml")}

	frontend := renderTestDockerfile(t, app, &Params{
		Caches:                      testCaches("node_modules"),
		TestName:                    "frontend",
		Manifest:                    manifest,
		ContextAbsolutePathOverride: filepath.Join(app, "frontend"),
	})
	backend := renderTestDockerfile(t, app, &Params{
		Caches:                      testCaches("node_modules"),
		TestName:                    "backend",
		Manifest:                    manifest,
		ContextAbsolutePathOverride: filepath.Join(app, "backend"),
	})

	require.Equal(t, buildCmd.CacheMountID(moviesRepo, "app/frontend/node_modules"), extractCacheIDs(frontend, []string{"node_modules"})["node_modules"])
	require.Equal(t, buildCmd.CacheMountID(moviesRepo, "app/backend/node_modules"), extractCacheIDs(backend, []string{"node_modules"})["node_modules"])
}

func TestRelativeTestCachesOfALinkedCheckoutAreCountedFromTheRepositoryRoot(t *testing.T) {
	dir := newGitRepo(t)
	require.NoError(t, os.Mkdir(filepath.Join(dir, "frontend"), 0755))
	link := filepath.Join(t.TempDir(), "movies")
	require.NoError(t, os.Symlink(dir, link))

	dockerfile := renderTestDockerfile(t, link, &Params{
		Caches:                      testCaches("node_modules"),
		Manifest:                    &model.Manifest{Name: "movies", ManifestPath: filepath.Join(link, "okteto.yml")},
		ContextAbsolutePathOverride: filepath.Join(link, "frontend"),
	})

	require.Equal(t, buildCmd.CacheMountID(moviesRepo, "frontend/node_modules"), extractCacheIDs(dockerfile, []string{"node_modules"})["node_modules"])
}
