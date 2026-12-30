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
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
	"github.com/okteto/okteto/internal/test/client"
	"github.com/okteto/okteto/pkg/constants"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	filesystem "github.com/okteto/okteto/pkg/filesystem/fake"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/types"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeBuilder struct {
	err           error
	assertOptions func(o *types.BuildOptions)
}

func (f fakeBuilder) Run(_ context.Context, opts *types.BuildOptions, _ *io.Controller) error {
	if f.assertOptions != nil {
		f.assertOptions(opts)
	}
	return f.err
}

type fakeNameGenerator struct {
	name string
}

func (f fakeNameGenerator) GenerateName() string { return f.name }

func TestRemoteTest(t *testing.T) {
	ctx := context.Background()
	fakeManifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Image: "test-image",
		},
	}
	wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
	fs := afero.NewMemMapFs()
	tempCreator := filesystem.NewTemporalDirectoryCtrl(fs)

	type config struct {
		wd            filesystem.FakeWorkingDirectoryCtrlErrors
		tempFsCreator error
		params        *Params
		builderErr    error
		cert          []byte
	}
	var tests = []struct {
		expected error
		name     string
		config   config
	}{
		{
			name: "OS can't access the working directory",
			config: config{
				wd: filesystem.FakeWorkingDirectoryCtrlErrors{
					Getter: assert.AnError,
				},
				params: &Params{},
				cert:   []byte("this-is-my-cert-there-are-many-like-it-but-this-one-is-mine"),
			},
			expected: assert.AnError,
		},
		{
			name: "OS can't create temporary directory",
			config: config{
				params:        &Params{},
				tempFsCreator: assert.AnError,
			},
			expected: assert.AnError,
		},
		{
			name: "OS can't change to the previous working directory",
			config: config{
				wd: filesystem.FakeWorkingDirectoryCtrlErrors{
					Setter: assert.AnError,
				},
				params: &Params{
					Manifest: fakeManifest,
				},
			},
			expected: assert.AnError,
		},
		{
			name: "build incorrect",
			config: config{
				params: &Params{
					Manifest: fakeManifest,
				},
				builderErr: assert.AnError,
			},
			expected: oktetoErrors.UserError{
				E: assert.AnError,
			},
		},
		{
			name: "everything correct",
			config: config{
				params: &Params{
					Manifest: fakeManifest,
				},
			},
		},
	}

	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts: map[string]*okteto.Context{
			"test": {
				Namespace: "namespace",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wdCtrl.SetErrors(tt.config.wd)
			tempCreator.SetError(tt.config.tempFsCreator)

			usersClient := client.NewFakeUsersClient(&types.User{})
			usersClient.ClusterMetadata = types.ClusterMetadata{Certificate: tt.config.cert}
			oktetoClient := &client.FakeOktetoClient{
				Users: usersClient,
			}
			nameGenerator := fakeNameGenerator{
				name: "test",
			}
			rdc := Runner{
				builder:              fakeBuilder{err: tt.config.builderErr},
				fs:                   fs,
				workingDirectoryCtrl: wdCtrl,
				temporalCtrl:         tempCreator,
				oktetoClientProvider: client.NewFakeOktetoClientProvider(oktetoClient),
				ioCtrl:               io.NewIOController(),
				getEnviron: func() []string {
					return []string{}
				},
				generateSocketName: nameGenerator.GenerateName,
			}
			err := rdc.Run(ctx, tt.config.params)
			if tt.expected != nil {
				assert.ErrorContains(t, err, tt.expected.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestExtraHosts(t *testing.T) {
	ctx := context.Background()
	fakeManifest := &model.Manifest{
		Deploy: &model.DeployInfo{
			Image: "test-image",
		},
	}
	wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
	fs := afero.NewMemMapFs()
	tempCreator := filesystem.NewTemporalDirectoryCtrl(fs)

	usersClient := client.NewFakeUsersClient(&types.User{})
	usersClient.ClusterMetadata = types.ClusterMetadata{ServerName: "1.2.3.4:443"}
	oktetoClient := &client.FakeOktetoClient{
		Users: usersClient,
	}
	nameGenerator := fakeNameGenerator{
		name: "test",
	}
	rdc := Runner{
		builder: fakeBuilder{
			assertOptions: func(o *types.BuildOptions) {
				require.Len(t, o.ExtraHosts, 2)
				for _, eh := range o.ExtraHosts {
					require.Equal(t, eh.IP, "1.2.3.4")
				}
			},
		},
		fs:                   fs,
		workingDirectoryCtrl: wdCtrl,
		temporalCtrl:         tempCreator,
		oktetoClientProvider: client.NewFakeOktetoClientProvider(oktetoClient),
		ioCtrl:               io.NewIOController(),
		getEnviron: func() []string {
			return []string{}
		},
		generateSocketName: nameGenerator.GenerateName,
	}

	err := rdc.Run(ctx, &Params{
		Manifest: fakeManifest,
	})
	require.NoError(t, err)
}

// runWithClusterMetadata runs a remote build against an installation with the
// metadata, and returns the options it builds with and its Dockerfile
func runWithClusterMetadata(t *testing.T, metadata types.ClusterMetadata) (*types.BuildOptions, string) {
	t.Helper()
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts: map[string]*okteto.Context{
			"test": {Name: "https://okteto.okteto.example.com", Namespace: "namespace"},
		},
	}
	fs := afero.NewMemMapFs()
	usersClient := client.NewFakeUsersClient(&types.User{})
	usersClient.ClusterMetadata = metadata
	var got *types.BuildOptions
	var dockerfile []byte
	rdc := Runner{
		builder: fakeBuilder{
			assertOptions: func(o *types.BuildOptions) {
				got = o
				var err error
				dockerfile, err = afero.ReadFile(fs, o.File)
				require.NoError(t, err)
			},
		},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{Users: usersClient}),
		ioCtrl:               io.NewIOController(),
		getEnviron: func() []string {
			return []string{}
		},
		generateSocketName: fakeNameGenerator{name: "test"}.GenerateName,
	}

	err := rdc.Run(context.Background(), &Params{
		Manifest: &model.Manifest{Deploy: &model.DeployInfo{Image: "test-image"}},
	})

	require.NoError(t, err)
	require.NotNil(t, got)
	return got, string(dockerfile)
}

func TestRunPassesTheInternalAPIIPWithoutMappingAHostname(t *testing.T) {
	got, dockerfile := runWithClusterMetadata(t, types.ClusterMetadata{InternalAPIIP: "10.20.30.40"})

	require.Contains(t, dockerfile, `ENV OKTETO_INTERNAL_API_IP="10.20.30.40"`)
	require.Empty(t, got.ExtraHosts)
}

func TestRunPassesAnIPv6InternalAPIIP(t *testing.T) {
	got, dockerfile := runWithClusterMetadata(t, types.ClusterMetadata{InternalAPIIP: "fd00::1"})

	require.Contains(t, dockerfile, `ENV OKTETO_INTERNAL_API_IP="fd00::1"`)
	require.Empty(t, got.ExtraHosts)
}

func TestRunDoesNotPassAnInvalidInternalAPIIP(t *testing.T) {
	got, dockerfile := runWithClusterMetadata(t, types.ClusterMetadata{InternalAPIIP: "10.20.30.40\nRUN id"})

	require.Contains(t, dockerfile, `ENV OKTETO_INTERNAL_API_IP=""`)
	require.Empty(t, got.ExtraHosts)
}

func TestInternalAPIIP(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		metadata types.ClusterMetadata
	}{
		{
			name:     "IPv4",
			metadata: types.ClusterMetadata{InternalAPIIP: "10.20.30.40"},
			expected: "10.20.30.40",
		},
		{
			name:     "IPv6",
			metadata: types.ClusterMetadata{InternalAPIIP: "fd00:0::1"},
			expected: "fd00::1",
		},
		{
			name:     "without IP",
			metadata: types.ClusterMetadata{},
			expected: "",
		},
		{
			name:     "IPv6 in brackets",
			metadata: types.ClusterMetadata{InternalAPIIP: "[fd00::1]"},
			expected: "",
		},
		{
			name:     "not an IP",
			metadata: types.ClusterMetadata{InternalAPIIP: "okteto-api.okteto"},
			expected: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, internalAPIIP(tt.metadata))
		})
	}
}

