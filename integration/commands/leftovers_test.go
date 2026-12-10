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
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/model"
	"github.com/stretchr/testify/require"
)

const (
	// fakeCLILogEnvVar makes the test binary act as the okteto CLI that the helpers run:
	// it appends its arguments and token to the file the variable names, and exits successfully
	fakeCLILogEnvVar = "OKTETO_TEST_FAKE_CLI_LOG"
	// fakeCLIFailEnvVar makes the fake CLI exit with an error when its arguments start with the variable's value
	fakeCLIFailEnvVar = "OKTETO_TEST_FAKE_CLI_FAIL"
	// fakeCLIFailOutputEnvVar is what the fake CLI prints when it exits with an error
	fakeCLIFailOutputEnvVar = "OKTETO_TEST_FAKE_CLI_FAIL_OUTPUT"
)

func TestMain(m *testing.M) {
	if logPath := os.Getenv(fakeCLILogEnvVar); logPath != "" {
		os.Exit(runFakeCLI(logPath))
	}
	os.Exit(m.Run())
}

func runFakeCLI(logPath string) int {
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return 1
	}
	defer f.Close()
	args := strings.Join(os.Args[1:], " ")
	if _, err := fmt.Fprintf(f, "%s token=%s\n", args, os.Getenv(model.OktetoTokenEnvVar)); err != nil {
		return 1
	}
	if failOn := os.Getenv(fakeCLIFailEnvVar); failOn != "" && strings.HasPrefix(args, failOn) {
		fmt.Print(os.Getenv(fakeCLIFailOutputEnvVar))
		return 1
	}
	return 0
}

// fakeCLI returns the path of a fake okteto CLI and a function that lists the commands it ran.
// It also empties the tracked namespaces and previews before and after the test.
func fakeCLI(t *testing.T) (string, func() []string) {
	t.Helper()
	clearTracked()
	t.Cleanup(clearTracked)

	logPath := filepath.Join(t.TempDir(), "commands.log")
	require.NoError(t, os.WriteFile(logPath, nil, 0600))
	t.Setenv(fakeCLILogEnvVar, logPath)
	t.Setenv(fakeCLIFailEnvVar, "")

	oktetoPath, err := os.Executable()
	require.NoError(t, err)

	return oktetoPath, func() []string {
		content, err := os.ReadFile(logPath)
		require.NoError(t, err)
		return slices.DeleteFunc(strings.Split(string(content), "\n"), func(line string) bool { return line == "" })
	}
}

func clearTracked() {
	tracked.Lock()
	defer tracked.Unlock()
	clear(tracked.namespaces)
	clear(tracked.previews)
}

func TestDeleteLeftoversDeletesTheNamespacesTheTestsDidNotDelete(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	require.NoError(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "deleted", Token: "token-a"}))
	require.NoError(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "left-behind", Token: "token-b"}))
	require.NoError(t, RunOktetoDeleteNamespace(oktetoPath, &NamespaceOptions{Namespace: "deleted", Token: "token-a"}))

	DeleteLeftovers()

	require.Equal(t, []string{
		"namespace create deleted -l debug token=token-a",
		"namespace create left-behind -l debug token=token-b",
		"namespace delete deleted token=token-a",
		"namespace delete left-behind --wait=false token=token-b",
	}, commandsRun())
}

func TestDeleteLeftoversDestroysThePreviewsTheTestsDidNotDestroy(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	require.NoError(t, RunOktetoDeployPreview(oktetoPath, &DeployPreviewOptions{Namespace: "destroyed", Token: "token"}))
	require.NoError(t, RunOktetoDeployPreview(oktetoPath, &DeployPreviewOptions{Namespace: "left-behind", Token: "token"}))
	require.NoError(t, RunOktetoPreviewDestroy(oktetoPath, &DestroyPreviewOptions{Namespace: "destroyed", Token: "token"}))

	DeleteLeftovers()

	require.Equal(t, []string{
		"preview deploy destroyed --scope global --branch master token=token",
		"preview deploy left-behind --scope global --branch master token=token",
		"preview destroy destroyed token=token",
		"preview destroy left-behind --wait=false token=token",
	}, commandsRun())
}

func TestDeleteLeftoversDestroysAPreviewWhoseDeployFailed(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	t.Setenv(fakeCLIFailEnvVar, "preview deploy")
	require.Error(t, RunOktetoDeployPreview(oktetoPath, &DeployPreviewOptions{Namespace: "timed-out", Token: "token"}))
	t.Setenv(fakeCLIFailEnvVar, "")

	DeleteLeftovers()

	require.Equal(t, []string{
		"preview deploy timed-out --scope global --branch master token=token",
		"preview destroy timed-out --wait=false token=token",
	}, commandsRun())
}

func TestDeleteLeftoversSkipsANamespaceWhoseCreateFailed(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	t.Setenv(fakeCLIFailEnvVar, "namespace create")
	require.Error(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "owned-by-another-run", Token: "token"}))

	DeleteLeftovers()

	require.Equal(t, []string{
		"namespace create owned-by-another-run -l debug token=token",
	}, commandsRun())
}

func TestDeleteLeftoversDeletesANamespaceThatFailedToActivate(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	t.Setenv(fakeCLIFailEnvVar, "namespace create")
	t.Setenv(fakeCLIFailOutputEnvVar, "x failed to activate your new namespace not-activated: context error")
	require.Error(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "not-activated", Token: "token"}))
	t.Setenv(fakeCLIFailEnvVar, "")

	DeleteLeftovers()

	require.Equal(t, []string{
		"namespace create not-activated -l debug token=token",
		"namespace delete not-activated --wait=false token=token",
	}, commandsRun())
}

func TestDeleteLeftoversRetriesANamespaceWhoseDeleteFailed(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	require.NoError(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "stuck", Token: "token"}))
	t.Setenv(fakeCLIFailEnvVar, "namespace delete")
	require.Error(t, RunOktetoDeleteNamespace(oktetoPath, &NamespaceOptions{Namespace: "stuck", Token: "token"}))
	t.Setenv(fakeCLIFailEnvVar, "")

	DeleteLeftovers()

	require.Equal(t, []string{
		"namespace create stuck -l debug token=token",
		"namespace delete stuck token=token",
		"namespace delete stuck --wait=false token=token",
	}, commandsRun())
}

func TestDeleteLeftoversDeletesEachLeftoverOnce(t *testing.T) {
	oktetoPath, commandsRun := fakeCLI(t)
	require.NoError(t, RunOktetoCreateNamespace(oktetoPath, &NamespaceOptions{Namespace: "left-behind", Token: "token"}))

	DeleteLeftovers()
	DeleteLeftovers()

	require.Equal(t, []string{
		"namespace create left-behind -l debug token=token",
		"namespace delete left-behind --wait=false token=token",
	}, commandsRun())
}
