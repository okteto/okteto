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
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// CacheSharingShared lets concurrent runs write to the cache at the same time
	CacheSharingShared = "shared"
	// CacheSharingPrivate gives each concurrent run its own copy of the cache
	CacheSharingPrivate = "private"
	// CacheSharingLocked makes concurrent runs wait until the cache is free
	CacheSharingLocked = "locked"
)

var (
	ErrCachePathRequired   = errors.New("cache path is required")
	ErrInvalidCachePath    = errors.New("path cannot contain spaces or commas")
	ErrInvalidCacheID      = errors.New("id cannot contain spaces or commas")
	ErrInvalidCacheSharing = errors.New("sharing must be 'shared', 'private' or 'locked'")
	ErrInvalidCacheMode    = errors.New("mode must be an octal number, such as 0755")
)

// invalidMountChars are the characters a value can't have in the options of a cache mount
const invalidMountChars = ", \t\r\n"

// TestCache is a cache mounted while a test container runs. UID and GID are pointers because
// BuildKit keeps a separate cache when they are set, even to 0, so an unset value must stay unset
type TestCache struct {
	UID     *uint32 `yaml:"uid,omitempty"`
	GID     *uint32 `yaml:"gid,omitempty"`
	Path    string  `yaml:"path,omitempty"`
	ID      string  `yaml:"id,omitempty"`
	Sharing string  `yaml:"sharing,omitempty"`
	// Mode is kept as written, so an unquoted 0775 stays octal
	Mode string `yaml:"mode,omitempty"`
}

func (c *TestCache) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var path string
	err := unmarshal(&path)
	if err == nil {
		*c = TestCache{Path: path, Sharing: CacheSharingPrivate}
		return nil
	}

	// prevent recursion
	type testCacheAlias TestCache
	var extendedCache testCacheAlias
	err = unmarshal(&extendedCache)
	if err != nil {
		return err
	}
	if extendedCache.Sharing == "" {
		extendedCache.Sharing = CacheSharingPrivate
	}
	*c = TestCache(extendedCache)
	return nil
}

// validate checks the values the same way BuildKit reads them in a cache mount
func (c TestCache) validate() error {
	if c.Path == "" {
		return ErrCachePathRequired
	}
	// the path and the id are written unquoted in the mount options, where a space would end
	// the mount and a comma would start another option
	if strings.ContainsAny(c.Path, invalidMountChars) {
		return fmt.Errorf("cache '%s': %w", c.Path, ErrInvalidCachePath)
	}
	if strings.ContainsAny(c.ID, invalidMountChars) {
		return fmt.Errorf("cache '%s': %w", c.Path, ErrInvalidCacheID)
	}
	switch c.Sharing {
	case CacheSharingShared, CacheSharingPrivate, CacheSharingLocked:
	default:
		return fmt.Errorf("cache '%s': %w", c.Path, ErrInvalidCacheSharing)
	}
	if c.Mode != "" {
		if _, err := strconv.ParseUint(c.Mode, 8, 32); err != nil {
			return fmt.Errorf("cache '%s': %w", c.Path, ErrInvalidCacheMode)
		}
	}
	return nil
}
