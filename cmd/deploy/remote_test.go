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

package deploy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/okteto/okteto/pkg/build/buildkit"
	"github.com/okteto/okteto/pkg/catalog"
	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	"github.com/okteto/okteto/pkg/deployable"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/externalresource"
	fakefs "github.com/okteto/okteto/pkg/filesystem/fake"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/remote"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type fakeRemoteRunner struct {
	mock.Mock
}

func (f *fakeRemoteRunner) Run(ctx context.Context, params *remote.Params) error {
	args := f.Called(ctx, params)
	return args.Error(0)
}

func TestGetCommandFlags(t *testing.T) {
	type config struct {
		opts *Options
	}
	var tests = []struct {
		name      string
		config    config
		expected  []string
		expectErr bool
	}{
		{
			name: "no extra options",
			config: config{
				opts: &Options{
					Timeout: 2 * time.Minute,
					Name:    "test",
				},
			},
			expected: []string{"--name test"},
		},
		{
			name: "name set",
			config: config{
				opts: &Options{
					Name:    "test",
					Timeout: 5 * time.Minute,
				},
			},
			expected: []string{"--name test"},
		},
		{
			name: "name multiple words",
			config: config{
				opts: &Options{
					Name:    "this is a test",
					Timeout: 5 * time.Minute,
				},
			},
			expected: []string{"--name 'this is a test'"},
		},
		{
			name: "namespace is not set",
			config: config{
				opts: &Options{
					Name:      "test",
					Namespace: "test",
					Timeout:   5 * time.Minute,
				},
			},
			expected: []string{"--name test"},
		},
		{
			name: "manifest path is not set",
			config: config{
				opts: &Options{
					Name:             "test",
					ManifestPathFlag: "/hello/this/is/a/test",
					ManifestPath:     "/hello/this/is/a/test",
					Timeout:          5 * time.Minute,
				},
			},
			expected: []string{"--name test"},
		},
		{
			name: "variables set",
			config: config{
				opts: &Options{
					Name: "test",
					Variables: []string{
						"a=b",
						"c=d",
					},
					Timeout: 5 * time.Minute,
				},
			},
			expected: []string{"--name test", "--var a=b --var c=d"},
		},
		{
			name: "wait is not set",
			config: config{
				opts: &Options{
					Name:    "test",
					Wait:    true,
					Timeout: 5 * time.Minute,
				},
			},
			expected: []string{"--name test"},
		},
		{
			name: "multiword var value",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"test=multi word value"},
				},
			},
			expected: []string{"--name test", "--var 'test=multi word value'"},
		},
		{
			name: "name with command substitution",
			config: config{
				opts: &Options{
					Name: "$(echo x)",
				},
			},
			expected: []string{"--name '$(echo x)'"},
		},
		{
			name: "var value with command substitution",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"A=$(echo x)"},
				},
			},
			expected: []string{"--name test", "--var 'A=$(echo x)'"},
		},
		{
			name: "var value with a newline",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"A=multi\nline"},
				},
			},
			expected: []string{"--name test", `--var 'A=multi\nline'`},
		},
		{
			name: "var name with command substitution",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"$(echo x)=y"},
				},
			},
			expected: []string{"--name test", "--var '$(echo x)=y'"},
		},
		{
			name: "empty var value",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"A="},
				},
			},
			expected: []string{"--name test", "--var A="},
		},
		{
			name: "wrong multiword var value",
			config: config{
				opts: &Options{
					Name:      "test",
					Variables: []string{"test -> multi word value"},
				},
			},
			expected:  nil,
			expectErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			flags, err := GetCommandFlags(tt.config.opts.Name, tt.config.opts.Variables)
			if tt.expectErr {
				require.Error(t, err)
			}
			assert.Equal(t, tt.expected, flags)
		})
	}
}

func TestGetVarFlagsLeavesOutTheName(t *testing.T) {
	flags, err := GetVarFlags([]string{"A=multi word value", "B=1"})

	require.NoError(t, err)
	assert.Equal(t, []string{"--var 'A=multi word value' --var B=1"}, flags)
}

