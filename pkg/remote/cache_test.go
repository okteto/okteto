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

package remote

import (
	"os"
	"path/filepath"
	"testing"

	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	filesystem "github.com/okteto/okteto/pkg/filesystem/fake"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"
)

// renderTestDockerfile renders the Dockerfile of a test run from cwd
func renderTestDockerfile(t *testing.T, cwd string, params *Params) string {
	t.Helper()
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(cwd),
		getEnviron:           func() []string { return []string{} },
		ioCtrl:               io.NewIOController(),
		generateSocketName:   fakeNameGenerator{name: "okteto-socket.sock"}.GenerateName,
	}
	params.Command = TestCommand
	params.DockerfileName = "Dockerfile.test"
	dockerfileName, err := rdc.createDockerfile("/test", params)
	require.NoError(t, err)
	dockerfile, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)
	return string(dockerfile)
}

// testCaches returns a test cache with no options for each path
func testCaches(paths ...string) []model.TestCache {
	caches := make([]model.TestCache, 0, len(paths))
	for _, p := range paths {
		caches = append(caches, model.TestCache{Path: p})
	}
	return caches
}

func TestTestCacheFolderUsesAnAbsolutePathAsWritten(t *testing.T) {
	require.Equal(t, "/root/.npm", testCacheFolder("/repo", "/repo/frontend", "/root/.npm"))
}

func TestTestCacheFolderCountsARelativePathFromTheRoot(t *testing.T) {
	require.Equal(t, "frontend/node_modules", testCacheFolder("/repo", "/repo/frontend", "node_modules"))
}

func TestTestCacheFolderInTheRootIsTheCleanedPath(t *testing.T) {
	require.Equal(t, "node_modules", testCacheFolder("/repo", "/repo", "./node_modules/"))
}

// With -f, the first test runs from the folder of the manifest and the next ones from the original folder
func TestTestCachesWithoutGitAreCountedFromTheManifestFolder(t *testing.T) {
	t.Setenv(model.GithubRepositoryEnvVar, "")
	dir := t.TempDir()
	app := filepath.Join(dir, "app")
	require.NoError(t, os.MkdirAll(filepath.Join(app, "frontend"), 0755))
	manifestPath := filepath.Join(app, "okteto.yml")

	for _, cwd := range []string{app, dir} {
		dockerfile := renderTestDockerfile(t, cwd, &Params{
			Caches:                      testCaches("node_modules"),
			Manifest:                    &model.Manifest{Name: "movies", ManifestPath: manifestPath},
			ContextAbsolutePathOverride: filepath.Join(app, "frontend"),
		})

		ids := extractCacheIDs(dockerfile, []string{"node_modules"})
		require.Equal(t, buildCmd.CacheMountID(manifestPath, "frontend/node_modules"), ids["node_modules"], cwd)
	}
}

func TestTestCacheMountWithoutOptionsIsPrivate(t *testing.T) {
	require.Equal(t, "type=cache,id=abc,target=/go/pkg/mod,sharing=private", testCacheMount(model.TestCache{Path: "/go/pkg/mod"}, "abc"))
}

func TestTestCacheMountCopiesTheOptions(t *testing.T) {
	cache := model.TestCache{Path: "/go/pkg/mod", Sharing: model.CacheSharingLocked, UID: ptr.To[uint32](1000), GID: ptr.To[uint32](1001), Mode: "0775"}

	require.Equal(t, "type=cache,id=go-mod,target=/go/pkg/mod,sharing=locked,uid=1000,gid=1001,mode=0775", testCacheMount(cache, "go-mod"))
}

// BuildKit keeps a separate cache for an explicit uid or gid of 0, so it must reach the mount
func TestTestCacheMountKeepsZeroIDs(t *testing.T) {
	cache := model.TestCache{Path: "/cache", Sharing: model.CacheSharingShared, UID: ptr.To[uint32](0), GID: ptr.To[uint32](0)}

	require.Equal(t, "type=cache,id=abc,target=/cache,sharing=shared,uid=0,gid=0", testCacheMount(cache, "abc"))
}

func TestDockerfileMountsATestCacheWithItsIDAndOptions(t *testing.T) {
	cache := model.TestCache{Path: "/go/pkg/mod", ID: "go-mod", Sharing: model.CacheSharingLocked, UID: ptr.To[uint32](1000), GID: ptr.To[uint32](1000), Mode: "0775"}

	dockerfile := renderTestDockerfile(t, "/", &Params{
		Command:  TestCommand,
		Caches:   []model.TestCache{cache},
		Manifest: &model.Manifest{Name: "movies"},
	})

	require.Contains(t, dockerfile, "--mount=type=cache,id=go-mod,target=/go/pkg/mod,sharing=locked,uid=1000,gid=1000,mode=0775 ")
}
