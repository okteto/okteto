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

package syncthing

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/stretchr/testify/require"
)

type archiveFile struct {
	name    string
	content []byte
}

// archiveFiles adds another file with the same base name before the requested one: the Syncthing
// archives have service files that are also called syncthing
func archiveFiles(name string, content []byte) []archiveFile {
	return []archiveFile{
		{name: "etc/" + path.Base(name), content: []byte("service file")},
		{name: name, content: content},
	}
}

func tarGzArchive(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, f := range archiveFiles(name, content) {
		require.NoError(t, tw.WriteHeader(&tar.Header{
			Name:     f.name,
			Mode:     0o4755,
			Size:     int64(len(f.content)),
			Typeflag: tar.TypeReg,
		}))
		_, err := tw.Write(f.content)
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gw.Close())
	return buf.Bytes()
}

func zipArchive(t *testing.T, name string, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range archiveFiles(name, content) {
		hdr := &zip.FileHeader{Name: f.name, Method: zip.Deflate}
		hdr.SetMode(os.ModeSetuid | 0o755)
		w, err := zw.CreateHeader(hdr)
		require.NoError(t, err)
		_, err = w.Write(f.content)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// serveSyncthing makes Install download syncthing from handler and install it in a temporary okteto folder
func serveSyncthing(t *testing.T, ext string, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	urlFormat := server.URL + "/syncthing-v%[1]s" + ext
	original := downloadURLFormats
	t.Cleanup(func() { downloadURLFormats = original })
	downloadURLFormats = map[string]string{
		"linux":       urlFormat,
		"arm":         urlFormat,
		"arm64":       urlFormat,
		"darwinArm64": urlFormat,
		"darwin":      urlFormat,
		"windows":     urlFormat,
	}
	t.Setenv(constants.OktetoFolderEnvVar, t.TempDir())
}

func respondWith(payload []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(payload)
	}
}

func flipByte(payload []byte, i int) []byte {
	flipped := bytes.Clone(payload)
	flipped[i] ^= 0xff
	return flipped
}

// fakeProgressTracker does not close the stream it wraps, like the progress bar used by okteto up
type fakeProgressTracker struct {
	stream    io.Reader
	totalSize int64
	read      int64
	closed    bool
}

func (p *fakeProgressTracker) TrackProgress(_ string, _, totalSize int64, stream io.ReadCloser) io.ReadCloser {
	p.stream = stream
	p.totalSize = totalSize
	return p
}

func (p *fakeProgressTracker) Read(b []byte) (int, error) {
	n, err := p.stream.Read(b)
	p.read += int64(n)
	return n, err
}

func (p *fakeProgressTracker) Close() error {
	p.closed = true
	return nil
}

func TestInstallDownloadsAndExtractsArchive(t *testing.T) {
	version := GetMinimumVersion().String()
	binary := []byte("fake syncthing binary")

	tests := []struct {
		archive func(*testing.T, string, []byte) []byte
		name    string
		ext     string
	}{
		{
			name:    "tar.gz",
			ext:     ".tar.gz",
			archive: tarGzArchive,
		},
		{
			name:    "zip",
			ext:     ".zip",
			archive: zipArchive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := tt.archive(t, fmt.Sprintf("syncthing-v%s/%s", version, getBinaryName()), binary)
			serveSyncthing(t, tt.ext, respondWith(payload))

			require.NoError(t, Install(nil))

			got, err := os.ReadFile(getInstallPath())
			require.NoError(t, err)
			require.Equal(t, binary, got)
		})
	}
}

func TestInstallReportsProgress(t *testing.T) {
	name := fmt.Sprintf("syncthing-v%s/%s", GetMinimumVersion(), getBinaryName())
	payload := tarGzArchive(t, name, []byte("fake syncthing binary"))
	serveSyncthing(t, ".tar.gz", respondWith(payload))

	p := &fakeProgressTracker{}
	require.NoError(t, Install(p))

	require.Equal(t, int64(len(payload)), p.totalSize)
	require.Equal(t, int64(len(payload)), p.read)
	require.True(t, p.closed)
}