var testFileSecret = FileSecret{ID: "catalog-secret-variables-token", Path: "/run/secrets/catalog-secret-variables/token"}

func TestRunPassesTheSecretsToBuildKitAsTheyAre(t *testing.T) {
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts:       map[string]*okteto.Context{"test": {Namespace: "namespace"}},
	}
	fs := afero.NewMemMapFs()
	var opts *types.BuildOptions
	rdc := Runner{
		builder:              fakeBuilder{assertOptions: func(o *types.BuildOptions) { opts = o }},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{Users: client.NewFakeUsersClient(&types.User{})}),
		ioCtrl:               io.NewIOController(),
		getEnviron:           func() []string { return []string{} },
		generateSocketName:   fakeNameGenerator{name: "test"}.GenerateName,
	}

	err := rdc.Run(context.Background(), &Params{
		Manifest: &model.Manifest{Deploy: &model.DeployInfo{}},
		Secrets:  []FileSecret{testFileSecret},
	})

	require.NoError(t, err)
	require.Equal(t, []string{"id=catalog-secret-variables-token,src=/run/secrets/catalog-secret-variables/token"}, opts.RawSecrets)
	require.NotContains(t, strings.Join(opts.Secrets, " "), testFileSecret.ID)
}

func TestRunPassesTheContextValuesAsBuildSecrets(t *testing.T) {
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts:       map[string]*okteto.Context{"test": {Namespace: "namespace", Token: "context-value-0123"}},
	}
	fs := afero.NewMemMapFs()
	var opts *types.BuildOptions
	rdc := Runner{
		builder:              fakeBuilder{assertOptions: func(o *types.BuildOptions) { opts = o }},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{Users: client.NewFakeUsersClient(&types.User{})}),
		ioCtrl:               io.NewIOController(),
		getEnviron:           func() []string { return []string{} },
		generateSocketName:   fakeNameGenerator{name: "test"}.GenerateName,
	}

	err := rdc.Run(context.Background(), &Params{
		Manifest:     &model.Manifest{Deploy: &model.DeployInfo{}},
		CommandFlags: []string{"--name 'test'", "--var 'A=value-4567'"},
	})

	require.NoError(t, err)
	require.NotContains(t, strings.Join(opts.BuildArgs, " "), "context-value-0123")
	require.Equal(t, map[string][]byte{
		"OKTETO_REMOTE_RUN_TOKEN": []byte("context-value-0123"),
		"OKTETO_REMOTE_RUN_FLAGS": []byte("--name 'test' --var 'A=value-4567'"),
	}, opts.InMemorySecrets)
}

// The command flags reach the RUN as a build secret, which isn't part of BuildKit's cache key, so only the cache
// invalidation key tells a cached test run apart from one with other variables
func TestRunCacheInvalidationKeyChangesWithTheCommandFlags(t *testing.T) {
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts:       map[string]*okteto.Context{"test": {Namespace: "namespace", Token: "context-value-0123"}},
	}
	fs := afero.NewMemMapFs()
	var cacheKeys []string
	rdc := Runner{
		builder: fakeBuilder{assertOptions: func(o *types.BuildOptions) {
			cacheKeys = append(cacheKeys, buildArgValue(o.BuildArgs, constants.OktetoInvalidateCacheEnvVar))
		}},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{Users: client.NewFakeUsersClient(&types.User{})}),
		ioCtrl:               io.NewIOController(),
		getEnviron:           func() []string { return []string{} },
		generateSocketName:   fakeNameGenerator{name: "test"}.GenerateName,
	}

	for _, flags := range []string{"--var 'A=1'", "--var 'A=2'", "--var 'A=1'"} {
		err := rdc.Run(context.Background(), &Params{
			Manifest:             &model.Manifest{Deploy: &model.DeployInfo{}},
			CacheInvalidationKey: "const",
			CommandFlags:         []string{flags},
		})
		require.NoError(t, err)
	}

	require.Len(t, cacheKeys, 3)
	require.NotEqual(t, cacheKeys[0], cacheKeys[1])
	require.Equal(t, cacheKeys[0], cacheKeys[2])
}

func TestRunHashesTheValuesIntoARandomCacheKey(t *testing.T) {
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts:       map[string]*okteto.Context{"test": {Namespace: "namespace", Token: "context-value-0123"}},
	}
	fs := afero.NewMemMapFs()
	var cacheKey string
	rdc := Runner{
		builder: fakeBuilder{assertOptions: func(o *types.BuildOptions) {
			cacheKey = buildArgValue(o.BuildArgs, constants.OktetoInvalidateCacheEnvVar)
		}},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{Users: client.NewFakeUsersClient(&types.User{})}),
		ioCtrl:               io.NewIOController(),
		getEnviron:           func() []string { return []string{} },
		generateSocketName:   fakeNameGenerator{name: "test"}.GenerateName,
	}

	err := rdc.Run(context.Background(), &Params{
		Manifest:     &model.Manifest{Deploy: &model.DeployInfo{}},
		CommandFlags: []string{"--var 'A=1'"},
	})

	require.NoError(t, err)
	require.Regexp(t, "^[0-9a-f]{64}$", cacheKey)
}

// buildArgValue returns the value of the build arg name, or "" when it isn't set
func buildArgValue(buildArgs []string, name string) string {
	for _, arg := range buildArgs {
		if value, ok := strings.CutPrefix(arg, name+"="); ok {
			return value
		}
	}
	return ""
}

func TestCacheInvalidationKeyChangesWithTheValues(t *testing.T) {
	require.Equal(t, cacheInvalidationKey("const", "a", "--var 'A=1'"), cacheInvalidationKey("const", "a", "--var 'A=1'"))
	require.NotEqual(t, cacheInvalidationKey("const", "a", "--var 'A=1'"), cacheInvalidationKey("const", "a", "--var 'A=2'"))
}

// remoteRunSecretMounts returns the ids and targets of the secrets the RUN that runs remote-run mounts
func remoteRunSecretMounts(t *testing.T, dockerfile []byte) map[string]string {
	t.Helper()
	mounts := map[string]string{}
	for _, m := range remoteRunMounts(t, dockerfile) {
		if m.Type == instructions.MountTypeSecret {
			mounts[m.CacheID] = m.Target
		}
	}
	return mounts
}

// remoteRunTmpfsMounts returns the targets of the tmpfs the RUN that runs remote-run mounts
func remoteRunTmpfsMounts(t *testing.T, dockerfile []byte) []string {
	t.Helper()
	return mountTargets(remoteRunMounts(t, dockerfile), instructions.MountTypeTmpfs)
}

// remoteRunCacheMounts returns the targets of the caches the RUN that runs remote-run mounts
func remoteRunCacheMounts(t *testing.T, dockerfile []byte) []string {
	t.Helper()
	return mountTargets(remoteRunMounts(t, dockerfile), instructions.MountTypeCache)
}

// tmpfsMounts returns the targets of the tmpfs that any RUN of the Dockerfile mounts
func tmpfsMounts(t *testing.T, dockerfile []byte) []string {
	t.Helper()
	var mounts []*instructions.Mount
	for _, run := range runCommands(t, dockerfile) {
		mounts = append(mounts, instructions.GetMounts(run)...)
	}
	return mountTargets(mounts, instructions.MountTypeTmpfs)
}

// mountTargets returns the targets of the mounts of the given type
func mountTargets(mounts []*instructions.Mount, mountType instructions.MountType) []string {
	targets := []string{}
	for _, m := range mounts {
		if m.Type == mountType {
			targets = append(targets, m.Target)
		}
	}
	return targets
}

// remoteRunMounts returns the mounts of the RUN that runs remote-run
func remoteRunMounts(t *testing.T, dockerfile []byte) []*instructions.Mount {
	t.Helper()
	var remoteRuns []*instructions.RunCommand
	for _, run := range runCommands(t, dockerfile) {
		if strings.Contains(strings.Join(run.CmdLine, " "), "okteto remote-run") {
			remoteRuns = append(remoteRuns, run)
		}
	}
	require.Len(t, remoteRuns, 1)

	return instructions.GetMounts(remoteRuns[0])
}

