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

package deploy

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/stretchr/testify/require"
)

// setInheritedDivert sets the env of a deploy run by the commands of a deploy with the given divert configuration,
// both in the namespace of the current context, "test"
func setInheritedDivert(t *testing.T, divert *model.DivertDeploy) {
	t.Helper()

	setInheritedDivertFromNamespace(t, divert, "test")
}

// setInheritedDivertFromNamespace sets the env of a deploy, in the namespace "test" of the current context, run by
// the commands of a deploy in the given namespace with the given divert configuration
func setInheritedDivertFromNamespace(t *testing.T, divert *model.DivertDeploy, namespace string) {
	t.Helper()

	originalStore := okteto.CurrentStore
	t.Cleanup(func() {
		okteto.CurrentStore = originalStore
	})
	okteto.CurrentStore = &okteto.ContextStore{
		CurrentContext: "test",
		Contexts:       map[string]*okteto.Context{"test": {Name: "test", Namespace: "test"}},
	}
	envVar, err := divert.InheritedEnvVar(namespace)
	require.NoError(t, err)
	name, value, _ := strings.Cut(envVar, "=")
	t.Setenv(name, value)
	t.Setenv(constants.OktetoWithinDeployCommandContextEnvVar, "true")
}

func TestInheritDivert(t *testing.T) {
	inherited := &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}
	setInheritedDivert(t, inherited)
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := inheritDivert(opts)

	require.NoError(t, err)
	require.Equal(t, inherited, opts.Manifest.Deploy.Divert)
	require.True(t, opts.inheritedDivert)
}

func TestInheritDivert_ManifestWithDivertKeepsItsOwn(t *testing.T) {
	setInheritedDivert(t, &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	})
	own := &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "web", Namespace: "qa"}},
	}
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{Divert: own}}}

	err := inheritDivert(opts)

	require.NoError(t, err)
	require.Same(t, own, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

// A deploy to another namespace, like "okteto deploy -n other", doesn't inherit the divert: the deploy that runs it
// creates no Divert resources for that namespace
func TestInheritDivert_AnotherNamespaceDoesNotInherit(t *testing.T) {
	setInheritedDivertFromNamespace(t, &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}, "other")
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := inheritDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

func TestInheritDivert_NothingToInherit(t *testing.T) {
	t.Setenv(constants.OktetoWithinDeployCommandContextEnvVar, "true")
	t.Setenv(constants.OktetoInheritedDivertEnvVar, "")
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := inheritDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

// The env var only counts for the deploys run by the commands of another deploy
func TestInheritDivert_NotWithinADeploy(t *testing.T) {
	setInheritedDivert(t, &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	})
	t.Setenv(constants.OktetoWithinDeployCommandContextEnvVar, "")
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := inheritDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

func TestInheritDivert_InvalidEnvVar(t *testing.T) {
	t.Setenv(constants.OktetoWithinDeployCommandContextEnvVar, "true")
	t.Setenv(constants.OktetoInheritedDivertEnvVar, "not base64!")
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := inheritDivert(opts)

	require.ErrorContains(t, err, constants.OktetoInheritedDivertEnvVar)
	require.Nil(t, opts.Manifest.Deploy.Divert)
}

func TestSetDivert_NoDivertIgnoresTheManifestSection(t *testing.T) {
	opts := &Options{
		NoDivert: true,
		Manifest: &model.Manifest{Deploy: &model.DeployInfo{Divert: &model.DivertDeploy{
			Driver:   constants.OktetoDivertGatewayAPIDriver,
			Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
		}}},
	}

	err := setDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

func TestSetDivert_NoDivertDoesNotInherit(t *testing.T) {
	setInheritedDivert(t, &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	})
	opts := &Options{NoDivert: true, Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := setDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.False(t, opts.inheritedDivert)
}

func TestSetDivert_NoDivertWithoutDeploySection(t *testing.T) {
	opts := &Options{NoDivert: true, Manifest: &model.Manifest{}}

	err := setDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy)
}

func TestSetDivert_InheritsByDefault(t *testing.T) {
	inherited := &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	}
	setInheritedDivert(t, inherited)
	opts := &Options{Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := setDivert(opts)

	require.NoError(t, err)
	require.Equal(t, inherited, opts.Manifest.Deploy.Divert)
	require.True(t, opts.inheritedDivert)
}

// The okteto deploys run by the commands of a deploy with --divert=false don't inherit the divert of the deploy that runs
// it either
func TestSetDivert_NoDivertUnsetsTheInheritedDivert(t *testing.T) {
	setInheritedDivert(t, &model.DivertDeploy{
		Driver:   constants.OktetoDivertGatewayAPIDriver,
		Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
	})
	opts := &Options{NoDivert: true, Manifest: &model.Manifest{Deploy: &model.DeployInfo{}}}

	err := setDivert(opts)

	require.NoError(t, err)
	_, isSet := os.LookupEnv(constants.OktetoInheritedDivertEnvVar)
	require.False(t, isSet)
}

// A deploy run by the commands of a deploy with --divert=false ignores its own divert configuration too
func TestSetDivert_DivertDisabledByTheDeployThatRunsThisOne(t *testing.T) {
	t.Setenv(constants.OktetoDivertEnvVar, "false")
	opts := &Options{
		Manifest: &model.Manifest{Deploy: &model.DeployInfo{Divert: &model.DivertDeploy{
			Driver:   constants.OktetoDivertGatewayAPIDriver,
			Services: []model.DivertService{{Name: "api", Namespace: "staging"}},
		}}},
	}

	err := setDivert(opts)

	require.NoError(t, err)
	require.Nil(t, opts.Manifest.Deploy.Divert)
	require.True(t, opts.NoDivert)
}

func TestDeployDivertFlagIsEnabledByDefault(t *testing.T) {
	cmd := Deploy(context.Background(), nil, nil, nil, nil)

	flag := cmd.Flag("divert")
	require.NotNil(t, flag)
	require.Equal(t, "true", flag.DefValue)
	require.Nil(t, cmd.Flag("no-divert"))
}
