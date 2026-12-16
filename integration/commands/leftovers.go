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

package commands

import (
	"log"
	"maps"
	"sync"
)

// leftover is what DeleteLeftovers needs to delete a namespace or a preview
type leftover struct {
	oktetoPath string
	token      string
}

// tracked holds the namespaces and previews the tests created and haven't deleted yet
var tracked = struct {
	namespaces map[string]leftover
	previews   map[string]leftover
	sync.Mutex
}{
	namespaces: map[string]leftover{},
	previews:   map[string]leftover{},
}

func track(resources map[string]leftover, name, oktetoPath, token string) {
	tracked.Lock()
	defer tracked.Unlock()
	resources[name] = leftover{oktetoPath: oktetoPath, token: token}
}

func untrack(resources map[string]leftover, name string) {
	tracked.Lock()
	defer tracked.Unlock()
	delete(resources, name)
}

// DeleteLeftovers deletes the namespaces and previews the tests created and didn't delete.
// A failed test stops before the step that deletes them, so call it from TestMain after m.Run.
// It doesn't wait for the deletion to finish.
func DeleteLeftovers() {
	tracked.Lock()
	namespaces := maps.Clone(tracked.namespaces)
	previews := maps.Clone(tracked.previews)
	tracked.Unlock()

	for name, l := range previews {
		opts := &DestroyPreviewOptions{Namespace: name, Token: l.token, NoWait: true}
		if err := RunOktetoPreviewDestroy(l.oktetoPath, opts); err != nil {
			log.Printf("could not destroy leftover preview %s: %s", name, err)
		}
	}
	for name, l := range namespaces {
		opts := &NamespaceOptions{Namespace: name, Token: l.token, NoWait: true}
		if err := RunOktetoDeleteNamespace(l.oktetoPath, opts); err != nil {
			log.Printf("could not delete leftover namespace %s: %s", name, err)
		}
	}
}
