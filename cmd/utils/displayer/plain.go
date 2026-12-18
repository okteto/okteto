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
	"bufio"
	"context"
	"io"
	"os"
	"sync"

	oktetoLog "github.com/okteto/okteto/pkg/log"
)

type plainDisplayer struct {
	stdoutReader *bufio.Reader
	stderrReader *bufio.Reader

	commandContext context.Context
	cancel         context.CancelFunc
}

func newPlainDisplayer(stdout, stderr io.Reader) *plainDisplayer {
	var (
		stdoutReader *bufio.Reader
		stderrReader *bufio.Reader
	)
	if stdout != nil {
		stdoutReader = bufio.NewReader(stdout)
	}
	if stderr != nil {
		stderrReader = bufio.NewReader(stderr)
	}

	commandContext, cancel := context.WithCancel(context.Background())

	return &plainDisplayer{
		stdoutReader:   stdoutReader,
		stderrReader:   stderrReader,
		commandContext: commandContext,
		cancel:         cancel,
	}
}

func (d *plainDisplayer) Display(_ string) {
	var wg sync.WaitGroup
	wgDelta := 0
	if d.stdoutReader != nil {
		wgDelta++
	}
	if d.stderrReader != nil {
		wgDelta++
	}
	wg.Add(wgDelta)
	if d.stdoutReader != nil {
		go func() {
			defer wg.Done()
			_ = readLines(d.commandContext, d.stdoutReader, func(line string) {
				oktetoLog.FPrintln(os.Stdout, line)
			})
		}()
	}

	if d.stderrReader != nil {
		go func() {
			defer wg.Done()
			_ = readLines(d.commandContext, d.stderrReader, func(line string) {
				oktetoLog.FWarning(os.Stdout, "%s", line)
			})
		}()
	}
	wg.Wait()
}

// CleanUp stops displaying
func (d *plainDisplayer) CleanUp(_ error) {
	d.cancel()
	<-d.commandContext.Done()
}
