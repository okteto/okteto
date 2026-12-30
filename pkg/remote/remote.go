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

package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"

	"github.com/mitchellh/go-homedir"
	"github.com/okteto/okteto/pkg/build"
	buildCmd "github.com/okteto/okteto/pkg/cmd/build"
	"github.com/okteto/okteto/pkg/config"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/deployable"
	"github.com/okteto/okteto/pkg/env"
	"github.com/okteto/okteto/pkg/filesystem"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/types"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v2"
)

const (
	// TestCommand is the command to run tests remotely
	TestCommand = "test"
	// DeployCommand is the command to deploy a dev environment remotely
	DeployCommand = "deploy"
	// DestroyCommand is the command to destroy a dev environment remotely
	DestroyCommand         = "destroy"
	oktetoDockerignoreName = ".oktetodeployignore"

	// dockerfileTemplate runs deploy and destroy as root, and a test as the user of its image or the one it sets. The user
	// of an image isn't known here and USER can't go back to it, so what a test needs from root is done in setup, and
	// runner doesn't switch to root until the commands end.
	//   - WORKDIR gives a new folder to the user of the stage: that's how setup knows who the source code is for. It can't
	//     be /okteto/src, which an image can already have, as the default one does.
	//   - A user without a home folder it can write to gets /tmp.
	//   - remote-run replaces the helm binary when the cluster uses Helm 4, so the user needs to write to the binaries.
	//   - Only a failure of remote-run is ignored, because its output tells if the test fails.
	dockerfileTemplate = `
{{- $test := eq .Command "test" }}
{{- $home := "" }}{{ if $test }}{{ $home = "[ -w \"$HOME\" ] || export HOME=/tmp; " }}{{ end }}
FROM {{ .OktetoCLIImage }} as okteto-cli
{{ if $test }}
FROM {{ .UserRunnerImage }} as base
{{ if .User }}
USER {{ .User }}
{{ end }}
FROM base as setup

WORKDIR /okteto/setup
USER 0
ARG {{ .TlsCertBase64ArgName }}
RUN mkdir -p /etc/ssl/certs/
RUN echo "${{ .TlsCertBase64ArgName }}" | base64 -d > /etc/ssl/certs/okteto.crt
RUN --mount=type=bind,target=/okteto/context \
  mkdir src && \
  cp -a /okteto/context/. src/ && \
  chown -Rh "$(stat -c %u:%g .)" src

FROM base as runner

COPY --from=setup /etc/ssl/certs/okteto.crt /etc/ssl/certs/okteto.crt
COPY --from=setup /okteto/setup/ /okteto/
WORKDIR /okteto/src
{{ else }}
FROM {{ .UserRunnerImage }} as runner

USER 0
{{ end }}ENV PATH="${PATH}:/okteto/bin"
COPY {{ if $test }}--chmod=777 {{ end }}--from=okteto-cli /usr/local/bin/* /okteto/bin/


ENV {{ .RemoteDeployEnvVar }} true
ARG {{ .NamespaceArgName }}
ARG {{ .ContextArgName }}
ARG {{ .ActionNameArgName }}
ARG {{ .TlsCertBase64ArgName }}
ARG {{ .InternalServerName }}
ARG {{ .OktetoDeployable }}
ARG {{ .GitHubRepositoryArgName }}
ARG {{ .BuildKitHostArgName }}
ARG {{ .OktetoRegistryURLArgName }}
{{ if not $test }}RUN mkdir -p /etc/ssl/certs/
RUN echo "${{ .TlsCertBase64ArgName }}" | base64 -d > /etc/ssl/certs/okteto.crt

COPY . /okteto/src
WORKDIR /okteto/src
{{ end }}
{{range $key, $val := .OktetoBuildEnvVars }}
ENV {{$key}}={{$val}}
{{end}}
{{range $key, $val := .OktetoCommandSpecificEnvVars }}
ENV {{$key}}={{$val}}
{{end}}
{{range $key, $val := .OktetoDependencyEnvVars }}
ENV {{$key}}={{$val}}
{{end}}

ENV {{ .SSHAgentHostnameArgName }}="{{ .SSHAgentHostname }}"
ENV {{ .SSHAgentPortArgName }}="{{ .SSHAgentPort }}"
ENV {{ .InternalAPIIPArgName }}="{{ .InternalAPIIP }}"

ARG {{ .GitCommitArgName }}
ARG {{ .GitBranchArgName }}
ARG {{ .InvalidateCacheArgName }}

{{ if not $test }}RUN echo "${{ .InvalidateCacheArgName }}" > /etc/.oktetocachekey
{{ end }}RUN {{ $home }}/okteto/bin/okteto registrytoken install --force --log-output=json
{{ if .InstallGitCredentialHelper }}RUN {{ $home }}/okteto/bin/okteto git-credential install --system --log-output=plain{{ if $test }} || /okteto/bin/okteto git-credential install --global --log-output=plain{{ end }} || true
ARG {{ .GitCredentialsEndpointArgName }}{{ end }}

RUN \
  {{range .Caches }}--mount={{ cacheMount . }} {{end}}\
  --mount=type=secret,id=known_hosts{{ if $test }},mode=0444{{ end }} \
  --mount=type=secret,id={{ .SSHAgentSocketArgName }},env=SSH_AUTH_SOCK \
  --mount=type=secret,id={{ .TokenSecretID }},env={{ .TokenArgName }} \
  --mount=type=secret,id={{ .CommandFlagsSecretID }},env={{ .CommandFlagsSecretID }} \
{{- range .Secrets }}
  --mount=type=secret,id={{ .ID }} \
{{- end }}
  {{ $home }}mkdir -p $HOME/.ssh && echo "UserKnownHostsFile=/run/secrets/known_hosts $HOME/.ssh/known_hosts" >> $HOME/.ssh/config && \
  eval "set -- ${{ .CommandFlagsSecretID }}" && unset {{ .CommandFlagsSecretID }} && \
  {{ if $test }}{ {{ end }}/okteto/bin/okteto remote-run {{ .Command }} --log-output=json --server-name="${{ .InternalServerName }}"{{ if .TestName }} {{ commandFlag "name" .TestName }}{{ end }} "$@"{{ if $test }} || true; }{{ end }}

{{ if $test -}}
USER 0
RUN mkdir -p /okteto/artifacts
{{ end -}}
{{range $key, $artifact := .Artifacts }}
RUN if [ -e /okteto/src/{{$artifact.Path}} ]; then \
    mkdir -p $(dirname /okteto/artifacts/{{$artifact.Destination}}) && \
    cp -r /okteto/src/{{$artifact.Path}} /okteto/artifacts/{{$artifact.Destination}}; \
  fi
{{end}}

FROM scratch
{{ if $test -}}
COPY --from=runner /okteto/artifacts/ /
{{ else -}}
COPY --from=runner /etc/.oktetocachekey .oktetocachekey
{{ end }}
`
)