func Test_newRemoteDeployer(t *testing.T) {
	getBuildEnvVars := func() map[string]string { return nil }
	getDependencyEnvVars := func(_ environGetter) map[string]string { return nil }
	ioCtrl := io.NewIOController()
	okCtx := &okteto.ContextStateless{
		Store: okteto.GetContextStore(),
	}
	conn := buildCmd.GetBuildkitConnector(okCtx, ioCtrl, &fakeTracker{})
	got := newRemoteDeployer(getBuildEnvVars, ioCtrl, getDependencyEnvVars, conn)
	require.IsType(t, &remoteDeployer{}, got)
	require.NotNil(t, got.getBuildEnvVars)
}

func TestDeployRemoteWithCtx(t *testing.T) {
	originalStore := okteto.CurrentStore
	defer func() { okteto.CurrentStore = originalStore }()

	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts: map[string]*okteto.Context{
			"test": {
				Gateway: &okteto.GatewayMetadata{
					Name:      "dev-gateway",
					Namespace: "gateway-ns",
				},
			},
		},
	}

	workdirCtrl := fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest")
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Context: "../..",
			Image:   "test-image",
			Divert: &model.DivertDeploy{
				Namespace: "test-divert",
				Driver:    "divert-driver",
			},
			Commands: []model.DeployCommand{
				{
					Name:    "command 1",
					Command: "test-command",
				},
			},
		},
		External: map[string]*externalresource.ExternalResource{
			"test": {
				Icon: "database",
			},
		},
	}

	expectedParams := &remote.Params{
		BaseImage:           manifest.Deploy.Image,
		ManifestPathFlag:    "/path/to/manifest/okteto.yml",
		TemplateName:        templateName,
		CommandFlags:        []string{"--name test"},
		BuildEnvVars:        map[string]string{"BUILD_VAR_1": "value"},
		DependenciesEnvVars: map[string]string{"DEP_VAR_1": "value"},
		DockerfileName:      dockerfileTemporalName,
		Deployable: deployable.Entity{
			Divert:   manifest.Deploy.Divert,
			Commands: manifest.Deploy.Commands,
			External: manifest.External,
		},
		OktetoCommandSpecificEnvVars: map[string]string{
			"OKTETO_IS_PREVIEW_ENVIRONMENT": "",
			"OKTETO_ORIGIN":                 "",
			"OKTETO_DEPLOY_TYPE":            "",
			"OKTETO_WORKFLOW_ID":            "",
			"OKTETO_PARENT_WORKFLOW_ID":     "",
			"OKTETO_DEV_GATEWAY_NAME":       "dev-gateway",
			"OKTETO_DEV_GATEWAY_NAMESPACE":  "gateway-ns",
		},
		Manifest:                    manifest,
		Command:                     remote.DeployCommand,
		UseOktetoDeployIgnoreFile:   true,
		ContextAbsolutePathOverride: "/path",
	}
	runner := &fakeRemoteRunner{}
	runner.On("Run", mock.Anything, expectedParams).Return(nil)
	rd := &remoteDeployer{
		runner:      runner,
		workdirCtrl: workdirCtrl,
		getBuildEnvVars: func() map[string]string {
			return map[string]string{"BUILD_VAR_1": "value"}
		},
		getDependencyEnvVars: func(environGetter) map[string]string {
			return map[string]string{"DEP_VAR_1": "value"}
		},
	}
	opts := &Options{
		Name:             "test",
		Manifest:         manifest,
		ManifestPathFlag: "/path/to/manifest/okteto.yml",
	}
	err := rd.Deploy(context.Background(), opts)
	require.NoError(t, err)
	runner.AssertExpectations(t)
}

func TestDeployRemoteEmptyDeployableEntity(t *testing.T) {
	workdirCtrl := fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest")
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Image:          "test-image",
			ComposeSection: &model.ComposeSectionInfo{},
		},
	}

	runner := &fakeRemoteRunner{}
	rd := &remoteDeployer{
		runner:      runner,
		workdirCtrl: workdirCtrl,
		getBuildEnvVars: func() map[string]string {
			return map[string]string{"BUILD_VAR_1": "value"}
		},
		getDependencyEnvVars: func(environGetter) map[string]string {
			return map[string]string{"DEP_VAR_1": "value"}
		},
		ioCtrl: io.NewIOController(),
	}
	opts := &Options{
		Name:             "test",
		Manifest:         manifest,
		ManifestPathFlag: "/path/to/manifest/okteto.yml",
	}
	err := rd.Deploy(context.Background(), opts)
	require.NoError(t, err)
}

