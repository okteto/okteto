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
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	oktetoHttp "github.com/okteto/okteto/pkg/http"
)

// ProgressTracker reports the progress of a download
type ProgressTracker interface {
	// TrackProgress returns a reader that wraps stream and reports the bytes read from it.
	// totalSize is negative if the size of the download is unknown
	TrackProgress(src string, currentSize, totalSize int64, stream io.ReadCloser) io.ReadCloser
}

// download writes the content of url to the file dst
func download(url, dst string, p ProgressTracker) error {
	// one transport per download, so a retry opens a new connection and none is left open at the end
	transport := oktetoHttp.DefaultTransport()
	transport.DisableKeepAlives = true
	client := &http.Client{Transport: transport}

	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bad response code: %d", resp.StatusCode)
	}

	body := resp.Body
	if p != nil {
		body = p.TrackProgress(url, 0, resp.ContentLength, resp.Body)
		defer body.Close()
	}

	return writeFile(dst, body)
}

// extractFile writes the file called name inside the archive to dst. The rest of the archive is
// never written to disk, so the paths it contains don't need to be trusted.
func extractFile(archive, name, dst string) error {
	if strings.HasSuffix(archive, ".zip") {
		return extractFileFromZip(archive, name, dst)
	}
	return extractFileFromTarGz(archive, name, dst)
}

func extractFileFromZip(archive, name, dst string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()

	f, err := zr.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()

	return writeFile(dst, f)
}

func extractFileFromTarGz(archive, name, dst string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()

	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()

	tr := tar.NewReader(gr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg && path.Clean(h.Name) == name {
			break
		}
	}

	if err := writeFile(dst, tr); err != nil {
		return err
	}

	// gzip only verifies the checksum when it reaches the end of the file
	_, err = io.Copy(io.Discard, gr)
	return err
}

func writeFile(dst string, r io.Reader) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}

	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}

	return f.Close()
}
