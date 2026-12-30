//go:build integration
// +build integration

// Copyright 2024 The Okteto Authors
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

package test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/okteto/okteto/integration"
	"github.com/okteto/okteto/integration/commands"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	oktetoManifestWithPassingTest = `
test:
  unit:
    context: .
    image: alpine
    commands:
      - echo "OK"

deploy:
  - echo "deploying"
`

	oktetoManifestWithTestUsers = `
test:
  default-image:
    user: 1000
    commands:
      - test "$(id -u)" = 1000 && touch file

  user-of-the-image:
    image: grafana/k6
    commands:
      - test "$(id -un)" = k6 && touch file

  root:
    image: grafana/k6
    user: root
    commands:
      - test "$(id -u)" = 0 && touch file
`

	oktetoManifestWithPassingTestAndArtifacts = `
test:
  unit:
    context: .
    image: alpine
    commands:
      - echo "OK" > coverage.txt
      - mkdir -p reports && echo "OK" > reports/additional-coverage.txt
    artifacts:
      - coverage.txt
      - reports

deploy:
  - echo "deploying"
`

	oktetoManifestWithFailingTestAndArtifacts = `
test:
  unit:
    context: .
    image: alpine
    commands:
      - echo "NOT-OK" > coverage.txt
      - exit 1
    artifacts:
      - coverage.txt

deploy:
  - echo "deploying"
`
	oktetoManifestWithSeveralPassingTest = `
test:
  unit:
    context: .
    image: alpine
    commands:
      - echo "OK unit"
  integration:
    context: .
    image: alpine
    commands:
      - echo "OK integration"
  e2e:
    context: .
    image: alpine
    commands:
      - echo "OK e2e"
`
)

var (
	token = ""
)

func TestMain(m *testing.M) {
	token = integration.GetToken()

	exitCode := m.Run()
	commands.DeleteLeftovers()
	os.Exit(exitCode)
}

// TestOktetoTestsWithPassingTests validates the simplest happy path of okteto test
func TestOktetoTestsWithPassingTests(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()

	oktetoManifestPath := filepath.Join(dir, "okteto.yml")
	assert.NoError(t, os.WriteFile(oktetoManifestPath, []byte(oktetoManifestWithPassingTest), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))
	require.NoError(t, commands.RunOktetoKubeconfig(oktetoPath, &commands.KubeconfigOpts{
		OktetoHome: dir,
	}))

	testOptions := &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
	}
	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, testOptions)
	require.NoError(t, err)
	assert.Contains(t, out, "Test container 'unit' passed")

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}

// TestOktetoTestsWithArtifactsAndPassingTests validates the happy path of okteto test with the export of artifacts
func TestOktetoTestsWithArtifactsAndPassingTests(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()

	oktetoManifestPath := filepath.Join(dir, "okteto.yml")
	assert.NoError(t, os.WriteFile(oktetoManifestPath, []byte(oktetoManifestWithPassingTestAndArtifacts), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))
	require.NoError(t, commands.RunOktetoKubeconfig(oktetoPath, &commands.KubeconfigOpts{
		OktetoHome: dir,
	}))

	testOptions := &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
	}
	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, testOptions)
	require.NoError(t, err)
	assert.Contains(t, out, "Test container 'unit' passed")
	coveragePath := filepath.Join(dir, "coverage.txt")
	coverage, err := os.ReadFile(coveragePath)
	require.NoError(t, err)
	assert.Equal(t, "OK\n", string(coverage))

	// check that 'reports' exists and is a directory
	reportsDirPath := filepath.Join(dir, "reports")
	reportsDir, err := os.Open(reportsDirPath)
	assert.NoError(t, err)
	defer func() {
		if err := reportsDir.Close(); err != nil {
			oktetoLog.Debugf("Error closing directory %s: %s", reportsDirPath, err)
		}
	}()

	reportsInfo, err := reportsDir.Stat()
	require.NoError(t, err)
	assert.True(t, reportsInfo.IsDir())

	// check that additional-coverage.txt exists and has the expected content
	additionalCoveragePath := filepath.Join(reportsDirPath, "additional-coverage.txt")
	additionalCoverage, err := os.ReadFile(additionalCoveragePath)
	require.NoError(t, err)
	assert.Equal(t, "OK\n", string(additionalCoverage))

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}