type OktetoClientProvider interface {
	Provide(opts ...okteto.Option) (types.OktetoInterface, error)
}

// Builder is the interface to run the build of the Dockerfile
// to execute remote commands like deploy and destroy
type Builder interface {
	Run(ctx context.Context, buildOptions *types.BuildOptions, ioCtrl *io.Controller) error
}

type socketNameGenerator func() string

// tokenSecretID and commandFlagsSecretID are the build secrets the remote-run RUN gets as env vars. BuildKit gets
// their values from memory, through the build options
const (
	tokenSecretID        = "OKTETO_REMOTE_RUN_TOKEN"
	commandFlagsSecretID = "OKTETO_REMOTE_RUN_FLAGS"
)

// cacheInvalidationKey returns the key that invalidates the cache of the remote-run RUN. The values the RUN gets as
// build secrets are part of it, so a run with other values doesn't reuse a cached one
func cacheInvalidationKey(key string, values ...string) string {
	h := sha256.New()
	h.Write([]byte(key))
	for _, v := range values {
		h.Write([]byte{0})
		h.Write([]byte(v))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// FileSecret is a file the remote-run RUN mounts as a build secret, at /run/secrets/<ID>. Only its ID reaches the
// Dockerfile. BuildKit reads the file when the RUN mounts it, so a file that changes during the build is read fresh
type FileSecret struct {
	ID   string
	Path string
}

// Runner struct in charge of creating the Dockerfile for remote execution
// of commands like deploy and destroy and running the build
type Runner struct {
	fs                   afero.Fs
	workingDirectoryCtrl filesystem.WorkingDirectoryInterface
	temporalCtrl         filesystem.TemporalDirectoryInterface
	builder              Builder
	oktetoClientProvider OktetoClientProvider
	ioCtrl               *io.Controller
	getEnviron           func() []string
	generateSocketName   socketNameGenerator
}

// Params struct to pass the necessary parameters to create the Dockerfile
type Params struct {
	BuildEnvVars                 map[string]string
	DependenciesEnvVars          map[string]string
	OktetoCommandSpecificEnvVars map[string]string
	Manifest                     *model.Manifest
	Command                      string
	// CacheInvalidationKey is the value used to invalidate the cache. Defaults
	// to a random value which essentially means no-cache. Setting this to a
	// static or known value will reuse the build cache
	CacheInvalidationKey string
	TemplateName         string
	DockerfileName       string
	BaseImage            string
	// ContextAbsolutePathOverride is the absolute path for the build context. Optional.
	// If this value is not defined it will default to the folder location of the
	// okteto manifest which is resolved through params.ManifestPathFlag
	ContextAbsolutePathOverride string
	ManifestPathFlag            string
	// SSHAgentHostname hostname of the ssh-agent service
	SSHAgentHostname string
	// SSHAgentPort port of the ssh-agent service
	SSHAgentPort string
	Deployable   deployable.Entity
	CommandFlags []string
	Caches       []model.TestCache
	Hosts        []model.Host
	// TestName is the name of the test container, passed to remote-run with --name
	TestName string
	// User is the user the commands of a test run as. When it's empty, they run as the user of the image
	User string
	// IgnoreRules are the ignoring rules added to this build execution.
	// Rules follow the .dockerignore syntax as defined in:
	// https://docs.docker.com/build/building/context/#syntax
	IgnoreRules []string
	// Artifacts are the files and/or folders to export from this build operation.
	// They are the paths INSIDE the build container relative to /okteto/src. They
	// will be exported to "{context_dir}/{artifact}"
	Artifacts []model.Artifact
	// UseOktetoDeployIgnoreFile if enabled loads the docker ignore file from an
	// .oktetodeployignore file. Disabled by default
	UseOktetoDeployIgnoreFile bool
	// InternalAPIIP is the internal IP of the Okteto API remote-run reaches its internal routes through, empty when the
	// installation doesn't publish a valid one
	InternalAPIIP string
	// InternalAPIHostname is the hostname the Git credential helper checks the certificate of the internal API against
	// for an endpoint with the internal IP of the Okteto API as its host: the one of the Okteto context
	InternalAPIHostname string
	// Secrets are the files the remote-run RUN mounts as build secrets
	Secrets []FileSecret

	// GitCredentialsEndpoint is the URL the Git credential helper gets the credentials from that Okteto sets on its
	// installer, read with GitCredentialsEndpointFromEnv. When it's empty, Run takes the one in the cluster metadata
	GitCredentialsEndpoint string
}

// dockerfileTemplateProperties internal struct with the information needed by the Dockerfile template
type dockerfileTemplateProperties struct {
	OktetoCLIImage               string
	UserRunnerImage              string
	RemoteDeployEnvVar           string
	OktetoBuildEnvVars           map[string]string
	OktetoDependencyEnvVars      map[string]string
	OktetoPrefixEnvVars          map[string]string
	OktetoCommandSpecificEnvVars map[string]string
	ContextArgName               string
	NamespaceArgName             string
	TokenArgName                 string
	TlsCertBase64ArgName         string
	InternalServerName           string
	ActionNameArgName            string
	GitCommitArgName             string
	GitBranchArgName             string
	InvalidateCacheArgName       string
	TokenSecretID                string
	CommandFlagsSecretID         string
	OktetoDeployable             string
	GitHubRepositoryArgName      string
	BuildKitHostArgName          string
	OktetoRegistryURLArgName     string
	Command                      string
	SSHAgentHostnameArgName      string
	SSHAgentHostname             string
	SSHAgentPortArgName          string
	SSHAgentPort                 string
	SSHAgentSocketArgName        string
	InternalAPIIPArgName         string
	InternalAPIIP                string
	Caches                       []model.TestCache
	TestName                     string
	User                         string
	Artifacts                    []model.Artifact
	Secrets                      []FileSecret
	// GitCredentialsEndpointArgName is the URL the Git credential helper gets the credentials from.
	// Git starts the helper from the commands that remote-run runs, so it reaches it as an env var
	GitCredentialsEndpointArgName string
	// InstallGitCredentialHelper is true when Okteto gives the helper its endpoint and what it needs to
	// reach it through the internal IP of the API, unless OKTETO_DISABLE_GIT_CREDENTIAL_HELPER turns it
	// off. Without them the helper gives nothing, but installing it would still change how Git looks up
	// github.com credentials
	InstallGitCredentialHelper bool
}

// NewRunner creates a new Runner for remote
func NewRunner(ioCtrl *io.Controller, builder Builder) *Runner {
	fs := afero.NewOsFs()
	return &Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewOsWorkingDirectoryCtrl(),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		ioCtrl:               ioCtrl,
		builder:              builder,
		oktetoClientProvider: okteto.NewOktetoClientProvider(),
		getEnviron:           os.Environ,
		generateSocketName:   generateRandomSocketNameString,
	}
}

// Run This function is the one in charge of creating the Dockerfile needed to run
// remote execution of commands like destroy and deploy and triggers the build
func (r *Runner) Run(ctx context.Context, params *Params) error {
	home, err := homedir.Dir()
	if err != nil {
		return err
	}

	sc, err := r.fetchClusterMetadata(ctx)
	if err != nil {
		return err
	}

	if params.BaseImage == "" {
		params.BaseImage = sc.PipelineRunnerImage
	}

	cwd, err := GetOriginalCWD(r.workingDirectoryCtrl, params.ManifestPathFlag)
	if err != nil {
		return err
	}

	tmpDir, err := r.temporalCtrl.Create()
	if err != nil {
		return err
	}

	params.SSHAgentHostname = sc.SSHAgentHostname
	params.SSHAgentPort = sc.SSHAgentPort
	params.GitCredentialsEndpoint = gitCredentialsEndpoint(params.GitCredentialsEndpoint, *sc)
	params.InternalAPIIP = internalAPIIP(*sc)
	params.InternalAPIHostname = okteto.InternalAPIHostname(okteto.GetContext().Name)

	dockerfile, err := r.createDockerfile(tmpDir, params)
	if err != nil {
		return err
	}

	defer func() {
		if err := r.fs.Remove(dockerfile); err != nil {
			oktetoLog.Infof("error removing dockerfile: %s", err)
		}
	}()

	var buildCtx string
	if params.ContextAbsolutePathOverride != "" {
		buildCtx = params.ContextAbsolutePathOverride
	} else {
		buildCtx = r.getContextPath(cwd, params.ManifestPathFlag)
	}

	buildInfo := &build.Info{
		Dockerfile: dockerfile,
		Context:    buildCtx,
	}

	// undo modification of CWD for Build command
	if err := r.workingDirectoryCtrl.Change(cwd); err != nil {
		return err
	}

	cacheKey := params.CacheInvalidationKey
	if cacheKey == "" {

		randomNumber, err := rand.Int(rand.Reader, big.NewInt(1000000))
		if err != nil {
			return err
		}
		cacheKey = strconv.Itoa(int(randomNumber.Int64()))
	}
	cacheKey = cacheInvalidationKey(cacheKey, okteto.GetContext().Token, strings.Join(params.CommandFlags, " "))

	b, err := yaml.Marshal(params.Deployable)
	if err != nil {
		return err
	}

	var outputMode string
	switch params.Command {
	case TestCommand:
		outputMode = buildCmd.TestOutputModeOnBuild
	case DeployCommand:
		outputMode = buildCmd.DeployOutputModeOnBuild
	case DestroyCommand:
		outputMode = buildCmd.DestroyOutputModeOnBuild
	default:
		outputMode = buildCmd.DeployOutputModeOnBuild
	}

	buildOptions := buildCmd.OptsFromBuildInfoForRemoteDeploy(buildInfo, &types.BuildOptions{OutputMode: outputMode})
	buildOptions.Manifest = params.Manifest
	buildOptions.BuildArgs = append(
		buildOptions.BuildArgs,
		fmt.Sprintf("%s=%s", model.OktetoContextEnvVar, okteto.GetContext().Name),
		fmt.Sprintf("%s=%s", model.OktetoNamespaceEnvVar, okteto.GetContext().Namespace),
		fmt.Sprintf("%s=%s", model.OktetoActionNameEnvVar, os.Getenv(model.OktetoActionNameEnvVar)),
		fmt.Sprintf("%s=%s", constants.OktetoGitCommitEnvVar, os.Getenv(constants.OktetoGitCommitEnvVar)),
		fmt.Sprintf("%s=%s", constants.OktetoGitBranchEnvVar, os.Getenv(constants.OktetoGitBranchEnvVar)),
		fmt.Sprintf("%s=%s", constants.OktetoTlsCertBase64EnvVar, base64.StdEncoding.EncodeToString(sc.Certificate)),
		fmt.Sprintf("%s=%s", constants.OktetoInvalidateCacheEnvVar, cacheKey),
		fmt.Sprintf("%s=%s", constants.OktetoDeployableEnvVar, base64.StdEncoding.EncodeToString(b)),
		fmt.Sprintf("%s=%s", model.GithubRepositoryEnvVar, os.Getenv(model.GithubRepositoryEnvVar)),
		fmt.Sprintf("%s=%s", model.OktetoRegistryURLEnvVar, os.Getenv(model.OktetoRegistryURLEnvVar)),
		fmt.Sprintf("%s=%s", model.OktetoBuildkitHostURLEnvVar, os.Getenv(model.OktetoBuildkitHostURLEnvVar)),
		fmt.Sprintf("%s=%s", constants.OktetoGitCredentialsEndpointEnvVar, params.GitCredentialsEndpoint),
	)

	buildOptions.BuildArgs = append(
		buildOptions.BuildArgs,
		fmt.Sprintf("%s=%s", constants.OktetoInternalServerNameEnvVar, sc.ServerName),
	)
	if sc.ServerName != "" {
		registryUrl := okteto.GetContext().Registry
		subdomain := strings.TrimPrefix(registryUrl, "registry.")
		ip, _, err := net.SplitHostPort(sc.ServerName)
		if err != nil {
			return fmt.Errorf("failed to parse server name network address: %w", err)
		}
		buildOptions.ExtraHosts = getExtraHosts(registryUrl, subdomain, ip, *sc)
	}

	if sc.SSHAgentHostname != "" {
		buildOptions.ExtraHosts = append(buildOptions.ExtraHosts, types.HostMap{Hostname: sc.SSHAgentHostname, IP: sc.SSHAgentInternalIP})

		// Set the envvar to be able to load the ssh-agent socket for a build secret
		os.Setenv(constants.OktetoSshAgentSocketEnvVar, r.generateSocketName())
		buildOptions.Secrets = append(buildOptions.Secrets, fmt.Sprintf("id=%s", constants.OktetoSshAgentSocketEnvVar))
	}

	buildOptions.ExtraHosts = addDefinedHosts(buildOptions.ExtraHosts, params.Hosts)

	buildOptions.InMemorySecrets = map[string][]byte{
		tokenSecretID:        []byte(okteto.GetContext().Token),
		commandFlagsSecretID: []byte(strings.Join(params.CommandFlags, " ")),
	}

	for _, s := range params.Secrets {
		buildOptions.RawSecrets = append(buildOptions.RawSecrets, fmt.Sprintf("id=%s,src=%s", s.ID, s.Path))
	}

	knownHostEnabled := false
	knownHostsContent := ""
	// Try to get known hosts from API first
	c, err := r.oktetoClientProvider.Provide()
	if err != nil {
		oktetoLog.Debugf("Failed to provide okteto client for known hosts: %s", err.Error())
	} else {
		knownHostsConfig, err := c.User().GetKnownHostsConfig(ctx)
		if err != nil {
			oktetoLog.Debugf("Failed to get known hosts from API: %s", err.Error())
		} else if knownHostsConfig.Enabled && knownHostsConfig.Content != "" {
			// Use known hosts from API when enabled and content is available
			oktetoLog.Debugf("using known hosts from API")
			tmpKnownHostsFile, err := r.fs.Create(filepath.Join(tmpDir, "known_hosts"))
			if err == nil {
				_, err = tmpKnownHostsFile.WriteString(knownHostsConfig.Content)
				tmpKnownHostsFile.Close()
				if err == nil {
					buildOptions.Secrets = append(buildOptions.Secrets, fmt.Sprintf("id=known_hosts,src=%s", tmpKnownHostsFile.Name()))
				} else {
					oktetoLog.Debugf("Failed to write API known hosts to temp file: %s", err.Error())
				}
			} else {
				oktetoLog.Debugf("Failed to create temp known hosts file: %s", err.Error())
			}
		} else if !knownHostsConfig.Enabled {
			oktetoLog.Debugf("known hosts from API is disabled, using local file")
		}

		knownHostEnabled = knownHostsConfig.Enabled
		knownHostsContent = knownHostsConfig.Content

		if knownHostsConfig.Enabled && knownHostsConfig.Content != "" {
			// Use known hosts from API when enabled and content is available
			oktetoLog.Debugf("using known hosts from API")
			tmpKnownHostsFile, err := r.fs.Create(filepath.Join(tmpDir, "known_hosts"))
			if err == nil {
				_, err = tmpKnownHostsFile.WriteString(knownHostsConfig.Content)
				tmpKnownHostsFile.Close()
				if err == nil {
					buildOptions.Secrets = append(buildOptions.Secrets, fmt.Sprintf("id=known_hosts,src=%s", tmpKnownHostsFile.Name()))
				} else {
					oktetoLog.Debugf("Failed to write API known hosts to temp file: %s", err.Error())
				}
			} else {
				oktetoLog.Debugf("Failed to create temp known hosts file: %s", err.Error())
			}
		} else if !knownHostsConfig.Enabled {
			oktetoLog.Debugf("known hosts from API is disabled, using local file")
		}
	}

	// Fallback to user's local known_hosts if known hosts from the API are disabled or unavailable
	if knownHostEnabled {
		tmpKnownHostsFile, err := r.fs.Create(filepath.Join(tmpDir, "known_hosts"))
		if err == nil {
			_, err = tmpKnownHostsFile.WriteString(knownHostsContent)
			tmpKnownHostsFile.Close()
			if err == nil {
				buildOptions.Secrets = append(buildOptions.Secrets, fmt.Sprintf("id=known_hosts,src=%s", tmpKnownHostsFile.Name()))
			} else {
				oktetoLog.Debugf("Failed to write API known hosts to temp file: %s", err.Error())
			}
		} else {
			oktetoLog.Debugf("Failed to create temp known hosts file: %s", err.Error())
		}
	} else {
		// TODO: check if ~/.ssh/config exists and has UserKnownHostsFile defined
		knownHostsPath := filepath.Join(home, ".ssh", "known_hosts")
		if _, err := os.Stat(knownHostsPath); err != nil {
			oktetoLog.Debugf("No known_hosts file. Error reading file: %s", err.Error())
		} else {
			oktetoLog.Debugf("reading known hosts from %s", knownHostsPath)
			buildOptions.Secrets = append(buildOptions.Secrets, fmt.Sprintf("id=known_hosts,src=%s", knownHostsPath))
		}
	}

	if len(params.Artifacts) > 0 {
		buildOptions.LocalOutputPath = buildCtx
	}
	r.ioCtrl.Logger().Infof("Executing remote with the following base image: %s", params.BaseImage)

	// we need to call Run() method using a remote builder. This Builder will have
	// the same behavior as the V1 builder but with a different output taking into
	// account that we must not confuse the user with build messages since this logic is
	// executed in the deploy, destroy and test commands.
	return r.builder.Run(ctx, buildOptions, r.ioCtrl)
}

// createDockerfile renders the template of the Dockerfile and creates the temporary file
func (r *Runner) createDockerfile(tmpDir string, params *Params) (string, error) {
	cwd, err := r.workingDirectoryCtrl.Get()
	if err != nil {
		return "", err
	}

	repo, root := testCacheRepository(params.Manifest.ManifestPath, cwd)
	testContext := params.ContextAbsolutePathOverride
	if testContext == "" {
		testContext = cwd
	}

	tmpl := template.
		Must(template.New(params.TemplateName).
			Funcs(template.FuncMap{
				"join":        strings.Join,
				"commandFlag": CommandFlag,
				"cacheMount": func(cache model.TestCache) string {
					id := cache.ID
					if id == "" {
						id = buildCmd.CacheMountID(repo, testCacheFolder(root, testContext, cache.Path))
					}
					return testCacheMount(cache, id)
				},
			}).
			Parse(dockerfileTemplate))

	dockerfileSyntax := dockerfileTemplateProperties{
		OktetoCLIImage:                config.NewImageConfig(r.ioCtrl).GetCliImage(),
		UserRunnerImage:               params.BaseImage,
		RemoteDeployEnvVar:            constants.OktetoDeployRemote,
		ContextArgName:                model.OktetoContextEnvVar,
		OktetoBuildEnvVars:            params.BuildEnvVars,
		NamespaceArgName:              model.OktetoNamespaceEnvVar,
		TlsCertBase64ArgName:          constants.OktetoTlsCertBase64EnvVar,
		InternalServerName:            constants.OktetoInternalServerNameEnvVar,
		TokenArgName:                  model.OktetoTokenEnvVar,
		ActionNameArgName:             model.OktetoActionNameEnvVar,
		GitCommitArgName:              constants.OktetoGitCommitEnvVar,
		GitBranchArgName:              constants.OktetoGitBranchEnvVar,
		InvalidateCacheArgName:        constants.OktetoInvalidateCacheEnvVar,
		TokenSecretID:                 tokenSecretID,
		CommandFlagsSecretID:          commandFlagsSecretID,
		OktetoDeployable:              constants.OktetoDeployableEnvVar,
		GitHubRepositoryArgName:       model.GithubRepositoryEnvVar,
		BuildKitHostArgName:           model.OktetoBuildkitHostURLEnvVar,
		OktetoRegistryURLArgName:      model.OktetoRegistryURLEnvVar,
		OktetoDependencyEnvVars:       params.DependenciesEnvVars,
		OktetoPrefixEnvVars:           getOktetoPrefixEnvVars(r.getEnviron()),
		OktetoCommandSpecificEnvVars:  params.OktetoCommandSpecificEnvVars,
		GitCredentialsEndpointArgName: constants.OktetoGitCredentialsEndpointEnvVar,
		InstallGitCredentialHelper:    shouldInstallGitCredentialHelper(params.GitCredentialsEndpoint, okteto.InternalAPI{Hostname: params.InternalAPIHostname, IP: params.InternalAPIIP}),
		Command:                       params.Command,
		Caches:                        params.Caches,
		TestName:                      params.TestName,
		User:                          params.User,
		Artifacts:                     params.Artifacts,
		SSHAgentHostname:              params.SSHAgentHostname,
		SSHAgentHostnameArgName:       constants.OktetoSshAgentHostnameEnvVar,
		SSHAgentPort:                  params.SSHAgentPort,
		SSHAgentPortArgName:           constants.OktetoSshAgentPortEnvVar,
		SSHAgentSocketArgName:         constants.OktetoSshAgentSocketEnvVar,
		Secrets:                       params.Secrets,
		InternalAPIIP:                 params.InternalAPIIP,
		InternalAPIIPArgName:          constants.OktetoInternalAPIIPEnvVar,
	}

	dockerfileSyntax.prepareEnvVars()

	dockerfile, err := r.fs.Create(filepath.Join(tmpDir, params.DockerfileName))
	if err != nil {
		return "", err
	}

	// if we do not create a .dockerignore (with or without content) used to create
	// the remote executor, we would use the one located in root (the one used to
	// build the services) so we would create a remote executor without certain files
	// necessary for the later deployment which would cause an error when deploying
	// remotely due to the lack of these files.
	if err := createDockerignoreFileWithFilesystem(cwd, tmpDir, params.IgnoreRules, params.UseOktetoDeployIgnoreFile, r.fs); err != nil {
		return "", err
	}

	if err := tmpl.Execute(dockerfile, dockerfileSyntax); err != nil {
		return "", err
	}
	return dockerfile.Name(), nil
}

// GitCredentialsEndpointFromEnv returns the URL the Git credential helper gets the credentials from that Okteto sets
// on its installer. Commands read it before they set the --var variables and load the context, which sets .env files
// and Okteto Variables as env vars, so none of them can replace it
func GitCredentialsEndpointFromEnv() string {
	return os.Getenv(constants.OktetoGitCredentialsEndpointEnvVar)
}

// gitCredentialsEndpoint returns the URL the Git credential helper gets the credentials from: the one
// Okteto sets on its installer, or else the one in the cluster metadata, for remote runs started from
// a laptop or CI. It's empty when the installation doesn't give GitHub credentials, as on older
// Okteto versions
func gitCredentialsEndpoint(installerEndpoint string, sc types.ClusterMetadata) string {
	if installerEndpoint != "" {
		return installerEndpoint
	}
	return sc.GitCredentialsEndpoint
}

// shouldInstallGitCredentialHelper returns true when the run has an https endpoint for the Git credential
// helper and api has what it needs to reach it through the internal IP of the API (the IP for an endpoint with
// the hostname, the hostname for one with the IP), and OKTETO_DISABLE_GIT_CREDENTIAL_HELPER doesn't turn it off.
// The helper only sends the token to that IP, so without them, it would only print an error on every GitHub
// request
func shouldInstallGitCredentialHelper(endpoint string, api okteto.InternalAPI) bool {
	return okteto.CheckInternalAPIEndpoint(endpoint, api) == nil && !env.LoadBoolean(constants.OktetoDisableGitCredentialHelperEnvVar)
}

func (r *Runner) getContextPath(cwd, manifestPath string) string {
	if manifestPath == "" {
		return cwd
	}

	path := manifestPath
	if !filepath.IsAbs(manifestPath) {
		path = filepath.Join(cwd, manifestPath)
	}
	fInfo, err := r.fs.Stat(path)
	if err != nil {
		oktetoLog.Infof("error getting file info: %s", err)
		return cwd

	}
	if fInfo.IsDir() {
		return path
	}

	possibleCtx := filepath.Dir(path)
	if strings.HasSuffix(possibleCtx, ".okteto") {
		return filepath.Dir(possibleCtx)
	}
	return possibleCtx
}

func (r *Runner) fetchClusterMetadata(ctx context.Context) (*types.ClusterMetadata, error) {
	c, err := r.oktetoClientProvider.Provide()
	if err != nil {
		return nil, fmt.Errorf("failed to provide okteto client for fetching cluster metadata: %w", err)
	}
	uc := c.User()

	metadata, err := uc.GetClusterMetadata(ctx, okteto.GetContext().Namespace)
	if err != nil {
		return nil, err
	}

	if metadata.Certificate == nil {
		metadata.Certificate, err = uc.GetClusterCertificate(ctx, okteto.GetContext().Name, okteto.GetContext().Namespace)
	}

	return &metadata, err
}

// createDockerignoreFileWithFilesystem creates a .dockerignore file in the tmpDir with the content of the
// .oktetodeployignore file in the cwd (when enabled) plus the given rules
func createDockerignoreFileWithFilesystem(cwd, tmpDir string, rules []string, useOktetoDeployIgnoreFile bool, fs afero.Fs) error {
	dockerignoreContent := []byte(``)

	if useOktetoDeployIgnoreFile {
		dockerignoreFilePath := filepath.Join(cwd, oktetoDockerignoreName)
		if _, err := fs.Stat(dockerignoreFilePath); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		} else {
			dockerignoreContent, err = afero.ReadFile(fs, dockerignoreFilePath)
			if err != nil {
				return err
			}
			oktetoLog.Warning("Ignoring files through %s is deprecated and will be removed in future versions. Please use .oktetoignore. More info here: https://www.okteto.com/docs/reference/remote-execution/#ignoring-files", oktetoDockerignoreName)
			dockerignoreContent = append(dockerignoreContent, []byte("\n")...)
		}
	}

	// write the content into the .dockerignore used for building the remote image
	filename := fmt.Sprintf("%s/%s", tmpDir, ".dockerignore")

	// append rules to the contents of the .oktetodeployignore rules
	for _, rule := range rules {
		dockerignoreContent = append(dockerignoreContent, []byte(rule)...)
		dockerignoreContent = append(dockerignoreContent, []byte("\n")...)
	}
	if len(dockerignoreContent) == 0 {
		dockerignoreContent = []byte("# Okteto docker ignore\n")
	}
	return afero.WriteFile(fs, filename, dockerignoreContent, 0600)
}