func TestInstallUsesANewConnectionOnEachAttempt(t *testing.T) {
	var clients []string
	serveSyncthing(t, ".tar.gz", func(w http.ResponseWriter, r *http.Request) {
		clients = append(clients, r.RemoteAddr)
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	require.Error(t, Install(nil))
	require.Error(t, Install(nil))

	require.Len(t, clients, 2)
	require.NotEqual(t, clients[0], clients[1])
}

// requireInstallError checks that Install fails and does not touch the binary that was already installed
func requireInstallError(t *testing.T, ext string, handler http.HandlerFunc, wantErr string) {
	t.Helper()
	serveSyncthing(t, ext, handler)
	installed := []byte("installed syncthing binary")
	require.NoError(t, os.WriteFile(getInstallPath(), installed, 0700))

	require.ErrorContains(t, Install(nil), wantErr)

	got, err := os.ReadFile(getInstallPath())
	require.NoError(t, err)
	require.Equal(t, installed, got)
}

func TestInstallBadStatusCode(t *testing.T) {
	requireInstallError(t, ".tar.gz", http.NotFound, "bad response code: 404")
}

func TestInstallDownloadCutShort(t *testing.T) {
	name := fmt.Sprintf("syncthing-v%s/%s", GetMinimumVersion(), getBinaryName())
	payload := tarGzArchive(t, name, []byte("fake syncthing binary"))

	requireInstallError(t, ".tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload[:len(payload)-1])
	}, "unexpected EOF")
}

func TestInstallInvalidArchive(t *testing.T) {
	name := fmt.Sprintf("syncthing-v%s/%s", GetMinimumVersion(), getBinaryName())
	tarGz := tarGzArchive(t, name, []byte("fake syncthing binary"))
	zipped := zipArchive(t, name, []byte("fake syncthing binary"))

	// the gzip checksum is the first field of the 8 bytes trailer
	tarGzChecksum := len(tarGz) - 8
	// the zip checksum is 16 bytes after the start of the last central directory header
	zipChecksum := bytes.LastIndex(zipped, []byte("PK\x01\x02")) + 16

	tests := []struct {
		name    string
		ext     string
		wantErr string
		payload []byte
	}{
		{
			name:    "not a tar.gz",
			ext:     ".tar.gz",
			payload: []byte("<html>this is not an archive</html>"),
			wantErr: "gzip: invalid header",
		},
		{
			name:    "not a zip",
			ext:     ".zip",
			payload: []byte("<html>this is not an archive</html>"),
			wantErr: "zip: not a valid zip file",
		},
		{
			name:    "wrong checksum tar.gz",
			ext:     ".tar.gz",
			payload: flipByte(tarGz, tarGzChecksum),
			wantErr: "gzip: invalid checksum",
		},
		{
			name:    "wrong checksum zip",
			ext:     ".zip",
			payload: flipByte(zipped, zipChecksum),
			wantErr: "zip: checksum error",
		},
		{
			name:    "without the binary tar.gz",
			ext:     ".tar.gz",
			payload: tarGzArchive(t, "syncthing/README.txt", nil),
			wantErr: "file does not exist",
		},
		{
			name:    "without the binary zip",
			ext:     ".zip",
			payload: zipArchive(t, "syncthing/README.txt", nil),
			wantErr: "file does not exist",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireInstallError(t, tt.ext, respondWith(tt.payload), tt.wantErr)
		})
	}
}

func TestExtractFileOnlyWritesTheRequestedFile(t *testing.T) {
	tests := []struct {
		archive func(*testing.T, string, []byte) []byte
		name    string
		ext     string
	}{
		{
			name:    "tar.gz",
			ext:     ".tar.gz",
			archive: tarGzArchive,
		},
		{
			name:    "zip",
			ext:     ".zip",
			archive: zipArchive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "download")
			require.NoError(t, os.Mkdir(dir, 0700))
			archive := filepath.Join(dir, "archive"+tt.ext)
			require.NoError(t, os.WriteFile(archive, tt.archive(t, "../outside", []byte("malicious")), 0600))

			err := extractFile(archive, "syncthing/syncthing", filepath.Join(dir, "syncthing"))
			require.ErrorIs(t, err, fs.ErrNotExist)

			require.NoFileExists(t, filepath.Join(root, "outside"))
			require.NoFileExists(t, filepath.Join(dir, "syncthing"))
		})
	}
}