// TestOktetoTestsWithFailingTestsAndArtifacts validates the scenario where tests fail but we are able to export artifacts anyway
func TestOktetoTestsWithFailingTestsAndArtifacts(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()

	oktetoManifestPath := filepath.Join(dir, "okteto.yml")
	assert.NoError(t, os.WriteFile(oktetoManifestPath, []byte(oktetoManifestWithFailingTestAndArtifacts), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))
	require.NoError(t, commands.RunOktetoKubeconfig(oktetoPath, &commands.KubeconfigOpts{
		OktetoHome: dir,
	}))

	testOptions := &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
	}
	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, testOptions)
	require.Error(t, err)
	assert.Contains(t, out, "Test container 'unit' failed")
	coveragePath := filepath.Join(dir, "coverage.txt")
	coverage, err := os.ReadFile(coveragePath)
	require.NoError(t, err)
	assert.Equal(t, "NOT-OK\n", string(coverage))

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}

// TestOktetoTestsWithAnotherUser validates the simplest happy path of okteto test
func TestOktetoTestsWithAnotherUser(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()

	oktetoManifestPath := filepath.Join(dir, "okteto.yml")
	assert.NoError(t, os.WriteFile(oktetoManifestPath, []byte(oktetoManifestWithPassingTest), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))
	require.NoError(t, commands.RunOktetoKubeconfig(oktetoPath, &commands.KubeconfigOpts{
		OktetoHome: dir,
	}))

	testOptions := &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
	}
	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, testOptions)
	require.NoError(t, err)
	assert.Contains(t, out, "Test container 'unit' passed")

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}

// TestOktetoTestsRunAsTheirUser validates that the commands run as the user of the image, or as the one the test sets,
// and that this user can write to the source code
func TestOktetoTestsRunAsTheirUser(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "okteto.yml"), []byte(oktetoManifestWithTestUsers), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))

	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
	})
	require.NoError(t, err)
	require.Contains(t, out, "Test container 'default-image' passed")
	require.Contains(t, out, "Test container 'user-of-the-image' passed")
	require.Contains(t, out, "Test container 'root' passed")

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}

// TestOktetoTestsRunningSubsetOfTests validates the simplest happy path of okteto test running a subset of tests defined in the manifest
func TestOktetoTestsRunningSubsetOfTests(t *testing.T) {
	integration.SkipIfNotOktetoCluster(t)
	t.Parallel()
	oktetoPath, err := integration.GetOktetoPath()
	require.NoError(t, err)

	dir := t.TempDir()

	oktetoManifestPath := filepath.Join(dir, "okteto.yml")
	assert.NoError(t, os.WriteFile(oktetoManifestPath, []byte(oktetoManifestWithSeveralPassingTest), 0600))

	testNamespace := integration.GetTestNamespace(t.Name())
	namespaceOpts := &commands.NamespaceOptions{
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
	}
	require.NoError(t, commands.RunOktetoCreateNamespace(oktetoPath, namespaceOpts))
	require.NoError(t, commands.RunOktetoKubeconfig(oktetoPath, &commands.KubeconfigOpts{
		OktetoHome: dir,
	}))

	testOptions := &commands.TestOptions{
		Workdir:    dir,
		Namespace:  testNamespace,
		OktetoHome: dir,
		Token:      token,
		NoCache:    true,
		TestNames:  []string{"unit", "e2e"},
	}
	out, err := commands.RunOktetoTestAndGetOutput(oktetoPath, testOptions)
	require.NoError(t, err)
	assert.Contains(t, out, "Test container 'unit' passed")
	assert.Contains(t, out, "Test container 'e2e' passed")
	assert.NotContains(t, out, "Test container 'integration' passed")

	require.NoError(t, commands.RunOktetoDeleteNamespace(oktetoPath, namespaceOpts))
}