// runCommands returns the RUNs of the Dockerfile, expanded, as BuildKit reads the mount options when it expands a RUN
func runCommands(t *testing.T, dockerfile []byte) []*instructions.RunCommand {
	t.Helper()
	result, err := parser.Parse(bytes.NewReader(dockerfile))
	require.NoError(t, err)
	stages, _, err := instructions.Parse(result.AST, nil)
	require.NoError(t, err)

	var runs []*instructions.RunCommand
	for _, stage := range stages {
		for _, cmd := range stage.Commands {
			run, ok := cmd.(*instructions.RunCommand)
			if !ok {
				continue
			}
			require.NoError(t, run.Expand(func(word string) (string, error) { return word, nil }))
			runs = append(runs, run)
		}
	}
	return runs
}

func createTestDockerfile(t *testing.T, secrets []FileSecret) []byte {
	t.Helper()
	return createTestDockerfileForCommand(t, DeployCommand, secrets)
}

func createTestDockerfileForCommand(t *testing.T, command string, secrets []FileSecret) []byte {
	t.Helper()
	return createTestDockerfileFromParams(t, &Params{
		BaseImage:      "alpine",
		DockerfileName: "Dockerfile",
		Command:        command,
		Manifest:       &model.Manifest{Name: "test"},
		Secrets:        secrets,
	})
}

func createTestDockerfileFromParams(t *testing.T, params *Params) []byte {
	t.Helper()
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		getEnviron:           func() []string { return []string{} },
		ioCtrl:               io.NewIOController(),
		generateSocketName:   fakeNameGenerator{name: "okteto-socket.sock"}.GenerateName,
	}
	dockerfileName, err := rdc.createDockerfile("/test", params)
	require.NoError(t, err)
	dockerfile, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)
	return dockerfile
}

func TestCreateDockerfileMountsTheOktetoFolderAsATmpfsOnTheDeployRun(t *testing.T) {
	dockerfile := createTestDockerfileForCommand(t, DeployCommand, nil)

	require.Equal(t, []string{oktetoFolder}, remoteRunTmpfsMounts(t, dockerfile))
}

func TestCreateDockerfileMountsTheOktetoFolderAsATmpfsOnTheDestroyRun(t *testing.T) {
	dockerfile := createTestDockerfileForCommand(t, DestroyCommand, nil)

	require.Equal(t, []string{oktetoFolder}, remoteRunTmpfsMounts(t, dockerfile))
}

func TestCreateDockerfileMountsTheOktetoFolderAsATmpfsOnTheTestRun(t *testing.T) {
	dockerfile := createTestDockerfileForCommand(t, TestCommand, nil)

	require.Equal(t, []string{oktetoFolder}, remoteRunTmpfsMounts(t, dockerfile))
}

func TestCreateDockerfileMountsTheOktetoFolderAsATmpfsAlongWithTheCaches(t *testing.T) {
	dockerfile := createTestDockerfileFromParams(t, &Params{
		BaseImage:      "alpine",
		DockerfileName: "Dockerfile",
		Command:        TestCommand,
		TestName:       "unit",
		Caches:         []string{"/my", "/cache"},
		Manifest:       &model.Manifest{Name: "test"},
	})

	require.Equal(t, []string{oktetoFolder}, remoteRunTmpfsMounts(t, dockerfile))
	require.Equal(t, []string{"/my", "/cache"}, remoteRunCacheMounts(t, dockerfile))
}

func TestCreateDockerfileMountsATmpfsOnlyOnTheRemoteRunRun(t *testing.T) {
	dockerfile := createTestDockerfile(t, []FileSecret{testFileSecret})

	require.Equal(t, remoteRunTmpfsMounts(t, dockerfile), tmpfsMounts(t, dockerfile))
}

func TestCreateDockerfilePointsTheOktetoFolderToTheTmpfs(t *testing.T) {
	dockerfile := createTestDockerfile(t, nil)

	require.Equal(t, oktetoFolder, envFromDockerfile(t, dockerfile)[constants.OktetoFolderEnvVar])
}

// The RUNs before the one that runs remote-run don't mount the okteto folder, so they must not get its path
func TestCreateDockerfileSetsTheOktetoFolderAfterTheRegistryTokenInstall(t *testing.T) {
	dockerfile := string(createTestDockerfile(t, nil))

	registryTokenInstall := strings.Index(dockerfile, "okteto registrytoken install")
	require.NotEqual(t, -1, registryTokenInstall)
	require.Less(t, registryTokenInstall, strings.Index(dockerfile, "ENV "+constants.OktetoFolderEnvVar+"="))
}

func TestCreateDockerfileSetsTheOktetoFolderRightBeforeTheRemoteRunRun(t *testing.T) {
	dockerfile := string(createTestDockerfile(t, nil))

	oktetoFolderEnv := strings.Index(dockerfile, "ENV "+constants.OktetoFolderEnvVar+"=")
	require.NotEqual(t, -1, oktetoFolderEnv)
	remoteRun := strings.Index(dockerfile, "okteto remote-run")
	require.Less(t, oktetoFolderEnv, remoteRun)
	require.Equal(t, 1, strings.Count(dockerfile[oktetoFolderEnv:remoteRun], "\nRUN "))
}

// The Git credential helper is installed in a RUN that doesn't mount the okteto folder either
func TestCreateDockerfileSetsTheOktetoFolderAfterTheGitCredentialHelperInstall(t *testing.T) {
	dockerfile := createDeployDockerfile(t, testGitCredentialsIPEndpoint, okteto.InternalAPI{Hostname: "okteto.okteto.example.com"})

	gitCredentialInstall := strings.Index(dockerfile, "okteto git-credential install")
	require.NotEqual(t, -1, gitCredentialInstall)
	require.Less(t, gitCredentialInstall, strings.Index(dockerfile, "ENV "+constants.OktetoFolderEnvVar+"="))
}

func TestCreateDockerfileMountsTheSecretsOnTheRemoteRunRun(t *testing.T) {
	dockerfile := createTestDockerfile(t, []FileSecret{testFileSecret})

	expected := map[string]string{
		"known_hosts":                        "",
		constants.OktetoSshAgentSocketEnvVar: "",
		tokenSecretID:                        "",
		commandFlagsSecretID:                 "",
		"catalog-secret-variables-token":     "",
	}
	require.Equal(t, expected, remoteRunSecretMounts(t, dockerfile))
	require.NotContains(t, string(dockerfile), testFileSecret.Path)
}

func TestCreateDockerfileWithoutSecretsMountsOnlyTheSSHOnes(t *testing.T) {
	dockerfile := createTestDockerfile(t, nil)

	expected := map[string]string{
		"known_hosts":                        "",
		constants.OktetoSshAgentSocketEnvVar: "",
		tokenSecretID:                        "",
		commandFlagsSecretID:                 "",
	}
	require.Equal(t, expected, remoteRunSecretMounts(t, dockerfile))
}

