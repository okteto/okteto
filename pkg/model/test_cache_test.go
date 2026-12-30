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

package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v2"
)

func readTestCaches(t *testing.T, caches string) []TestCache {
	t.Helper()
	m, err := Read([]byte(fmt.Sprintf(`
test:
  unit:
    commands: ["go test ./..."]
    caches:
%s`, caches)))
	require.NoError(t, err)
	return m.Test["unit"].Caches
}

func uint32Ptr(v uint32) *uint32 {
	return &v
}

func TestReadTestCachePath(t *testing.T) {
	caches := readTestCaches(t, `      - node_modules`)

	require.Equal(t, []TestCache{{Path: "node_modules", Sharing: CacheSharingPrivate}}, caches)
}

func TestReadTestCacheObject(t *testing.T) {
	caches := readTestCaches(t, `      - path: /go/pkg/mod
        id: go-mod
        sharing: locked
        uid: 1000
        gid: 1001
        mode: 0775`)

	expected := []TestCache{{
		Path:    "/go/pkg/mod",
		ID:      "go-mod",
		Sharing: CacheSharingLocked,
		UID:     uint32Ptr(1000),
		GID:     uint32Ptr(1001),
		Mode:    "0775",
	}}
	require.Equal(t, expected, caches)
}

func TestReadTestCacheObjectDefaultsToPrivate(t *testing.T) {
	caches := readTestCaches(t, `      - path: /root/.npm`)

	require.Equal(t, []TestCache{{Path: "/root/.npm", Sharing: CacheSharingPrivate}}, caches)
}

func TestReadTestCacheKeepsModeAsWritten(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		expected string
	}{
		{
			name:     "unquoted with leading zero",
			mode:     "0775",
			expected: "0775",
		},
		{
			name:     "quoted",
			mode:     `"0775"`,
			expected: "0775",
		},
		{
			name:     "unquoted without leading zero",
			mode:     "775",
			expected: "775",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			caches := readTestCaches(t, fmt.Sprintf(`      - path: /cache
        mode: %s`, tt.mode))

			require.Equal(t, tt.expected, caches[0].Mode)
		})
	}
}

func TestReadTestCacheKeepsZeroIDs(t *testing.T) {
	caches := readTestCaches(t, `      - path: /cache
        uid: 0
        gid: 0`)

	require.Equal(t, uint32Ptr(0), caches[0].UID)
	require.Equal(t, uint32Ptr(0), caches[0].GID)
}

func TestReadTestCacheLeavesUnsetIDsUnset(t *testing.T) {
	caches := readTestCaches(t, `      - path: /cache
        mode: "0755"`)

	require.Nil(t, caches[0].UID)
	require.Nil(t, caches[0].GID)
}

func TestReadTestCacheRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		cache string
	}{
		{
			name: "unknown field",
			cache: `      - path: /cache
        size: 1Gi`,
		},
		{
			name: "negative uid",
			cache: `      - path: /cache
        uid: -1`,
		},
		{
			name: "gid that is not a number",
			cache: `      - path: /cache
        gid: users`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Read([]byte(fmt.Sprintf(`
test:
  unit:
    commands: ["go test ./..."]
    caches:
%s`, tt.cache)))

			require.Error(t, err)
		})
	}
}

func newTestWithCaches(caches ...TestCache) ManifestTests {
	return ManifestTests{
		"one": &Test{
			Commands: []TestCommand{{Command: "go test ./..."}},
			Caches:   caches,
		},
	}
}

func TestValidateTestCaches(t *testing.T) {
	tests := []struct {
		name  string
		cache TestCache
	}{
		{
			name:  "path",
			cache: TestCache{Path: "node_modules", Sharing: CacheSharingPrivate},
		},
		{
			name: "every option",
			cache: TestCache{
				Path:    "/go/pkg/mod",
				ID:      "go-mod",
				Sharing: CacheSharingLocked,
				UID:     uint32Ptr(1000),
				GID:     uint32Ptr(1000),
				Mode:    "0775",
			},
		},
		{
			name:  "shared",
			cache: TestCache{Path: "/cache", Sharing: CacheSharingShared},
		},
		{
			name:  "mode without leading zero",
			cache: TestCache{Path: "/cache", Sharing: CacheSharingPrivate, Mode: "755"},
		},
		{
			name:  "id with slashes and dots",
			cache: TestCache{Path: "/cache", Sharing: CacheSharingPrivate, ID: "/root/.cache/go-build"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, newTestWithCaches(tt.cache).Validate())
		})
	}
}

func TestValidateRejectsInvalidTestCaches(t *testing.T) {
	tests := []struct {
		expectedError error
		name          string
		cache         TestCache
	}{
		{
			name:          "no path",
			cache:         TestCache{Sharing: CacheSharingPrivate, ID: "go-mod"},
			expectedError: ErrCachePathRequired,
		},
		{
			name:          "unknown sharing",
			cache:         TestCache{Path: "/cache", Sharing: "exclusive"},
			expectedError: ErrInvalidCacheSharing,
		},
		{
			name:          "empty sharing",
			cache:         TestCache{Path: "/cache"},
			expectedError: ErrInvalidCacheSharing,
		},
		{
			name:          "decimal digits in mode",
			cache:         TestCache{Path: "/cache", Sharing: CacheSharingPrivate, Mode: "0789"},
			expectedError: ErrInvalidCacheMode,
		},
		{
			name:          "symbolic mode",
			cache:         TestCache{Path: "/cache", Sharing: CacheSharingPrivate, Mode: "u+rwx"},
			expectedError: ErrInvalidCacheMode,
		},
		{
			name:          "hexadecimal mode",
			cache:         TestCache{Path: "/cache", Sharing: CacheSharingPrivate, Mode: "0x1ff"},
			expectedError: ErrInvalidCacheMode,
		},
		{
			name:          "space in path",
			cache:         TestCache{Path: "/my cache", Sharing: CacheSharingPrivate},
			expectedError: ErrInvalidCachePath,
		},
		{
			name:          "comma in path",
			cache:         TestCache{Path: "/cache,uid=0", Sharing: CacheSharingPrivate},
			expectedError: ErrInvalidCachePath,
		},
		{
			name:          "comma in id",
			cache:         TestCache{Path: "/cache", Sharing: CacheSharingPrivate, ID: "go-mod,uid=0"},
			expectedError: ErrInvalidCacheID,
		},
		{
			name:          "space in id",
			cache:         TestCache{Path: "/cache", Sharing: CacheSharingPrivate, ID: "go mod"},
			expectedError: ErrInvalidCacheID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, newTestWithCaches(tt.cache).Validate(), tt.expectedError)
		})
	}
}

func TestValidateTestCacheErrorNamesTestAndCache(t *testing.T) {
	err := newTestWithCaches(TestCache{Path: "/go/pkg/mod", Sharing: "exclusive"}).Validate()

	require.EqualError(t, err, "test 'one' is invalid: cache '/go/pkg/mod': sharing must be 'shared', 'private' or 'locked'")
}

// okteto test sends the caches to remote-run inside the YAML of the deployable
func TestTestCacheKeepsItsValuesThroughYAML(t *testing.T) {
	cache := TestCache{Path: "/go/pkg/mod", ID: "go-mod", Sharing: CacheSharingLocked, UID: uint32Ptr(0), GID: uint32Ptr(1000), Mode: "0775"}

	b, err := yaml.Marshal(cache)
	require.NoError(t, err)
	var got TestCache
	require.NoError(t, yaml.Unmarshal(b, &got))

	require.Equal(t, cache, got)
}