// getExtraHosts returns the extra hosts to be added to the build
func getExtraHosts(registryURL, subdomain, ip string, metadata types.ClusterMetadata) []types.HostMap {
	extraHosts := []types.HostMap{
		{Hostname: registryURL, IP: ip},
		{Hostname: fmt.Sprintf("kubernetes.%s", subdomain), IP: ip},
	}

	if metadata.BuildKitInternalIP != "" {
		extraHosts = append(extraHosts, types.HostMap{Hostname: fmt.Sprintf("buildkit.%s", subdomain), IP: metadata.BuildKitInternalIP})
	}

	if metadata.PublicDomain != "" {
		extraHosts = append(extraHosts, types.HostMap{Hostname: metadata.PublicDomain, IP: ip})
	}

	return extraHosts
}

// internalAPIIP returns the internal IP of the Okteto API that remote-run connects to for its internal routes, instead
// of resolving their hostname: the wildcard DNS record resolves it to the ingress, which doesn't serve them. It's empty
// when the installation doesn't publish a valid IP, and it's only passed when it parses as one, as it goes into the
// Dockerfile
func internalAPIIP(sc types.ClusterMetadata) string {
	ip := net.ParseIP(sc.InternalAPIIP)
	if ip == nil {
		return ""
	}
	return ip.String()
}