func TestCreateDockerfile(t *testing.T) {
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

	wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
	fs := afero.NewMemMapFs()
	fakeManifest := &model.Manifest{
		Deploy: &model.DeployInfo{},
	}
	type config struct {
		wd     filesystem.FakeWorkingDirectoryCtrlErrors
		params *Params
	}
	type expected struct {
		err               error
		buildEnvVars      map[string]string
		dependencyEnvVars map[string]string
		dockerfileName    string
		dockerfileContent string
	}
	var tests = []struct {
		expected expected
		config   config
		name     string
	}{
		{
			name: "OS can't access working directory",
			config: config{
				wd: filesystem.FakeWorkingDirectoryCtrlErrors{
					Getter: assert.AnError,
				},
			},
			expected: expected{
				dockerfileName: "",
				err:            assert.AnError,
			},
		},
		{
			name: "with dockerignore",
			config: config{
				params: &Params{
					BaseImage:           "test-image",
					Manifest:            fakeManifest,
					BuildEnvVars:        map[string]string{"OKTETO_BUILD_SVC_IMAGE": "ONE_VALUE", "OKTETO_BUILD_SVC2_IMAGE": "TWO_VALUE"},
					DependenciesEnvVars: map[string]string{"OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD": "dependency_pass", "OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME": "dependency_user"},
					OktetoCommandSpecificEnvVars: map[string]string{
						constants.OktetoIsPreviewEnvVar: "true",
					},
					DockerfileName:         "Dockerfile.deploy",
					Command:                "deploy",
					GitCredentialsEndpoint: testGitCredentialsEndpoint,
					SSHAgentHostname:       "ssh-agent.default.svc.cluster.local",
					SSHAgentPort:           "3000",
					CommandFlags:           []string{"--name \"test\""},
					InternalAPIIP:          "10.20.30.40",
				},
			},
			expected: expected{
				dockerfileName: filepath.Clean("/test/Dockerfile.deploy"),
				dockerfileContent: `
FROM ghcr.io/okteto/okteto:master as okteto-cli

FROM test-image as runner

USER 0
ENV PATH="${PATH}:/okteto/bin"
COPY --from=okteto-cli /usr/local/bin/* /okteto/bin/


ENV OKTETO_DEPLOY_REMOTE true
ARG OKTETO_NAMESPACE
ARG OKTETO_CONTEXT
ARG OKTETO_ACTION_NAME
ARG OKTETO_TLS_CERT_BASE64
ARG INTERNAL_SERVER_NAME
ARG OKTETO_DEPLOYABLE
ARG GITHUB_REPOSITORY
ARG BUILDKIT_HOST
ARG OKTETO_REGISTRY_URL
RUN mkdir -p /etc/ssl/certs/
RUN echo "$OKTETO_TLS_CERT_BASE64" | base64 -d > /etc/ssl/certs/okteto.crt

COPY . /okteto/src
WORKDIR /okteto/src


ENV OKTETO_BUILD_SVC2_IMAGE="TWO_VALUE"

ENV OKTETO_BUILD_SVC_IMAGE="ONE_VALUE"


ENV OKTETO_IS_PREVIEW_ENVIRONMENT=true


ENV OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD="dependency_pass"

ENV OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME="dependency_user"


ENV OKTETO_SSH_AGENT_HOSTNAME="ssh-agent.default.svc.cluster.local"
ENV OKTETO_SSH_AGENT_PORT="3000"
ENV OKTETO_INTERNAL_API_IP="10.20.30.40"

ARG OKTETO_GIT_COMMIT
ARG OKTETO_GIT_BRANCH
ARG OKTETO_INVALIDATE_CACHE

RUN echo "$OKTETO_INVALIDATE_CACHE" > /etc/.oktetocachekey
RUN /okteto/bin/okteto registrytoken install --force --log-output=json
RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true
ARG OKTETO_GIT_CREDENTIALS_ENDPOINT

ENV OKTETO_FOLDER="/okteto/.okteto"
RUN \
  \
  --mount=type=tmpfs,target=/okteto/.okteto \
  --mount=type=secret,id=known_hosts \
  --mount=type=secret,id=OKTETO_SSH_AGENT_SOCKET,env=SSH_AUTH_SOCK \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_TOKEN,env=OKTETO_TOKEN \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_FLAGS,env=OKTETO_REMOTE_RUN_FLAGS \
  mkdir -p $HOME/.ssh && echo "UserKnownHostsFile=/run/secrets/known_hosts $HOME/.ssh/known_hosts" >> $HOME/.ssh/config && \
  eval "set -- $OKTETO_REMOTE_RUN_FLAGS" && unset OKTETO_REMOTE_RUN_FLAGS && \
  /okteto/bin/okteto remote-run deploy --log-output=json --server-name="$INTERNAL_SERVER_NAME" "$@"



FROM scratch
COPY --from=runner /etc/.oktetocachekey .oktetocachekey

`,
				buildEnvVars:      map[string]string{"OKTETO_BUILD_SVC_IMAGE": "ONE_VALUE", "OKTETO_BUILD_SVC2_IMAGE": "TWO_VALUE"},
				dependencyEnvVars: map[string]string{"OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD": "dependency_pass", "OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME": "dependency_user"},
			},
		},
		{
			name: "okteto test",
			config: config{
				params: &Params{
					BaseImage:           "test-image",
					Manifest:            fakeManifest,
					BuildEnvVars:        map[string]string{"OKTETO_BUILD_SVC_IMAGE": "ONE_VALUE", "OKTETO_BUILD_SVC2_IMAGE": "TWO_VALUE"},
					DependenciesEnvVars: map[string]string{"OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD": "dependency_pass", "OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME": "dependency_user"},
					OktetoCommandSpecificEnvVars: map[string]string{
						constants.CIEnvVar:                    "true",
						model.OktetoDevGatewayNameEnvVar:      "dev-gateway",
						model.OktetoDevGatewayNamespaceEnvVar: "gateway-ns",
					},
					DockerfileName:         "Dockerfile.test",
					Command:                "test",
					GitCredentialsEndpoint: testGitCredentialsEndpoint,
					SSHAgentHostname:       "ssh-agent.default.svc.cluster.local",
					SSHAgentPort:           "3000",
					InternalAPIIP:          "10.20.30.40",
					CommandFlags:           []string{"--name \"test\""},
					Artifacts: []model.Artifact{
						{
							Path:        "coverage.txt",
							Destination: "coverage.txt",
						},
						{
							Path:        "report.json",
							Destination: "/testing/report.json",
						},
					},
				},
			},
			expected: expected{
				dockerfileName: filepath.Clean("/test/Dockerfile.test"),
				dockerfileContent: `
FROM ghcr.io/okteto/okteto:master as okteto-cli

FROM test-image as runner

USER 0
ENV PATH="${PATH}:/okteto/bin"
COPY --from=okteto-cli /usr/local/bin/* /okteto/bin/


ENV OKTETO_DEPLOY_REMOTE true
ARG OKTETO_NAMESPACE
ARG OKTETO_CONTEXT
ARG OKTETO_ACTION_NAME
ARG OKTETO_TLS_CERT_BASE64
ARG INTERNAL_SERVER_NAME
ARG OKTETO_DEPLOYABLE
ARG GITHUB_REPOSITORY
ARG BUILDKIT_HOST
ARG OKTETO_REGISTRY_URL
RUN mkdir -p /etc/ssl/certs/
RUN echo "$OKTETO_TLS_CERT_BASE64" | base64 -d > /etc/ssl/certs/okteto.crt

COPY . /okteto/src
WORKDIR /okteto/src


ENV OKTETO_BUILD_SVC2_IMAGE="TWO_VALUE"

ENV OKTETO_BUILD_SVC_IMAGE="ONE_VALUE"


ENV CI=true

ENV OKTETO_DEV_GATEWAY_NAME=dev-gateway

ENV OKTETO_DEV_GATEWAY_NAMESPACE=gateway-ns


ENV OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD="dependency_pass"

ENV OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME="dependency_user"


ENV OKTETO_SSH_AGENT_HOSTNAME="ssh-agent.default.svc.cluster.local"
ENV OKTETO_SSH_AGENT_PORT="3000"
ENV OKTETO_INTERNAL_API_IP="10.20.30.40"

ARG OKTETO_GIT_COMMIT
ARG OKTETO_GIT_BRANCH
ARG OKTETO_INVALIDATE_CACHE

RUN echo "$OKTETO_INVALIDATE_CACHE" > /etc/.oktetocachekey
RUN /okteto/bin/okteto registrytoken install --force --log-output=json
RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true
ARG OKTETO_GIT_CREDENTIALS_ENDPOINT

ENV OKTETO_FOLDER="/okteto/.okteto"
RUN \
  \
  --mount=type=tmpfs,target=/okteto/.okteto \
  --mount=type=secret,id=known_hosts \
  --mount=type=secret,id=OKTETO_SSH_AGENT_SOCKET,env=SSH_AUTH_SOCK \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_TOKEN,env=OKTETO_TOKEN \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_FLAGS,env=OKTETO_REMOTE_RUN_FLAGS \
  mkdir -p $HOME/.ssh && echo "UserKnownHostsFile=/run/secrets/known_hosts $HOME/.ssh/known_hosts" >> $HOME/.ssh/config && \
  eval "set -- $OKTETO_REMOTE_RUN_FLAGS" && unset OKTETO_REMOTE_RUN_FLAGS && \
  /okteto/bin/okteto remote-run test --log-output=json --server-name="$INTERNAL_SERVER_NAME" "$@" || true

RUN mkdir -p /okteto/artifacts

RUN if [ -e /okteto/src/coverage.txt ]; then \
    mkdir -p $(dirname /okteto/artifacts/coverage.txt) && \
    cp -r /okteto/src/coverage.txt /okteto/artifacts/coverage.txt; \
  fi

RUN if [ -e /okteto/src/report.json ]; then \
    mkdir -p $(dirname /okteto/artifacts//testing/report.json) && \
    cp -r /okteto/src/report.json /okteto/artifacts//testing/report.json; \
  fi


FROM scratch
COPY --from=runner /okteto/artifacts/ /

`,
				buildEnvVars:      map[string]string{"OKTETO_BUILD_SVC_IMAGE": "ONE_VALUE", "OKTETO_BUILD_SVC2_IMAGE": "TWO_VALUE"},
				dependencyEnvVars: map[string]string{"OKTETO_DEPENDENCY_DATABASE_VARIABLE_PASSWORD": "dependency_pass", "OKTETO_DEPENDENCY_DATABASE_VARIABLE_USERNAME": "dependency_user"},
			},
		},
		{
			name: "without ssh-agent hostname",
			config: config{
				params: &Params{
					BaseImage:                    "test-image",
					Manifest:                     fakeManifest,
					BuildEnvVars:                 map[string]string{},
					DependenciesEnvVars:          map[string]string{},
					OktetoCommandSpecificEnvVars: map[string]string{},
					DockerfileName:               "Dockerfile.deploy",
					Command:                      "deploy",
					GitCredentialsEndpoint:       testGitCredentialsEndpoint,
					InternalAPIIP:                "10.20.30.40",
					CommandFlags:                 []string{"--name \"test\""},
				},
			},
			expected: expected{
				dockerfileName: filepath.Clean("/test/Dockerfile.deploy"),
				dockerfileContent: `
FROM ghcr.io/okteto/okteto:master as okteto-cli

FROM test-image as runner

USER 0
ENV PATH="${PATH}:/okteto/bin"
COPY --from=okteto-cli /usr/local/bin/* /okteto/bin/


ENV OKTETO_DEPLOY_REMOTE true
ARG OKTETO_NAMESPACE
ARG OKTETO_CONTEXT
ARG OKTETO_ACTION_NAME
ARG OKTETO_TLS_CERT_BASE64
ARG INTERNAL_SERVER_NAME
ARG OKTETO_DEPLOYABLE
ARG GITHUB_REPOSITORY
ARG BUILDKIT_HOST
ARG OKTETO_REGISTRY_URL
RUN mkdir -p /etc/ssl/certs/
RUN echo "$OKTETO_TLS_CERT_BASE64" | base64 -d > /etc/ssl/certs/okteto.crt

COPY . /okteto/src
WORKDIR /okteto/src





ENV OKTETO_SSH_AGENT_HOSTNAME=""
ENV OKTETO_SSH_AGENT_PORT=""
ENV OKTETO_INTERNAL_API_IP="10.20.30.40"

ARG OKTETO_GIT_COMMIT
ARG OKTETO_GIT_BRANCH
ARG OKTETO_INVALIDATE_CACHE

RUN echo "$OKTETO_INVALIDATE_CACHE" > /etc/.oktetocachekey
RUN /okteto/bin/okteto registrytoken install --force --log-output=json
RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true
ARG OKTETO_GIT_CREDENTIALS_ENDPOINT

ENV OKTETO_FOLDER="/okteto/.okteto"
RUN \
  \
  --mount=type=tmpfs,target=/okteto/.okteto \
  --mount=type=secret,id=known_hosts \
  --mount=type=secret,id=OKTETO_SSH_AGENT_SOCKET,env=SSH_AUTH_SOCK \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_TOKEN,env=OKTETO_TOKEN \
  --mount=type=secret,id=OKTETO_REMOTE_RUN_FLAGS,env=OKTETO_REMOTE_RUN_FLAGS \
  mkdir -p $HOME/.ssh && echo "UserKnownHostsFile=/run/secrets/known_hosts $HOME/.ssh/known_hosts" >> $HOME/.ssh/config && \
  eval "set -- $OKTETO_REMOTE_RUN_FLAGS" && unset OKTETO_REMOTE_RUN_FLAGS && \
  /okteto/bin/okteto remote-run deploy --log-output=json --server-name="$INTERNAL_SERVER_NAME" "$@"



FROM scratch
COPY --from=runner /etc/.oktetocachekey .oktetocachekey

`,
				buildEnvVars:      map[string]string{},
				dependencyEnvVars: map[string]string{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wdCtrl.SetErrors(tt.config.wd)
			nameGenerator := fakeNameGenerator{
				name: "okteto-socket.sock",
			}
			rdc := Runner{
				fs:                   fs,
				workingDirectoryCtrl: wdCtrl,
				getEnviron: func() []string {
					return []string{}
				},
				ioCtrl:             io.NewIOController(),
				generateSocketName: nameGenerator.GenerateName,
			}
			dockerfileName, err := rdc.createDockerfile("/test", tt.config.params)
			assert.ErrorIs(t, err, tt.expected.err)
			assert.Equal(t, tt.expected.dockerfileName, dockerfileName)

			if dockerfileName != "" {
				bFile, err := afero.ReadFile(fs, dockerfileName)
				assert.NoError(t, err)
				assert.EqualValues(t, tt.expected.dockerfileContent, string(bFile))
			}

			if tt.expected.err == nil {
				_, err = rdc.fs.Stat(filepath.Join("/test", tt.config.params.DockerfileName))
				assert.NoError(t, err)
			}

		})
	}
}

func TestDockerfileWithCache(t *testing.T) {
	wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
	nameGenerator := fakeNameGenerator{
		name: "okteto-socket.sock",
	}
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: wdCtrl,
		getEnviron: func() []string {
			return []string{}
		},
		ioCtrl:             io.NewIOController(),
		generateSocketName: nameGenerator.GenerateName,
	}
	caches := []string{"/my", "/cache", "/list"}
	manifest := &model.Manifest{Name: "test-manifest"}
	dockerfileName, err := rdc.createDockerfile("/test", &Params{
		Caches:         caches,
		DockerfileName: "myDockerfile",
		TestName:       "unit-test",
		Manifest:       manifest,
	})
	require.NoError(t, err)
	require.Equal(t, filepath.Clean("/test/myDockerfile"), dockerfileName)
	d, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)

	// Verify that each cache has a unique ID based on manifest name, test name, and cache path
	for _, cache := range caches {
		pattern := fmt.Sprintf("--mount=type=cache,id=\\w+,target=%s", cache)
		ok, err := regexp.MatchString(pattern, string(d))
		require.NoError(t, err)
		require.True(t, ok, "Expected cache mount pattern not found: %s", pattern)
	}
}

