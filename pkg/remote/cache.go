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
	"path"
	"path/filepath"

	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	"github.com/okteto/okteto/pkg/filesystem"
	"github.com/okteto/okteto/pkg/repository"
)

// testCacheRepository returns the repository of a test for its cache ids, the same one okteto
// build uses, and the folder its relative cache paths count from: the root of the git
// repository, or else the folder of the manifest. That one is not cwd, which changes after the
// first test of a run with -f.
func testCacheRepository(manifestPath, cwd string) (string, string) {
	workdir := filesystem.GetWorkdirFromManifestPath(manifestPath)
	if manifestPath == "" {
		manifestPath, workdir = cwd, cwd
	}
	root, err := repository.FindTopLevelGitDir(manifestPath)
	if err != nil {
		root = workdir
	}
	return buildCmd.CacheRepository(manifestPath, manifestPath), root
}

// testCacheFolder returns the folder of a test cache for its id. An absolute path is used as
// written. A relative one is mounted inside the test's context, so it is counted from the root
// of the repository: node_modules in the context frontend is frontend/node_modules.
func testCacheFolder(root, testContext, cache string) string {
	if path.IsAbs(cache) {
		return cache
	}
	rel, err := filepath.Rel(realPath(root), realPath(testContext))
	if err != nil {
		rel = testContext
	}
	return path.Join(filepath.ToSlash(rel), cache)
}

// realPath resolves the symbolic links in p, as git does with the root of a repository, so a
// context under a link, such as /tmp on macOS, is still inside it
func realPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}
