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

package displayer

import (
	"io"
	"strings"
	"testing"
	"time"

	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/stretchr/testify/require"
)

func TestDisplayerLongLines(t *testing.T) {
	longLine := strings.Repeat("a", 200*1024)
	payload := longLine + "\ntrailing line\n"

	formats := []string{
		oktetoLog.PlainFormat,
		oktetoLog.TTYFormat,
		oktetoLog.JSONFormat,
	}

	for _, format := range formats {
		t.Run(format+"/stdout", func(t *testing.T) {
			stdout := strings.NewReader(payload)
			d := NewDisplayer(format, stdout, nil)
			d.Display("test")
			require.Equal(t, 0, stdout.Len(), "stdout reader should be completely drained")
		})

		t.Run(format+"/stderr", func(t *testing.T) {
			stderr := strings.NewReader(payload)
			d := NewDisplayer(format, nil, stderr)
			d.Display("test")
			require.Equal(t, 0, stderr.Len(), "stderr reader should be completely drained")
		})

		t.Run(format+"/pipe_no_deadlock", func(t *testing.T) {
			pr, pw := io.Pipe()
			writeDone := make(chan error, 1)
			go func() {
				_, err := io.WriteString(pw, payload)
				_ = pw.Close()
				writeDone <- err
			}()

			displayDone := make(chan struct{})
			go func() {
				d := NewDisplayer(format, pr, nil)
				d.Display("test")
				close(displayDone)
			}()

			select {
			case err := <-writeDone:
				require.NoError(t, err)
			case <-time.After(2 * time.Second):
				_ = pr.Close()
				t.Fatal("timed out waiting for writer to finish; displayer stopped draining pipe")
			}

			select {
			case <-displayDone:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for Display to finish")
			}
		})
	}
}