func TestDockerfileKeepsTheTestNameInTheRemoteRunCommand(t *testing.T) {
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		getEnviron:           func() []string { return []string{} },
		ioCtrl:               io.NewIOController(),
		generateSocketName:   fakeNameGenerator{name: "okteto-socket.sock"}.GenerateName,
	}
	dockerfileName, err := rdc.createDockerfile("/test", &Params{
		DockerfileName: "Dockerfile",
		Command:        TestCommand,
		TestName:       "my test",
		Manifest:       &model.Manifest{Name: "test"},
	})
	require.NoError(t, err)
	dockerfile, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)

	require.Contains(t, string(dockerfile), `remote-run test --log-output=json --server-name="$INTERNAL_SERVER_NAME" --name 'my test' "$@" || true`)
}

// testGitCredentialsEndpoint is the URL Okteto gives the Git credential helper in these tests
const (
	testGitCredentialsEndpoint   = "https://okteto-internal-api.okteto.example.com:8443/internal/git/credentials"
	testGitCredentialsIPEndpoint = "https://10.20.30.40:8443/internal/git/credentials"
)

func TestRunPassesTheGitCredentialsEndpointOfTheInstaller(t *testing.T) {
	buildArgs := runRemoteDeploy(t, testGitCredentialsEndpoint, types.ClusterMetadata{GitCredentialsEndpoint: "https://metadata.example.com/internal/git/credentials"})

	require.Contains(t, buildArgs, "OKTETO_GIT_CREDENTIALS_ENDPOINT="+testGitCredentialsEndpoint)
}