func TestDeployRemote(t *testing.T) {
	workdirCtrl := fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest")
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Image: "test-image",
			Divert: &model.DivertDeploy{
				Namespace: "test-divert",
				Driver:    "divert-driver",
			},
			Commands: []model.DeployCommand{
				{
					Name:    "command 1",
					Command: "test-command",
				},
			},
		},
		External: map[string]*externalresource.ExternalResource{
			"test": {
				Icon: "database",
			},
		},
	}

	expectedParams := &remote.Params{
		BaseImage:           manifest.Deploy.Image,
		ManifestPathFlag:    "/path/to/manifest/okteto.yml",
		TemplateName:        templateName,
		CommandFlags:        []string{"--name test"},
		BuildEnvVars:        map[string]string{"BUILD_VAR_1": "value"},
		DependenciesEnvVars: map[string]string{"DEP_VAR_1": "value"},
		DockerfileName:      dockerfileTemporalName,
		Deployable: deployable.Entity{
			Divert:   manifest.Deploy.Divert,
			Commands: manifest.Deploy.Commands,
			External: manifest.External,
		},
		OktetoCommandSpecificEnvVars: map[string]string{
			"OKTETO_IS_PREVIEW_ENVIRONMENT": "",
			"OKTETO_ORIGIN":                 "",
			"OKTETO_DEPLOY_TYPE":            "",
			"OKTETO_WORKFLOW_ID":            "",
			"OKTETO_PARENT_WORKFLOW_ID":     "",
		},
		Manifest:                    manifest,
		Command:                     remote.DeployCommand,
		UseOktetoDeployIgnoreFile:   true,
		ContextAbsolutePathOverride: "/path/to/manifest",
	}
	runner := &fakeRemoteRunner{}
	runner.On("Run", mock.Anything, expectedParams).Return(nil)
	rd := &remoteDeployer{
		runner:      runner,
		workdirCtrl: workdirCtrl,
		getBuildEnvVars: func() map[string]string {
			return map[string]string{"BUILD_VAR_1": "value"}
		},
		getDependencyEnvVars: func(environGetter) map[string]string {
			return map[string]string{"DEP_VAR_1": "value"}
		},
	}
	opts := &Options{
		Name:             "test",
		Manifest:         manifest,
		ManifestPathFlag: "/path/to/manifest/okteto.yml",
	}
	err := rd.Deploy(context.Background(), opts)
	require.NoError(t, err)
	runner.AssertExpectations(t)
}

func TestDeployRemoteWithError(t *testing.T) {
	workdirCtrl := fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest")
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Image: "test-image",
			Divert: &model.DivertDeploy{
				Namespace: "test-divert",
				Driver:    "divert-driver",
			},
			Commands: []model.DeployCommand{
				{
					Name:    "command 1",
					Command: "test-command",
				},
			},
		},
		External: map[string]*externalresource.ExternalResource{
			"test": {
				Icon: "database",
			},
		},
	}

	expectedParams := &remote.Params{
		BaseImage:           manifest.Deploy.Image,
		ManifestPathFlag:    "/path/to/manifest/okteto.yml",
		TemplateName:        templateName,
		CommandFlags:        []string{"--name test"},
		BuildEnvVars:        map[string]string{"BUILD_VAR_1": "value"},
		DependenciesEnvVars: map[string]string{"DEP_VAR_1": "value"},
		DockerfileName:      dockerfileTemporalName,
		Deployable: deployable.Entity{
			Divert:   manifest.Deploy.Divert,
			Commands: manifest.Deploy.Commands,
			External: manifest.External,
		},
		OktetoCommandSpecificEnvVars: map[string]string{
			"OKTETO_IS_PREVIEW_ENVIRONMENT": "",
			"OKTETO_ORIGIN":                 "",
			"OKTETO_DEPLOY_TYPE":            "",
			"OKTETO_WORKFLOW_ID":            "",
			"OKTETO_PARENT_WORKFLOW_ID":     "",
		},
		Manifest:                    manifest,
		Command:                     remote.DeployCommand,
		UseOktetoDeployIgnoreFile:   true,
		ContextAbsolutePathOverride: "/path/to/manifest",
	}

	tests := []struct {
		err           error
		expectedCheck func(err error) bool
		name          string
	}{
		{
			name: "WithOktetoCommandErr",
			err: buildkit.CommandErr{
				Stage: "test",
				Err:   assert.AnError,
			},
			expectedCheck: func(err error) bool {
				return errors.Is(err, assert.AnError)
			},
		},
		{
			name: "WithUserError",
			err: oktetoErrors.UserError{
				E: assert.AnError,
			},
			expectedCheck: func(err error) bool {
				return errors.As(err, &oktetoErrors.UserError{})
			},
		},
		{
			name: "WithOtherError",
			err:  assert.AnError,
			expectedCheck: func(err error) bool {
				return errors.Is(err, assert.AnError)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &fakeRemoteRunner{}
			runner.On("Run", mock.Anything, expectedParams).Return(tt.err)
			rd := &remoteDeployer{
				workdirCtrl: workdirCtrl,
				runner:      runner,
				getBuildEnvVars: func() map[string]string {
					return map[string]string{"BUILD_VAR_1": "value"}
				},
				getDependencyEnvVars: func(environGetter) map[string]string {
					return map[string]string{"DEP_VAR_1": "value"}
				},
			}
			opts := &Options{
				Name:             "test",
				Manifest:         manifest,
				ManifestPathFlag: "/path/to/manifest/okteto.yml",
			}
			err := rd.Deploy(context.Background(), opts)
			require.True(t, tt.expectedCheck(err))
			runner.AssertExpectations(t)
		})
	}
}

