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

package deployable

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/okteto/okteto/pkg/model"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"k8s.io/utils/ptr"
)

// chownCall is a call to the lchown a test passes to handBackCache
type chownCall struct {
	path     string
	uid, gid int
}

// recordChown returns an lchown that records its calls and changes nothing
func recordChown(calls *[]chownCall) func(string, int, int) error {
	return func(path string, uid, gid int) error {
		*calls = append(*calls, chownCall{path: path, uid: uid, gid: gid})
		return nil
	}
}

// newCacheDir creates a cache with a folder, a file and a link to a file outside it, and returns
// the cache and the outside file
func newCacheDir(t *testing.T) (string, string) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), "outside")
	require.NoError(t, os.WriteFile(outside, nil, 0600))
	cache := filepath.Join(t.TempDir(), "cache")
	require.NoError(t, os.MkdirAll(filepath.Join(cache, "sub"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(cache, "sub", "file"), nil, 0644))
	require.NoError(t, os.Symlink(outside, filepath.Join(cache, "link")))
	return cache, outside
}

func permOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	return info.Mode().Perm()
}

func TestHandBackCacheChownsEveryFileWithoutFollowingLinks(t *testing.T) {
	cache, _ := newCacheDir(t)
	var calls []chownCall

	err := handBackCache(model.TestCache{Path: cache, UID: ptr.To[uint32](1000), GID: ptr.To[uint32](1001)}, recordChown(&calls))

	require.NoError(t, err)
	require.Equal(t, []chownCall{
		{path: cache, uid: 1000, gid: 1001},
		{path: filepath.Join(cache, "link"), uid: 1000, gid: 1001},
		{path: filepath.Join(cache, "sub"), uid: 1000, gid: 1001},
		{path: filepath.Join(cache, "sub", "file"), uid: 1000, gid: 1001},
	}, calls)
}

func TestHandBackCacheUsesRootForAMissingID(t *testing.T) {
	cache := t.TempDir()
	var calls []chownCall

	require.NoError(t, handBackCache(model.TestCache{Path: cache, UID: ptr.To[uint32](1000)}, recordChown(&calls)))
	require.NoError(t, handBackCache(model.TestCache{Path: cache, GID: ptr.To[uint32](1000)}, recordChown(&calls)))

	require.Equal(t, []chownCall{{path: cache, uid: 1000, gid: 0}, {path: cache, uid: 0, gid: 1000}}, calls)
}

func TestHandBackCacheOpensACacheWithOnlyAMode(t *testing.T) {
	cache, outside := newCacheDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(cache, "tool"), nil, 0700))
	var calls []chownCall

	err := handBackCache(model.TestCache{Path: cache, Mode: "0775"}, recordChown(&calls))

	require.NoError(t, err)
	require.Empty(t, calls)
	require.Equal(t, fs.FileMode(0777), permOf(t, filepath.Join(cache, "sub")))
	require.Equal(t, fs.FileMode(0666), permOf(t, filepath.Join(cache, "sub", "file")))
	require.Equal(t, fs.FileMode(0777), permOf(t, filepath.Join(cache, "tool")))
	require.Equal(t, fs.FileMode(0600), permOf(t, outside))
}

func TestHandBackCacheLeavesACacheWithoutOwnerOrMode(t *testing.T) {
	cache, _ := newCacheDir(t)
	var calls []chownCall

	err := handBackCache(model.TestCache{Path: cache, ID: "go-mod", Sharing: model.CacheSharingShared}, recordChown(&calls))

	require.NoError(t, err)
	require.Empty(t, calls)
	require.Equal(t, fs.FileMode(0644), permOf(t, filepath.Join(cache, "sub", "file")))
}

// BuildKit expands the variables in the target of the mount, so the hand-back must find the same folder
func TestHandBackCacheExpandsTheVariablesOfThePath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TEST_CACHE_ROOT", root)
	var calls []chownCall

	err := handBackCache(model.TestCache{Path: "$TEST_CACHE_ROOT", UID: ptr.To[uint32](1000)}, recordChown(&calls))

	require.NoError(t, err)
	require.Equal(t, []chownCall{{path: root, uid: 1000, gid: 0}}, calls)
}

func TestHandBackCacheGoesOnAfterAnError(t *testing.T) {
	cache, _ := newCacheDir(t)
	failure := errors.New("operation not permitted")
	var calls []chownCall
	lchown := func(path string, uid, gid int) error {
		calls = append(calls, chownCall{path: path, uid: uid, gid: gid})
		return failure
	}

	err := handBackCache(model.TestCache{Path: cache, UID: ptr.To[uint32](1000)}, lchown)

	require.ErrorIs(t, err, failure)
	require.Len(t, calls, 4)
}

func TestHandBackCacheOfAMissingFolderFails(t *testing.T) {
	var calls []chownCall

	err := handBackCache(model.TestCache{Path: filepath.Join(t.TempDir(), "missing"), UID: ptr.To[uint32](1000)}, recordChown(&calls))

	require.ErrorIs(t, err, fs.ErrNotExist)
	require.Empty(t, calls)
}

func TestRunTestHandsBackTheCachesAfterAFailedCommand(t *testing.T) {
	setFakeOktetoContext(t)
	cache, _ := newCacheDir(t)
	command := model.DeployCommand{Name: "unit", Command: "go test ./..."}
	executor := &fakeExecutor{}
	executor.On("Execute", command, mock.Anything).Return(errors.New("exit status 1"))
	runner := TestRunner{Executor: executor, Fs: afero.NewMemMapFs()}
	// a canceled context keeps the platform environment request off the network
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := runner.RunTest(ctx, TestParameters{
		Deployable: Entity{
			Commands: []model.DeployCommand{command},
			Caches:   []model.TestCache{{Path: cache, Mode: "0777"}},
		},
	})

	require.Error(t, err)
	require.Equal(t, fs.FileMode(0666), permOf(t, filepath.Join(cache, "sub", "file")))
}