func addDefinedHosts(extraHosts []types.HostMap, definedHosts []model.Host) []types.HostMap {
	for _, host := range definedHosts {
		extraHosts = append(extraHosts, types.HostMap{Hostname: host.Hostname, IP: host.IP})
	}
	return extraHosts
}

// GetOriginalCWD returns the original cwd from the manifest path
func GetOriginalCWD(workingDirectoryCtrl filesystem.WorkingDirectoryInterface, manifestPath string) (string, error) {
	cwd, err := workingDirectoryCtrl.Get()
	if err != nil {
		return "", err
	}
	manifestPathDir := filepath.Dir(filepath.Clean(fmt.Sprintf("/%s", manifestPath)))
	return strings.TrimSuffix(cwd, manifestPathDir), nil
}

func getOktetoPrefixEnvVars(environ []string) map[string]string {
	bannedOktetoEnvVars := map[string]bool{
		"OKTETO_HOME":   true,
		"OKTETO_FOLDER": true,
		"OKTETO_PATH":   true,
	}
	prefixEnvVars := make(map[string]string)
	envFormatParts := 2
	for _, v := range environ {
		result := strings.SplitN(v, "=", envFormatParts)
		if len(result) != envFormatParts {
			continue
		}
		key := result[0]
		if bannedOktetoEnvVars[key] {
			continue
		}
		if strings.HasPrefix(key, "OKTETO_") {
			value := result[1]
			prefixEnvVars[key] = value
		}
	}
	return prefixEnvVars
}