func TestRunPassesTheGitCredentialsEndpointOfTheClusterMetadata(t *testing.T) {
	buildArgs := runRemoteDeploy(t, "", types.ClusterMetadata{GitCredentialsEndpoint: testGitCredentialsEndpoint})

	require.Contains(t, buildArgs, "OKTETO_GIT_CREDENTIALS_ENDPOINT="+testGitCredentialsEndpoint)
}

func TestRunInstallsTheGitCredentialHelperForAnEndpointWithTheInternalAPIIP(t *testing.T) {
	_, dockerfile := runWithClusterMetadata(t, types.ClusterMetadata{GitCredentialsEndpoint: testGitCredentialsIPEndpoint})

	require.Contains(t, dockerfile, "RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true")
}

func TestRunIgnoresAGitCredentialsEndpointSetAfterTheCommandReadIt(t *testing.T) {
	// a --var, a .env file or an Okteto Variable sets it when the command loads them
	t.Setenv(constants.OktetoGitCredentialsEndpointEnvVar, "https://var.example.com/internal/git/credentials")

	buildArgs := runRemoteDeploy(t, "", types.ClusterMetadata{GitCredentialsEndpoint: testGitCredentialsEndpoint})

	require.Contains(t, buildArgs, "OKTETO_GIT_CREDENTIALS_ENDPOINT="+testGitCredentialsEndpoint)
}

func TestGitCredentialsEndpointFromEnv(t *testing.T) {
	t.Setenv(constants.OktetoGitCredentialsEndpointEnvVar, testGitCredentialsEndpoint)

	require.Equal(t, testGitCredentialsEndpoint, GitCredentialsEndpointFromEnv())
}

// runRemoteDeploy runs a remote deploy with the installer's Git credentials endpoint on an installation with the given
// metadata, and returns the build args it sends
func runRemoteDeploy(t *testing.T, installerEndpoint string, metadata types.ClusterMetadata) []string {
	t.Helper()
	originalStore := okteto.CurrentStore
	t.Cleanup(func() { okteto.CurrentStore = originalStore })
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts: map[string]*okteto.Context{
			"test": {
				Namespace: "namespace",
			},
		},
	}
	users := client.NewFakeUsersClient(&types.User{})
	users.ClusterMetadata = metadata
	fs := afero.NewMemMapFs()
	var buildArgs []string
	rdc := Runner{
		builder: fakeBuilder{assertOptions: func(o *types.BuildOptions) {
			buildArgs = o.BuildArgs
		}},
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		temporalCtrl:         filesystem.NewTemporalDirectoryCtrl(fs),
		oktetoClientProvider: client.NewFakeOktetoClientProvider(&client.FakeOktetoClient{
			Users: users,
		}),
		ioCtrl: io.NewIOController(),
		getEnviron: func() []string {
			return []string{}
		},
		generateSocketName: fakeNameGenerator{name: "test"}.GenerateName,
	}

	err := rdc.Run(context.Background(), &Params{
		Manifest:               &model.Manifest{Deploy: &model.DeployInfo{Image: "test-image"}},
		GitCredentialsEndpoint: installerEndpoint,
	})

	require.NoError(t, err)
	return buildArgs
}

func TestGitCredentialsEndpoint(t *testing.T) {
	tests := []struct {
		name              string
		installerEndpoint string
		metadata          types.ClusterMetadata
		expected          string
	}{
		{
			name:              "the installer's endpoint wins",
			installerEndpoint: testGitCredentialsEndpoint,
			metadata:          types.ClusterMetadata{GitCredentialsEndpoint: "https://metadata.example.com/internal/git/credentials"},
			expected:          testGitCredentialsEndpoint,
		},
		{
			name:     "the cluster metadata's endpoint for runs started outside the installer",
			metadata: types.ClusterMetadata{GitCredentialsEndpoint: testGitCredentialsEndpoint},
			expected: testGitCredentialsEndpoint,
		},
		{
			name: "no endpoint when the installation gives none",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, gitCredentialsEndpoint(tt.installerEndpoint, tt.metadata))
		})
	}
}

func TestDockerfileWithoutGitCredentialHelper(t *testing.T) {
	t.Setenv(constants.OktetoDisableGitCredentialHelperEnvVar, "true")

	d := createDeployDockerfile(t, testGitCredentialsEndpoint, okteto.InternalAPI{IP: "10.20.30.40"})

	require.NotContains(t, d, "git-credential")
	require.NotContains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
	require.Contains(t, d, "RUN /okteto/bin/okteto registrytoken install --force --log-output=json")
}

func TestDockerfileWithoutGitCredentialsEndpoint(t *testing.T) {
	d := createDeployDockerfile(t, "", okteto.InternalAPI{IP: "10.20.30.40"})

	require.NotContains(t, d, "git-credential")
	require.NotContains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
	require.Contains(t, d, "RUN /okteto/bin/okteto registrytoken install --force --log-output=json")
}

func TestDockerfileWithoutInternalAPIIP(t *testing.T) {
	d := createDeployDockerfile(t, testGitCredentialsEndpoint, okteto.InternalAPI{Hostname: "okteto.okteto.example.com"})

	require.NotContains(t, d, "git-credential")
	require.NotContains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
	require.Contains(t, d, "RUN /okteto/bin/okteto registrytoken install --force --log-output=json")
}

func TestDockerfileWithGitCredentialHelperForAnEndpointWithTheInternalAPIIP(t *testing.T) {
	d := createDeployDockerfile(t, testGitCredentialsIPEndpoint, okteto.InternalAPI{Hostname: "okteto.okteto.example.com"})

	require.Contains(t, d, "RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true")
	require.Contains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
}

func TestDockerfileWithGitCredentialHelperForAnIPv6InternalAPIIP(t *testing.T) {
	d := createDeployDockerfile(t, testGitCredentialsEndpoint, okteto.InternalAPI{IP: "fd00::1"})

	require.Contains(t, d, "RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true")
	require.Contains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
}

func TestDockerfileWithGitCredentialHelperForAnEndpointWithAnIPv6InternalAPIIP(t *testing.T) {
	d := createDeployDockerfile(t, "https://[fd00::1]:8443/internal/git/credentials", okteto.InternalAPI{Hostname: "okteto.okteto.example.com"})

	require.Contains(t, d, "RUN /okteto/bin/okteto git-credential install --system --log-output=plain || true")
	require.Contains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
}

func TestDockerfileWithoutInternalAPIHostnameForAnEndpointWithTheInternalAPIIP(t *testing.T) {
	d := createDeployDockerfile(t, testGitCredentialsIPEndpoint, okteto.InternalAPI{IP: "10.20.30.40"})

	require.NotContains(t, d, "git-credential")
	require.NotContains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
	require.Contains(t, d, "RUN /okteto/bin/okteto registrytoken install --force --log-output=json")
}

func TestDockerfileWithoutAnHTTPSGitCredentialsEndpoint(t *testing.T) {
	d := createDeployDockerfile(t, "http://okteto-internal-api.okteto.example.com:8080/internal/git/credentials", okteto.InternalAPI{IP: "10.20.30.40"})

	require.NotContains(t, d, "git-credential")
	require.NotContains(t, d, constants.OktetoGitCredentialsEndpointEnvVar)
}

// createDeployDockerfile returns the Dockerfile that a remote deploy generates with the given Git credentials
// endpoint, internal IP of the API and hostname of the internal API
func createDeployDockerfile(t *testing.T, gitCredentialsEndpoint string, api okteto.InternalAPI) string {
	t.Helper()
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		getEnviron: func() []string {
			return []string{}
		},
		ioCtrl:             io.NewIOController(),
		generateSocketName: fakeNameGenerator{name: "okteto-socket.sock"}.GenerateName,
	}

	dockerfileName, err := rdc.createDockerfile("/test", &Params{
		DockerfileName:         "Dockerfile.deploy",
		Command:                "deploy",
		Manifest:               &model.Manifest{Name: "test-manifest"},
		GitCredentialsEndpoint: gitCredentialsEndpoint,
		InternalAPIIP:          api.IP,
		InternalAPIHostname:    api.Hostname,
	})

	require.NoError(t, err)
	d, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)
	return string(d)
}

