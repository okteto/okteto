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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/env"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/repository"
	"github.com/okteto/okteto/pkg/types"
)

// CacheMountID returns the id of a cache mount that sets none, in a Dockerfile or in a test.
// It depends only on the repository and the folder, so every Dockerfile and test of a
// repository shares the cache of a folder.
func CacheMountID(repo, folder string) string {
	hash := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s", repo, path.Clean(folder))))
	return hex.EncodeToString(hash[:])[:12]
}

// CacheRepository identifies the repository of dir in cache mount ids: the normalized URL of its
// git remote. Without one, it is GITHUB_REPOSITORY in a remote run, which has it even with no .git,
// or else the absolute path of fallback.
func CacheRepository(dir, fallback string) string {
	if repoURL := repository.NewRepository(dir).GetAnonymizedRepo(); repoURL != "" {
		return repositoryKey(repoURL)
	}
	if repo := os.Getenv(model.GithubRepositoryEnvVar); repo != "" && env.LoadBoolean(constants.OktetoDeployRemote) {
		return repositoryKey(repo)
	}
	return absolutePath(fallback)
}

// repositoryKey normalizes the URL of a repository without its port, which changes between the ssh
// and https URLs of a server. It keeps the query: git-urls leaves there the rest of an ssh path
// with characters it doesn't expect, such as the %20 of an Azure DevOps project, and two
// repositories must not get the same key because of it.
func repositoryKey(repoURL string) string {
	u, err := url.Parse(repoURL)
	if err != nil || u.Host == "" {
		return repository.NormalizeURL(repoURL)
	}
	u.Host = u.Hostname()
	key := repository.NormalizeURL(u.String())
	if u.RawQuery != "" {
		key = fmt.Sprintf("%s?%s", key, strings.ToLower(u.RawQuery))
	}
	return key
}

// cacheRepository identifies the repository of a build in its cache mount ids: the repository of
// its manifest, or the one of the working directory for a build without a manifest
func cacheRepository(options *types.BuildOptions) string {
	if options.Manifest != nil && options.Manifest.ManifestPath != "" {
		return CacheRepository(options.Manifest.ManifestPath, options.Manifest.ManifestPath)
	}
	return CacheRepository(".", options.Path)
}

// absolutePath returns the absolute path of p, or p when the working directory is unknown
func absolutePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}
