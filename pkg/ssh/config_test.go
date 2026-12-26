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

package ssh

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var (
	sshConfigExample = `VisualHostKey yes

# dev
Host dev
  HostName 127.0.0.1
  User ubuntu
  Port 22
Host *.google.com *.yahoo.com
  User root
`
)

func TestWriteToNewFile(t *testing.T) {
	config, err := parse(strings.NewReader(sshConfigExample))
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "config")

	if err := config.writeToFilepath(path); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	})

	_, err = parse(f)
	if err != nil {
		t.Fatal(err)
	}
}

func TestParseAndWriteTo(t *testing.T) {

	config, err := parse(strings.NewReader(sshConfigExample))
	if err != nil {
		t.Fatal(err)
	}

	buf := &bytes.Buffer{}

	if err := config.writeTo(buf); err != nil {
		t.Fatal(err)
	}

	if buf.String() != sshConfigExample {

		fmt.Println("==== expected")
		fmt.Println(sshConfigExample)
		fmt.Println("==== actual")
		fmt.Println(buf.String())
		fmt.Println("====")

		t.Errorf("input output mismatch")
	}

}

func TestParse_EmptyAndGlobalOnlyConfigsDoNotAppendEmptyParam(t *testing.T) {
	tt := []struct {
		name            string
		input           string
		expectedGlobals int
		expectedOutput  string
	}{
		{
			name:            "empty_config",
			input:           "",
			expectedGlobals: 0,
			expectedOutput:  "",
		},
		{
			name:            "global_only_config",
			input:           "ServerAliveInterval 60\n",
			expectedGlobals: 1,
			expectedOutput:  "ServerAliveInterval 60\n\n",
		},
		{
			name:            "comments_only_config",
			input:           "# user ssh config\n",
			expectedGlobals: 1,
			expectedOutput:  "\n# user ssh config\n\n",
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parse(strings.NewReader(tc.input))
			require.NoError(t, err)
			require.Len(t, cfg.globals, tc.expectedGlobals)

			buf := &bytes.Buffer{}
			require.NoError(t, cfg.writeTo(buf))
			require.Equal(t, tc.expectedOutput, buf.String())
		})
	}
}

func TestParse_CaseInsensitiveKeywords(t *testing.T) {
	input := `host dev.okteto
  hostname 127.0.0.1
  port 2222
  strictHostKeyChecking no
`
	cfg, err := parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Empty(t, cfg.globals)
	require.Len(t, cfg.hosts, 1)

	h := cfg.getHost("dev.okteto")
	require.NotNil(t, h)
	require.Equal(t, "127.0.0.1", h.getParam(hostNameKeyword).value())
	require.Equal(t, "2222", h.getParam(portKeyword).value())
	require.Equal(t, "no", h.getParam(strictHostKeyCheckingKeyword).value())

	idx, found := findHost(cfg, "dev.okteto")
	require.True(t, found)
	require.Equal(t, 0, idx)
}

func TestParse_EqualsSeparatorAndQuotedArguments(t *testing.T) {
	input := `Host=dev.okteto
  HostName = 127.0.0.1
  Port=2222
  StrictHostKeyChecking=no
  IdentityFile "/Users/Jane Doe/.okteto/id_rsa_okteto"
  SetEnv=FOO=bar
`
	cfg, err := parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Empty(t, cfg.globals)
	require.Len(t, cfg.hosts, 1)

	h := cfg.getHost("dev.okteto")
	require.NotNil(t, h)
	require.Equal(t, "127.0.0.1", h.getParam(hostNameKeyword).value())
	require.Equal(t, "2222", h.getParam(portKeyword).value())
	require.Equal(t, "no", h.getParam(strictHostKeyCheckingKeyword).value())

	idParam := h.getParam(identityFile)
	require.NotNil(t, idParam)
	require.Equal(t, []string{`"/Users/Jane Doe/.okteto/id_rsa_okteto"`}, idParam.args)
	require.Equal(t, `"/Users/Jane Doe/.okteto/id_rsa_okteto"`, idParam.value())

	envParam := h.getParam("SetEnv")
	require.NotNil(t, envParam)
	require.Equal(t, []string{"FOO=bar"}, envParam.args)

	// Verify quoted IdentityFile matches ssh.go's representation and round-trips cleanly.
	var buf bytes.Buffer
	require.NoError(t, cfg.writeTo(&buf))
	reparsed, err := parse(&buf)
	require.NoError(t, err)
	reID := reparsed.getHost("dev.okteto").getParam(identityFile)
	require.NotNil(t, reID)
	require.Equal(t, []string{`"/Users/Jane Doe/.okteto/id_rsa_okteto"`}, reID.args)
}

func TestParseLine_IndentedAndConventional(t *testing.T) {
	kw, args := parseLine("  HostName = 127.0.0.1  ")
	require.Equal(t, "HostName", kw)
	require.Equal(t, []string{"127.0.0.1"}, args)

	kw, args = parseLine("\tIdentityFile \"/Users/Jane Doe/.okteto/id_rsa_okteto\"\r\n")
	require.Equal(t, "IdentityFile", kw)
	require.Equal(t, []string{`"/Users/Jane Doe/.okteto/id_rsa_okteto"`}, args)

	input := "Host foo\n  HostName 127.0.0.1\n\tPort 2222\n  IdentityFile \"/Users/Jane Doe/.okteto/id_rsa_okteto\"\n"
	cfg, err := parse(strings.NewReader(input))
	require.NoError(t, err)
	h := cfg.getHost("foo")
	require.NotNil(t, h)
	require.Equal(t, "127.0.0.1", h.getParam(hostNameKeyword).value())
	require.Equal(t, "2222", h.getParam(portKeyword).value())
	require.Equal(t, `"/Users/Jane Doe/.okteto/id_rsa_okteto"`, h.getParam(identityFile).value())
}