// envFromDockerfile returns the value BuildKit gives to each ENV instruction of the Dockerfile
func envFromDockerfile(t *testing.T, dockerfile []byte) map[string]string {
	t.Helper()
	result, err := parser.Parse(bytes.NewReader(dockerfile))
	require.NoError(t, err)
	stages, _, err := instructions.Parse(result.AST, nil)
	require.NoError(t, err)

	lex := shell.NewLex('\\')
	buildEnv := shell.EnvsFromSlice([]string{"HOME=/root"})
	env := map[string]string{}
	for _, stage := range stages {
		for _, cmd := range stage.Commands {
			envCmd, ok := cmd.(*instructions.EnvCommand)
			if !ok {
				continue
			}
			for _, kv := range envCmd.Env {
				value, _, err := lex.ProcessWord(kv.Value, buildEnv)
				require.NoError(t, err)
				env[kv.Key] = value
			}
		}
	}
	return env
}

func TestCreateDockerfileKeepsCommandSpecificEnvVarsLiteral(t *testing.T) {
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/")),
		getEnviron: func() []string {
			return []string{}
		},
		ioCtrl:             io.NewIOController(),
		generateSocketName: fakeNameGenerator{name: "okteto-socket.sock"}.GenerateName,
	}
	values := map[string]string{
		constants.OktetoOriginEnvVar:     "x\nRUN echo injected",
		constants.OktetoDeployTypeEnvVar: "$HOME ${HOME} `id` $(id)",
		constants.OktetoWorkflowIDEnvVar: `say "hi" it's C:\path`,
		constants.OktetoIsPreviewEnvVar:  "",
	}

	dockerfileName, err := rdc.createDockerfile("/test", &Params{
		BaseImage:      "alpine",
		DockerfileName: "Dockerfile",
		Command:        "deploy",
		Manifest:       &model.Manifest{Name: "test"},
		// createDockerfile quotes the map in place
		OktetoCommandSpecificEnvVars: maps.Clone(values),
	})
	require.NoError(t, err)
	dockerfile, err := afero.ReadFile(fs, dockerfileName)
	require.NoError(t, err)

	env := envFromDockerfile(t, dockerfile)
	assert.Equal(t, `x\nRUN echo injected`, env[constants.OktetoOriginEnvVar])
	assert.Equal(t, values[constants.OktetoDeployTypeEnvVar], env[constants.OktetoDeployTypeEnvVar])
	assert.Equal(t, values[constants.OktetoWorkflowIDEnvVar], env[constants.OktetoWorkflowIDEnvVar])
	assert.Equal(t, "", env[constants.OktetoIsPreviewEnvVar])
}

func TestCacheIsolationBetweenTestContexts(t *testing.T) {
	wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
	nameGenerator := fakeNameGenerator{
		name: "okteto-socket.sock",
	}
	fs := afero.NewMemMapFs()
	rdc := Runner{
		fs:                   fs,
		workingDirectoryCtrl: wdCtrl,
		getEnviron: func() []string {
			return []string{}
		},
		ioCtrl:             io.NewIOController(),
		generateSocketName: nameGenerator.GenerateName,
	}
	caches := []string{"/root/.cache", "/go/pkg/mod"}

	// Test case 1: manifest1, test1
	manifest1 := &model.Manifest{Name: "app1"}
	dockerfile1, err := rdc.createDockerfile("/test1", &Params{
		Caches:         caches,
		DockerfileName: "Dockerfile.test1",
		TestName:       "unit",
		Manifest:       manifest1,
	})
	require.NoError(t, err)

	// Test case 2: manifest1, test2 (different test context)
	dockerfile2, err := rdc.createDockerfile("/test2", &Params{
		Caches:         caches,
		DockerfileName: "Dockerfile.test2",
		TestName:       "integration",
		Manifest:       manifest1,
	})
	require.NoError(t, err)

	// Test case 3: manifest2, test1 (different manifest)
	manifest2 := &model.Manifest{Name: "app2"}
	dockerfile3, err := rdc.createDockerfile("/test3", &Params{
		Caches:         caches,
		DockerfileName: "Dockerfile.test3",
		TestName:       "unit",
		Manifest:       manifest2,
	})
	require.NoError(t, err)

	// Read all dockerfiles
	d1, err := afero.ReadFile(fs, dockerfile1)
	require.NoError(t, err)
	d2, err := afero.ReadFile(fs, dockerfile2)
	require.NoError(t, err)
	d3, err := afero.ReadFile(fs, dockerfile3)
	require.NoError(t, err)

	// Capture the actual cache IDs generated for each dockerfile
	cacheIDs1 := extractCacheIDs(string(d1), caches)
	cacheIDs2 := extractCacheIDs(string(d2), caches)
	cacheIDs3 := extractCacheIDs(string(d3), caches)

	// Verify that we found cache IDs for all cache paths
	require.Len(t, cacheIDs1, len(caches), "Dockerfile1 should have cache IDs for all cache paths")
	require.Len(t, cacheIDs2, len(caches), "Dockerfile2 should have cache IDs for all cache paths")
	require.Len(t, cacheIDs3, len(caches), "Dockerfile3 should have cache IDs for all cache paths")

	// Verify that each test context generates unique cache IDs
	for _, cache := range caches {
		id1, exists1 := cacheIDs1[cache]
		require.True(t, exists1, "Dockerfile1 should have cache ID for %s", cache)

		id2, exists2 := cacheIDs2[cache]
		require.True(t, exists2, "Dockerfile2 should have cache ID for %s", cache)

		id3, exists3 := cacheIDs3[cache]
		require.True(t, exists3, "Dockerfile3 should have cache ID for %s", cache)

		// Ensure that the cache IDs are different between contexts
		require.NotEqual(t, id1, id2, "Cache IDs should be different between test contexts for cache %s (%s vs %s)", cache, id1, id2)
		require.NotEqual(t, id1, id3, "Cache IDs should be different between manifests for cache %s (%s vs %s)", cache, id1, id3)
		require.NotEqual(t, id2, id3, "Cache IDs should be different between different manifest-test combinations for cache %s (%s vs %s)", cache, id2, id3)

		// Verify that cache IDs are non-empty and reasonable length (should be SHA256 hash prefixes)
		require.NotEmpty(t, id1, "Cache ID for dockerfile1, cache %s should not be empty", cache)
		require.NotEmpty(t, id2, "Cache ID for dockerfile2, cache %s should not be empty", cache)
		require.NotEmpty(t, id3, "Cache ID for dockerfile3, cache %s should not be empty", cache)
		require.Greater(t, len(id1), 8, "Cache ID should be more than 8 characters long")
		require.Greater(t, len(id2), 8, "Cache ID should be more than 8 characters long")
		require.Greater(t, len(id3), 8, "Cache ID should be more than 8 characters long")
	}
}

// extractCacheIDs extracts cache IDs from dockerfile content and maps them to their target paths
func extractCacheIDs(dockerfileContent string, cachePaths []string) map[string]string {
	cacheIDs := make(map[string]string)

	for _, cachePath := range cachePaths {
		// Look for pattern: --mount=type=cache,id=SOME_ID,target=CACHE_PATH
		pattern := fmt.Sprintf(`--mount=type=cache,id=([^,]+),target=%s`, regexp.QuoteMeta(cachePath))
		re := regexp.MustCompile(pattern)

		matches := re.FindStringSubmatch(dockerfileContent)
		if len(matches) > 1 {
			cacheIDs[cachePath] = matches[1]
		}
	}

	return cacheIDs
}

