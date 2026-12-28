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
	params.DockerfileName = "Dockerfile.test"
	dockerfileName, err := rdc.createDockerfile("/test", params)
	require.NoError(t, err)
	dockerfile, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)
	return string(dockerfile)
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
			Caches:                      []string{"node_modules"},
			Manifest:                    &model.Manifest{Name: "movies", ManifestPath: manifestPath},
			ContextAbsolutePathOverride: filepath.Join(app, "frontend"),
		})

		ids := extractCacheIDs(dockerfile, []string{"node_modules"})
		require.Equal(t, buildCmd.CacheMountID(manifestPath, "frontend/node_modules"), ids["node_modules"], cwd)
	}
}
