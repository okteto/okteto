// Copyright 2023 The Okteto Authors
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

package utils

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestProgressBar_TrackProgress(t *testing.T) {
	tests := []struct {
		name        string
		data        string
		currentSize int64
		totalSize   int64
	}{
		{
			name:      "known total size",
			data:      "syncthing binary contents",
			totalSize: int64(len("syncthing binary contents")),
		},
		{
			name: "unknown total size",
			data: "syncthing binary contents",
		},
		{
			name:        "resumed download",
			data:        "remaining bytes",
			currentSize: 10,
			totalSize:   int64(10 + len("remaining bytes")),
		},
		{
			name: "empty stream",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &ProgressBar{}
			rc := p.TrackProgress("/tmp/downloads/syncthing.tar.gz", tt.currentSize, tt.totalSize, io.NopCloser(strings.NewReader(tt.data)))

			got, err := io.ReadAll(rc)
			require.NoError(t, err)
			require.Equal(t, tt.data, string(got))
			require.NoError(t, rc.Close())
		})
	}
}

func TestProgressBar_TrackProgressOverlappingStreams(t *testing.T) {
	p := &ProgressBar{}
	first := p.TrackProgress("first.tar.gz", 0, 5, io.NopCloser(strings.NewReader("first")))
	second := p.TrackProgress("second.tar.gz", 0, 6, io.NopCloser(strings.NewReader("second")))

	gotFirst, err := io.ReadAll(first)
	require.NoError(t, err)
	gotSecond, err := io.ReadAll(second)
	require.NoError(t, err)

	require.NoError(t, first.Close())
	require.NoError(t, second.Close())
	require.Equal(t, "first", string(gotFirst))
	require.Equal(t, "second", string(gotSecond))
}
