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
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/okteto/okteto/pkg/build/buildkit"
	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/deployable"
	"github.com/okteto/okteto/pkg/env"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/filesystem"
	"github.com/okteto/okteto/pkg/ignore"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/remote"
	"github.com/spf13/afero"
)

const (
	templateName           = "dockerfile"
	dockerfileTemporalName = "Dockerfile.deploy"
)

// remoteRunner is the interface to run the deploy command remotely. The implementation is using
// an image builder like BuildKit
type remoteRunner interface {
	Run(ctx context.Context, params *remote.Params) error
}

type environGetter func() []string

type buildEnvVarsGetter func() map[string]string

type dependencyEnvVarsGetter func(environGetter environGetter) map[string]string

type remoteDeployer struct {
	getBuildEnvVars buildEnvVarsGetter
	runner          remoteRunner

	// ioCtrl is the controller for the output of the Build logs
	ioCtrl *io.Controller

	getDependencyEnvVars dependencyEnvVarsGetter
	workdirCtrl          filesystem.WorkingDirectoryInterface
}

// newRemoteDeployer creates the remote deployer
func newRemoteDeployer(buildVarsGetter buildEnvVarsGetter, ioCtrl *io.Controller, getDependencyEnvVars dependencyEnvVarsGetter, conn buildCmd.BuildkitConnector) *remoteDeployer {
	fs := afero.NewOsFs()
	builder := buildCmd.NewOktetoBuilder(
		&okteto.ContextStateless{
			Store: okteto.GetContextStore(),
		},
		fs,
		ioCtrl,
		conn,
	)
	runner := remote.NewRunner(ioCtrl, builder)
	return &remoteDeployer{
		getBuildEnvVars:      buildVarsGetter,
		runner:               runner,
		ioCtrl:               ioCtrl,
		getDependencyEnvVars: getDependencyEnvVars,
		workdirCtrl:          filesystem.NewOsWorkingDirectoryCtrl(),
	}
}

func (rd *remoteDeployer) Deploy(ctx context.Context, deployOptions *Options) error {

	baseImage := ""
	if deployOptions.Manifest != nil && deployOptions.Manifest.Deploy != nil && deployOptions.Manifest.Deploy.Image != "" {
		baseImage = deployOptions.Manifest.Deploy.Image
	}

	dep := deployable.Entity{
		Divert:         deployOptions.Manifest.Deploy.Divert,
		Commands:       deployOptions.Manifest.Deploy.Commands,
		External:       deployOptions.Manifest.External,
		DivertDisabled: deployOptions.NoDivert,
	}
	if dep.IsEmpty() {
		rd.ioCtrl.Logger().Info("no deployable entities found in the manifest, skipping remote deploy")
		return nil
	}

	commandsFlags, err := GetCommandFlags(deployOptions.Name, deployOptions.Variables)
	if err != nil {
		return err
	}
	commandsFlags = append(commandsFlags, deployOptions.catalogSecretVariablesToForward.RemoteRunFlags()...)

	workdirCtrl := rd.workdirCtrl
	if workdirCtrl == nil {
		workdirCtrl = filesystem.NewOsWorkingDirectoryCtrl()
	}

	cwd, err := workdirCtrl.Get()
	if err != nil {
		return fmt.Errorf("failed to resolve working directory for remote deploy: %w", err)
	}

	ctxPath := cwd
	if deployOptions.Manifest.Deploy != nil {
		ctxPath = path.Clean(path.Join(cwd, deployOptions.Manifest.Deploy.Context))
	}

	ig := ignore.NewOktetoIgnorer(path.Join(ctxPath, model.IgnoreFilename))

	rules, err := ig.Rules(ignore.RootSection, "deploy")
	if err != nil {
		return fmt.Errorf("failed to create ignore rules for remote deploy: %w", err)
	}

	runParams := remote.Params{
		// This is the base image provided by the deploy operation. If it is empty, the runner is the one in charge of
		// providing the default one
		BaseImage:           baseImage,
		ManifestPathFlag:    deployOptions.ManifestPathFlag,
		TemplateName:        templateName,
		CommandFlags:        commandsFlags,
		BuildEnvVars:        rd.getBuildEnvVars(),
		DependenciesEnvVars: rd.getDependencyEnvVars(os.Environ),
		OktetoCommandSpecificEnvVars: map[string]string{
			constants.OktetoIsPreviewEnvVar: os.Getenv(constants.OktetoIsPreviewEnvVar),
			// Forward the backend-injected attribution vars so the nested okteto deploy inside the
			// runner reports the same trigger_source/deploy_type/workflow correlation in analytics.
			constants.OktetoOriginEnvVar:           os.Getenv(constants.OktetoOriginEnvVar),
			constants.OktetoDeployTypeEnvVar:       os.Getenv(constants.OktetoDeployTypeEnvVar),
			constants.OktetoWorkflowIDEnvVar:       os.Getenv(constants.OktetoWorkflowIDEnvVar),
			constants.OktetoParentWorkflowIDEnvVar: os.Getenv(constants.OktetoParentWorkflowIDEnvVar),
		},
		DockerfileName:              dockerfileTemporalName,
		Deployable:                  dep,
		Manifest:                    deployOptions.Manifest,
		Command:                     remote.DeployCommand,
		IgnoreRules:                 rules,
		UseOktetoDeployIgnoreFile:   true,
		ContextAbsolutePathOverride: ctxPath,
		Secrets:                     deployOptions.catalogSecretVariablesToForward.RemoteRunSecrets(),
		GitCredentialsEndpoint:      deployOptions.GitCredentialsEndpoint,
	}
	for k, v := range deployable.GetGatewayEnvironment() {
		runParams.OktetoCommandSpecificEnvVars[k] = v
	}

	if err := rd.runner.Run(ctx, &runParams); err != nil {
		var cmdErr buildkit.CommandErr
		if errors.As(err, &cmdErr) {
			oktetoLog.SetStage(cmdErr.Stage)
			oktetoLog.AddToBuffer(oktetoLog.ErrorLevel, "error deploying application: %s", cmdErr.Err.Error())
			return fmt.Errorf("error deploying application: %w", cmdErr.Err)
		}
		oktetoLog.SetStage("remote deploy")
		var userErr oktetoErrors.UserError
		if errors.As(err, &userErr) {
			oktetoLog.AddToBuffer(oktetoLog.ErrorLevel, "error deploying application: %s", userErr.Error())
			userErr.E = fmt.Errorf("error deploying application: %w", userErr.E)
			return userErr
		}
		return fmt.Errorf("error deploying application: %w", err)
	}

	return nil
}

// GetCommandFlags returns the remote-run flags with the name and the variables, quoted for the shell
func GetCommandFlags(name string, vars []string) ([]string, error) {
	varFlags, err := GetVarFlags(vars)
	if err != nil {
		return nil, err
	}
	return append([]string{remote.CommandFlag("name", name)}, varFlags...), nil
}

// GetVarFlags returns the remote-run flags with the variables, quoted for the shell
func GetVarFlags(vars []string) ([]string, error) {
	if len(vars) == 0 {
		return nil, nil
	}
	variables, err := env.Parse(vars)
	if err != nil {
		return nil, err
	}
	var varFlags []string
	for _, v := range variables {
		varFlags = append(varFlags, remote.CommandFlag("var", v.Name+"="+v.Value))
	}
	return []string{strings.Join(varFlags, " ")}, nil
}

func (*remoteDeployer) CleanUp(_ context.Context, _ error) {
	// Do nothing
}