func TestDeployRemoteForwardsTheCatalogSecretVariablesToRemoteRun(t *testing.T) {
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Commands: []model.DeployCommand{{Name: "command 1", Command: "test-command"}},
		},
	}
	var params *remote.Params
	runner := &fakeRemoteRunner{}
	runner.On("Run", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		params = args.Get(1).(*remote.Params)
	}).Return(nil)
	rd := &remoteDeployer{
		runner:               runner,
		workdirCtrl:          fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest"),
		getBuildEnvVars:      func() map[string]string { return nil },
		getDependencyEnvVars: func(environGetter) map[string]string { return nil },
	}
	opts := &Options{
		Name:     "test",
		Manifest: manifest,
		// a stored variable with the same name travels as a --var, which remote-run doesn't read the action from
		Variables:                       []string{"OKTETO_ACTION_NAME=stored-action"},
		catalogSecretVariablesToForward: testCatalogSecretVariables,
	}

	err := rd.Deploy(context.Background(), opts)

	require.NoError(t, err)
	expected := []string{
		`--name test`,
		`--var OKTETO_ACTION_NAME=stored-action`,
		`--catalog-action action-name`,
		`--catalog-secret-variables-endpoint https://okteto.example/internal/catalog/secret-variables`,
	}
	require.Equal(t, expected, params.CommandFlags)
	require.Equal(t, []remote.FileSecret{{ID: catalog.SecretVariablesTokenSecretID, Path: "/run/secrets/catalog-secret-variables/token"}}, params.Secrets)
}

func TestDeployRemoteForwardsTheGitCredentialsEndpointToRemoteRun(t *testing.T) {
	manifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Commands: []model.DeployCommand{{Name: "command 1", Command: "test-command"}},
		},
	}
	var params *remote.Params
	runner := &fakeRemoteRunner{}
	runner.On("Run", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
		params = args.Get(1).(*remote.Params)
	}).Return(nil)
	rd := &remoteDeployer{
		runner:               runner,
		workdirCtrl:          fakefs.NewFakeWorkingDirectoryCtrl("/path/to/manifest"),
		getBuildEnvVars:      func() map[string]string { return nil },
		getDependencyEnvVars: func(environGetter) map[string]string { return nil },
	}
	opts := &Options{
		Name:                   "test",
		Manifest:               manifest,
		GitCredentialsEndpoint: "https://okteto-internal-api.okteto.example:8443/internal/git/credentials",
	}

	err := rd.Deploy(context.Background(), opts)

	require.NoError(t, err)
	require.Equal(t, "https://okteto-internal-api.okteto.example:8443/internal/git/credentials", params.GitCredentialsEndpoint)
}