func (dfP *dockerfileTemplateProperties) prepareEnvVars() {
	for k, v := range dfP.OktetoBuildEnvVars {
		dfP.OktetoBuildEnvVars[k] = formatEnvVarValueForDocker(v)
	}
	for k, v := range dfP.OktetoDependencyEnvVars {
		dfP.OktetoDependencyEnvVars[k] = formatEnvVarValueForDocker(v)
	}
	for k, v := range dfP.OktetoPrefixEnvVars {
		dfP.OktetoPrefixEnvVars[k] = formatEnvVarValueForDocker(v)
	}
	// These values can come from the user's --var, so they are quoted like the remote-run flags
	for k, v := range dfP.OktetoCommandSpecificEnvVars {
		dfP.OktetoCommandSpecificEnvVars[k] = quoteForDockerfile(v)
	}
}

func formatEnvVarValueForDocker(value string) string {
	lines := strings.Split(value, "\n")
	var result strings.Builder

	result.WriteString("\"")
	for i, line := range lines {
		result.WriteString(line)
		if i < len(lines)-1 {
			result.WriteString("\\n")
		}
	}
	result.WriteString("\"")

	return result.String()
}

func generateRandomSocketNameString() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return fmt.Sprintf("/tmp/okteto-%x.sock", b)
}
