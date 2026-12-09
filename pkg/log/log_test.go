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

package log

import (
	"bytes"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_RedactMessage(t *testing.T) {
	var tests = []struct {
		name     string
		message  string
		expected string
		masked   []string
	}{
		{
			name:     "no banned words",
			message:  "hello this is a test",
			masked:   []string{},
			expected: "hello this is a test",
		},
		{
			name:     "one banned word to replace",
			message:  "hello this is a test",
			masked:   []string{"this"},
			expected: "hello *** is a test",
		},
		{
			name:     "one banned word to replace in-word",
			message:  "hello this is a test",
			masked:   []string{"is"},
			expected: "hello th*** *** a test",
		},
		{
			name:     "overlapping banned words to replace",
			message:  "hello this is a test",
			masked:   []string{"this", "is"},
			expected: "hello *** *** a test",
		},
		{
			name:     "multiline to replace",
			message:  "A\nB\nC",
			masked:   []string{"A\nB\nC"},
			expected: "***",
		},
		{
			name:     "secret that holds a GitHub token is masked whole",
			message:  `config={"github":"` + classicToken + `","db":"other-secret"}`,
			masked:   []string{`{"github":"` + classicToken + `","db":"other-secret"}`},
			expected: "config=***",
		},
		{
			name:     "known value that is the prefix of a GitHub token",
			message:  "token " + fineGrainedToken + " here",
			masked:   []string{"github"},
			expected: "token *** here",
		},
		{
			name:     "known value inside a GitHub token",
			message:  "token " + classicToken,
			masked:   []string{"a1B2a1"},
			expected: "token ***",
		},
		{
			name:     "known values that overlap are masked together",
			message:  "abcdefgh",
			masked:   []string{"abcdef", "cdefgh"},
			expected: "***",
		},
		{
			name:     "GitHub token that isn't a known secret",
			message:  "token " + installationToken + " and other-secret",
			masked:   []string{"other-secret"},
			expected: "token *** and ***",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log.maskedWords = tt.masked
			EnableMasking()
			result := redactMessage(tt.message)
			assert.Equal(t, tt.expected, result)
			DisableMasking()
			result = redactMessage(tt.message)
			assert.Equal(t, tt.message, result)
		})
	}
}

func TestSetOutputFormat(t *testing.T) {
	Init(logrus.DebugLevel)
	var tests = []struct {
		expectedWriter    interface{}
		name              string
		hasSpinnerSupport bool
	}{
		{
			name:              "tty",
			expectedWriter:    &TTYWriter{},
			hasSpinnerSupport: true,
		},
		{
			name:              "plain",
			expectedWriter:    &PlainWriter{},
			hasSpinnerSupport: false,
		},
		{
			name:              "json",
			expectedWriter:    &JSONWriter{},
			hasSpinnerSupport: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			SetOutputFormat(tt.name)
			assert.IsType(t, tt.expectedWriter, log.writer)
			assert.Equal(t, tt.hasSpinnerSupport, log.spinner.spinnerSupport)
		})
	}
}

func TestAddToBufferIsSafeForConcurrentWriters(t *testing.T) {
	Init(logrus.WarnLevel)
	// Lines are only buffered while a stage is set
	SetStage("Building services")
	t.Cleanup(func() { SetStage("") })

	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			AddToBuffer(InfoLevel, "%s", "line")
		}()
	}
	wg.Wait()

	require.Equal(t, 20, strings.Count(GetOutputBuffer().String(), "line"))
}

func TestAddMaskedSecretMasksShortValues(t *testing.T) {
	Init(logrus.InfoLevel)
	t.Cleanup(func() {
		DisableMasking()
		Init(logrus.InfoLevel)
	})

	AddMaskedSecret("1234")
	AddMaskedWord("abcd")
	EnableMasking()

	assert.Equal(t, "pin *** and abcd", redactMessage("pin 1234 and abcd"))
}

func TestAddMaskedSecretMasksLongLinesOfMultilineValues(t *testing.T) {
	Init(logrus.InfoLevel)
	t.Cleanup(func() {
		DisableMasking()
		Init(logrus.InfoLevel)
	})

	AddMaskedSecret("{\n  \"key\": \"private-value\"\n}")
	EnableMasking()

	assert.Equal(t, "*** {}", redactMessage("\"key\": \"private-value\" {}"))
}

func TestAddMaskedSecretIgnoresBlankValues(t *testing.T) {
	Init(logrus.InfoLevel)
	t.Cleanup(func() {
		DisableMasking()
		Init(logrus.InfoLevel)
	})

	AddMaskedSecret("  ")
	EnableMasking()

	assert.Equal(t, "a  b", redactMessage("a  b"))
}

func TestFormattedHelpersRedactMaskedValues(t *testing.T) {
	const registered = "registered-value-0123"
	line := "value: " + registered

	tests := []struct {
		print func(out io.Writer)
		name  string
	}{
		{name: "FWarning", print: func(out io.Writer) { FWarning(out, "%s", line) }},
		{name: "Warning", print: func(io.Writer) { Warning("%s", line) }},
		{name: "Yellow", print: func(io.Writer) { Yellow("%s", line) }},
		{name: "Green", print: func(io.Writer) { Green("%s", line) }},
		{name: "Success", print: func(io.Writer) { Success("%s", line) }},
		{name: "Information", print: func(io.Writer) { Information("%s", line) }},
		{name: "Hint", print: func(io.Writer) { Hint("%s", line) }},
		{name: "AddToBuffer", print: func(io.Writer) { AddToBuffer(InfoLevel, "%s", line) }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			Init(logrus.InfoLevel)
			t.Cleanup(func() {
				DisableMasking()
				SetStage("")
				Init(logrus.WarnLevel)
			})
			out := &bytes.Buffer{}
			SetOutput(out)
			SetOutputFormat(PlainFormat)
			SetStage("deploy")
			AddMaskedWord(registered)
			EnableMasking()

			tt.print(out)

			assert.NotContains(t, out.String()+GetOutputBuffer().String(), registered)
			assert.Contains(t, GetOutputBuffer().String(), "value: ***")
		})
	}
}