func TestGetExtraHosts(t *testing.T) {
	registryURL := "registry.test.dev.okteto.net"
	subdomain := "test.dev.okteto.net"
	ip := "1.2.3.4"

	var tests = []struct {
		name         string
		expected     []types.HostMap
		definedHosts []model.Host
		metadata     types.ClusterMetadata
	}{
		{
			name:     "no metadata information",
			metadata: types.ClusterMetadata{},
			expected: []types.HostMap{
				{Hostname: registryURL, IP: ip},
				{Hostname: fmt.Sprintf("kubernetes.%s", subdomain), IP: ip},
			},
		},
		{
			name: "with buildkit internal ip",
			metadata: types.ClusterMetadata{
				BuildKitInternalIP: "4.3.2.1",
			},
			expected: []types.HostMap{
				{Hostname: registryURL, IP: ip},
				{Hostname: fmt.Sprintf("kubernetes.%s", subdomain), IP: ip},
				{Hostname: fmt.Sprintf("buildkit.%s", subdomain), IP: "4.3.2.1"},
			},
		},
		{
			name: "with public domain",
			metadata: types.ClusterMetadata{
				PublicDomain: "publicdomain.dev.okteto.net",
			},
			expected: []types.HostMap{
				{Hostname: registryURL, IP: ip},
				{Hostname: fmt.Sprintf("kubernetes.%s", subdomain), IP: ip},
				{Hostname: "publicdomain.dev.okteto.net", IP: ip},
			},
		},
		{
			name: "with defined hosts",
			metadata: types.ClusterMetadata{
				PublicDomain: "publicdomain.dev.okteto.net",
			},
			definedHosts: []model.Host{
				{
					Hostname: "test.dev.okteto.net",
					IP:       ip,
				},
				{
					Hostname: "test2.dev.okteto.net",
					IP:       ip,
				},
			},
			expected: []types.HostMap{
				{Hostname: registryURL, IP: ip},
				{Hostname: fmt.Sprintf("kubernetes.%s", subdomain), IP: ip},
				{Hostname: "publicdomain.dev.okteto.net", IP: ip},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			extraHosts := getExtraHosts(registryURL, subdomain, ip, tt.metadata)

			assert.EqualValues(t, tt.expected, extraHosts)
		})
	}
}

func TestGetContextPath(t *testing.T) {
	cwd := filepath.Clean("/path/to/current/directory")

	rd := Runner{
		fs: afero.NewMemMapFs(),
	}

	t.Run("Manifest path is empty", func(t *testing.T) {
		expected := cwd
		result := rd.getContextPath(cwd, "")
		assert.Equal(t, expected, result)
	})

	t.Run("Manifest path is an absolute path and directory", func(t *testing.T) {
		manifestPath := filepath.Clean("/path/to/current/directory")
		expected := manifestPath
		rd.fs = afero.NewMemMapFs()
		rd.fs.MkdirAll(manifestPath, 0755)
		result := rd.getContextPath(cwd, manifestPath)
		assert.Equal(t, expected, result)
	})

	t.Run("Manifest path is a file and absolute path", func(t *testing.T) {
		manifestPath := filepath.Clean("/path/to/current/directory/file.yaml")
		expected := filepath.Clean("/path/to/current/directory")
		rd.fs = afero.NewMemMapFs()
		rd.fs.MkdirAll(expected, 0755)
		rd.fs.Create(manifestPath)
		result := rd.getContextPath(cwd, manifestPath)
		assert.Equal(t, expected, result)
	})

	t.Run("Manifest path is pointing to a file in the .okteto folder and absolute path", func(t *testing.T) {
		manifestPath := filepath.Clean("/path/to/current/directory/.okteto/file.yaml")
		expected := filepath.Clean("/path/to/current/directory")
		rd.fs = afero.NewMemMapFs()
		rd.fs.MkdirAll(expected, 0755)
		rd.fs.Create(manifestPath)
		result := rd.getContextPath(cwd, manifestPath)
		assert.Equal(t, expected, result)
	})

	t.Run("Manifest path does not exist", func(t *testing.T) {
		expected := cwd
		result := rd.getContextPath(cwd, "nonexistent.yaml")
		assert.Equal(t, expected, result)
	})
}

func TestGetOriginalCWD(t *testing.T) {

	t.Run("error getting the working directory", func(t *testing.T) {
		wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/"))
		wdCtrl.SetErrors(filesystem.FakeWorkingDirectoryCtrlErrors{
			Getter: assert.AnError,
		})
		_, err := GetOriginalCWD(wdCtrl, "")

		require.Error(t, err)
	})

	t.Run("with empty manifest path", func(t *testing.T) {
		wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/tmp/test"))
		result, err := GetOriginalCWD(wdCtrl, "")
		expected := filepath.Clean("/tmp/test")

		require.NoError(t, err)
		require.Equal(t, expected, result)
	})

	t.Run("with manifest path to a dir", func(t *testing.T) {
		wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/tmp/test"))
		path := filepath.Join("test", ".okteto")
		result, err := GetOriginalCWD(wdCtrl, path)

		expected := filepath.Clean("/tmp")
		require.NoError(t, err)
		require.Equal(t, expected, result)
	})

	t.Run("with manifest path to a file", func(t *testing.T) {
		wdCtrl := filesystem.NewFakeWorkingDirectoryCtrl(filepath.Clean("/tmp/test"))

		path := filepath.Join("test", "okteto.yml")
		result, err := GetOriginalCWD(wdCtrl, path)

		expected := filepath.Clean("/tmp")
		require.NoError(t, err)
		require.Equal(t, expected, result)
	})
}

func TestCreateDockerignoreFileWithFilesystem(t *testing.T) {
	dockerignoreWd := "/test/"

	type config struct {
		wd string
	}
	var tests = []struct {
		name            string
		expectedContent string
		config          config
		rules           []string
		useDeployIgnore bool
	}{
		{
			name: "dockerignore present copy .oktetodeployignore to .dockerignore without rules",
			config: config{
				wd: dockerignoreWd,
			},
			expectedContent: "test/*\n",
			useDeployIgnore: true,
		},
		{
			name: "dockerignore present copy .oktetodeployignore to .dockerignore with rules",
			config: config{
				wd: dockerignoreWd,
			},
			expectedContent: "test/*\nbackend?\nfrontend/**\n",
			rules:           []string{"backend?", "frontend/**"},
			useDeployIgnore: true,
		},
		{
			name:            "without dockerignore",
			config:          config{},
			expectedContent: "# Okteto docker ignore\n",
			useDeployIgnore: true,
		},
		{
			name: "oktetodeployignore disabled only rules are copied to .dockerignore",
			config: config{
				wd: dockerignoreWd,
			},
			expectedContent: "backend?\nfrontend/**\n",
			rules:           []string{"backend?", "frontend/**"},
			useDeployIgnore: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tempDir := t.TempDir()
			fs := afero.NewMemMapFs()

			assert.NoError(t, fs.MkdirAll(dockerignoreWd, 0755))
			assert.NoError(t, afero.WriteFile(fs, filepath.Join(dockerignoreWd, ".oktetodeployignore"), []byte("test/*"), 0644))

			err := createDockerignoreFileWithFilesystem(tt.config.wd, tempDir, tt.rules, tt.useDeployIgnore, fs)
			assert.NoError(t, err)
			b, err := afero.ReadFile(fs, filepath.Join(tempDir, ".dockerignore"))
			assert.Equal(t, tt.expectedContent, string(b))
			assert.NoError(t, err)

		})
	}
}

func TestGetOktetoPrefixEnvVars(t *testing.T) {
	expectedEnvVars := map[string]string{
		"OKTETO_ENV_VAR_1":                        "value1",
		"OKTETO_ENV_VAR_2":                        "value2",
		"OKTETO_ENV_VAR_WITHOUT_VALUE_IS_SKIPPED": "MYVALUEWITHEQUAL=INVALUE",
	}

	environ := []string{
		"OKTETO_ENV_VAR_1=value1",
		"OKTETO_ENV_VAR_2=value2",
		"NON_OKTETO_ENV_VAR=value3",
		"OKTETO_ENV_VAR_WITHOUT_VALUE_IS_SKIPPED=MYVALUEWITHEQUAL=INVALUE",
		"OKTETO_ENV_VAR_WITHOUT_VALUE_IS_SKIPPED",
	}

	prefixEnvVars := getOktetoPrefixEnvVars(environ)

	for key, value := range expectedEnvVars {
		assert.Equal(t, value, prefixEnvVars[key])
	}
}

func TestFormatEnvVarValueForDocker(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "single line",
			input:    "value",
			expected: "\"value\"",
		},
		{
			name:     "multiple lines",
			input:    "line1\nline2\nline3",
			expected: "\"line1\\nline2\\nline3\"",
		},
		{
			name:     "empty string",
			input:    "",
			expected: "\"\"",
		},
		{
			name:     "single newline",
			input:    "\n",
			expected: "\"\\n\"",
		},
		{
			name:     "trailing newline",
			input:    "line1\nline2\n",
			expected: "\"line1\\nline2\\n\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := formatEnvVarValueForDocker(tt.input)
			assert.Equal(t, tt.expected, result)
		})
	}
}
