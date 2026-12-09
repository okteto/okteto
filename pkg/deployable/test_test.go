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

package deployable

import (
	"context"
	"testing"

	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

func TestRunTestMasksCommandOutput(t *testing.T) {
	setFakeOktetoContext(t)
	out := captureLogOutput(t)
	oktetoLog.AddMaskedWord("platform-secret")

	runner := &TestRunner{
		Executor: printingExecutor{output: "token: platform-secret"},
		Fs:       afero.NewMemMapFs(),
	}
	err := runner.RunTest(context.Background(), TestParameters{
		Deployable: Entity{
			Commands: []model.DeployCommand{{Name: "print", Command: "print"}},
		},
	})

	require.NoError(t, err)
	assert.Contains(t, out.String(), "token: ***")
	assert.NotContains(t, out.String(), "platform-secret")
}

func TestRunTestMasksContextValues(t *testing.T) {
	setFakeOktetoContext(t)
	okteto.GetContext().Token = "context-value-0123"
	okteto.GetContext().Cfg = &clientcmdapi.Config{
		AuthInfos: map[string]*clientcmdapi.AuthInfo{"test": {Token: "cluster-value-4567"}},
	}
	out := captureLogOutput(t)

	runner := &TestRunner{
		Executor: printingExecutor{output: "values: context-value-0123 cluster-value-4567"},
		Fs:       afero.NewMemMapFs(),
	}
	// a canceled context keeps the platform environment request off the network
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runner.RunTest(ctx, TestParameters{
		Deployable: Entity{
			Commands: []model.DeployCommand{{Name: "print", Command: "print"}},
		},
	})

	require.NoError(t, err)
	assert.Contains(t, out.String(), "values: *** ***")
}

func TestTestRunner(t *testing.T) {
	setFakeOktetoContext(t)

	executor := &fakeExecutor{}
	runner := TestRunner{
		Executor: executor,
		Fs:       afero.NewMemMapFs(),
	}

	cmd1 := model.DeployCommand{
		Name:    "run command",
		Command: "echo this_is_my_command",
	}

	expectedVars := []string{
		"DEPLOY_ENV_1=deploy1",
		"DEPLOY_ENV_2=deploy2",
	}
	executor.On("Execute", cmd1, expectedVars).Return(nil).Once()

	err := runner.RunTest(context.Background(), TestParameters{
		Name:      "test",
		Namespace: "ns",
		Deployable: Entity{
			Commands: []model.DeployCommand{cmd1},
		},
		Variables: expectedVars,
	})

	require.NoError(t, err)
	require.True(t, executor.AssertExpectations(t))
}
