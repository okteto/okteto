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

package deployable

import (
	"io/fs"
	"os"
	"path/filepath"

	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	"k8s.io/utils/ptr"
)

// handBackCaches hands the caches of a test back once its commands end. Tests run as root, so the
// files they leave in a cache belong to root, and a build as another user that mounts the same
// cache couldn't write to them. Errors are only logged: they must not change the test's result.
func handBackCaches(caches []model.TestCache) {
	for _, cache := range caches {
		if err := handBackCache(cache, os.Lchown); err != nil {
			oktetoLog.Infof("could not hand back the cache '%s': %s", cache.Path, err)
		}
	}
}

// handBackCache gives every file of a cache to its uid and gid, a missing one being 0 as in
// BuildKit, or opens them to everyone when it sets only a mode. The path is expanded as the shell
// of the test would, since BuildKit expanded the target of the mount with the same variables.
// Symbolic links are never followed, so nothing outside the cache changes. It goes on after an
// error, as chown -R does, and returns the first one.
func handBackCache(cache model.TestCache, lchown func(name string, uid, gid int) error) error {
	change := handBackChange(cache, lchown)
	if change == nil {
		return nil
	}
	var firstErr error
	_ = filepath.WalkDir(os.ExpandEnv(cache.Path), func(path string, entry fs.DirEntry, err error) error {
		if err == nil {
			err = change(path, entry)
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return nil
	})
	return firstErr
}

// handBackChange returns the change the hand-back makes to each file of a cache, or nil for a
// cache that sets no uid, gid or mode
func handBackChange(cache model.TestCache, lchown func(name string, uid, gid int) error) func(string, fs.DirEntry) error {
	if cache.UID != nil || cache.GID != nil {
		uid, gid := int(ptr.Deref(cache.UID, 0)), int(ptr.Deref(cache.GID, 0))
		return func(path string, _ fs.DirEntry) error {
			return lchown(path, uid, gid)
		}
	}
	if cache.Mode != "" {
		return func(path string, entry fs.DirEntry) error {
			if entry.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return os.Chmod(path, openToEveryone(info.Mode()))
		}
	}
	return nil
}

// openToEveryone returns the mode with read and write for everyone, and execute for everyone on a
// directory or on a file someone can already execute, as chmod a+rwX does
func openToEveryone(mode fs.FileMode) fs.FileMode {
	perm := mode.Perm() | 0666
	if mode.IsDir() || mode.Perm()&0111 != 0 {
		perm |= 0111
	}
	return perm | mode&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)
}
