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

package up

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/okteto/okteto/internal/test"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/model/forward"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/ssh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeGlobalForwarder records the global forwards added to it. The first call to Add for a local port in addErrs, and
// the first service lookup if lookupErr is set, return an error
type fakeGlobalForwarder struct {
	forwarder
	added     chan forward.Forward
	addErrs   map[int]error
	lookupErr error
}

func newFakeGlobalForwarder() *fakeGlobalForwarder {
	return &fakeGlobalForwarder{
		added:   make(chan forward.Forward, 10),
		addErrs: map[int]error{},
	}
}

func (f *fakeGlobalForwarder) Add(fwd forward.Forward) error {
	if err, ok := f.addErrs[fwd.Local]; ok {
		delete(f.addErrs, fwd.Local)
		return err
	}
	f.added <- fwd
	return nil
}

func (f *fakeGlobalForwarder) TransformLabelsToServiceName(fwd forward.Forward) (forward.Forward, error) {
	if err := f.lookupErr; err != nil {
		f.lookupErr = nil
		return fwd, err
	}
	fwd.ServiceName = "found-by-label"
	return fwd, nil
}

func (*fakeGlobalForwarder) StartGlobalForwarding() error {
	return nil
}

func requireGlobalForwardAdded(t *testing.T, f *fakeGlobalForwarder, expected forward.Forward) {
	t.Helper()
	select {
	case got := <-f.added:
		require.Equal(t, expected, got)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the global forward was not added")
	}
}

func requireGlobalForwardError(t *testing.T, up *upContext, expected error) {
	t.Helper()
	select {
	case err := <-up.GlobalForwarderStatus:
		require.ErrorIs(t, err, expected)
	case <-time.After(10 * time.Second):
		require.FailNow(t, "the error was not returned")
	}
}

func TestGlobalForwarderStartsWhenRequired(t *testing.T) {
	t.Parallel()
	var tests = []struct {
		name             string
		globalFwdSection []forward.GlobalForward
		expectedAnswer   bool
	}{
		{
			name: "is needed global forwarding",
			globalFwdSection: []forward.GlobalForward{
				{
					Local:  8080,
					Remote: 8080,
				},
			},
			expectedAnswer: true,
		},
		{
			name:             "not needed global forwarding",
			globalFwdSection: []forward.GlobalForward{},
			expectedAnswer:   false,
		},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			answer := isNeededGlobalForwarder(tt.globalFwdSection)
			assert.Equal(t, answer, tt.expectedAnswer)
		})
	}
}

func TestGlobalForwarderAddsProperlyPortsToForward(t *testing.T) {
	f := ssh.NewForwardManager(context.Background(), ":8080", "0.0.0.0", "0.0.0.0", nil, "test")

	var tests = []struct {
		upContext   *upContext
		name        string
		expectedErr bool
	}{
		{
			name: "add one global forwarder",
			upContext: &upContext{
				Manifest: &model.Manifest{
					GlobalForward: []forward.GlobalForward{
						{
							Local:  8080,
							Remote: 8080,
						},
					},
				},
				Forwarder: f,
			},
			expectedErr: false,
		},
		{
			name: "add two global forwarders",
			upContext: &upContext{
				Manifest: &model.Manifest{
					GlobalForward: []forward.GlobalForward{
						{
							Local:       8081,
							ServiceName: "api",
							Remote:      8080,
						},
						{
							Local:  8082,
							Remote: 8080,
						},
					},
				},
				Forwarder: f,
			},
			expectedErr: false,
		},
		{
			name: "add no global forwarders",
			upContext: &upContext{
				Manifest: &model.Manifest{
					GlobalForward: []forward.GlobalForward{},
				},
				Forwarder: f,
			},
			expectedErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := addGlobalForwards(tt.upContext, tt.upContext.Forwarder, tt.upContext.Manifest.GlobalForward, false)
			if !tt.expectedErr {
				assert.Nil(t, err)
			} else {
				assert.NotNil(t, err)
			}
		})
	}
}

func TestForwards(t *testing.T) {
	tt := []struct {
		clientProvider         okteto.K8sClientProvider
		expected               error
		name                   string
		OktetoExecuteSSHEnvVar string
	}{
		{
			name:                   "fakeClientProvider error",
			OktetoExecuteSSHEnvVar: "false",
			clientProvider: &test.FakeK8sProvider{
				ErrProvide: assert.AnError,
			},
			expected: assert.AnError,
		},
		{
			name:                   "duplicated forward port",
			OktetoExecuteSSHEnvVar: "false",
			clientProvider:         test.NewFakeK8sProvider(),
			expected:               fmt.Errorf("port %d is listed multiple times, please check your configuration", 8080),
		},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			up := &upContext{
				Dev: &model.Dev{
					Forward: []forward.Forward{
						{
							Local:  8080,
							Remote: 8080,
						},
						{
							Local:  8080,
							Remote: 8080,
						},
					},
				},
				K8sClientProvider: tc.clientProvider,
			}
			t.Setenv(model.OktetoExecuteSSHEnvVar, tc.OktetoExecuteSSHEnvVar)
			err := up.forwards(context.Background())
			assert.Equal(t, tc.expected, err)
		})
	}
}

func TestSSHForwards(t *testing.T) {
	tt := []struct {
		clientProvider okteto.K8sClientProvider
		expected       error
		name           string
	}{
		{
			name: "fakeClientProvider error",
			clientProvider: &test.FakeK8sProvider{
				ErrProvide: assert.AnError,
			},
			expected: assert.AnError,
		},
	}
	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			up := &upContext{
				Dev: &model.Dev{
					Forward: []forward.Forward{
						{
							Local:  8080,
							Remote: 8080,
						},
						{
							Local:  8080,
							Remote: 8080,
						},
					},
				},
				K8sClientProvider: tc.clientProvider,
			}
			err := up.sshForwards(context.Background())
			assert.ErrorIs(t, tc.expected, err)
		})
	}
}

func TestGlobalForwardsAreAddedAgainAfterReconnecting(t *testing.T) {
	t.Parallel()
	up := &upContext{
		Manifest: &model.Manifest{
			GlobalForward: []forward.GlobalForward{{Local: 8091, Remote: 8080, ServiceName: "api"}},
		},
	}
	expected := forward.Forward{Local: 8091, Remote: 8080, ServiceName: "api", Service: true, IsGlobal: true}

	firstForwarder := newFakeGlobalForwarder()
	up.Forwarder = firstForwarder
	ctx, cancel := context.WithCancel(context.Background())
	up.startGlobalForwards(ctx)
	requireGlobalForwardAdded(t, firstForwarder, expected)
	cancel()

	// a reconnection activates the development container again, with a new context and a new forwarder
	secondForwarder := newFakeGlobalForwarder()
	up.Forwarder = secondForwarder
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	up.startGlobalForwards(ctx)
	requireGlobalForwardAdded(t, secondForwarder, expected)
}

func TestGlobalForwardIsAddedOnceItsPortIsReleased(t *testing.T) {
	t.Parallel()
	f := newFakeGlobalForwarder()
	f.addErrs[8091] = oktetoErrors.ErrPortAlreadyAllocated
	up := &upContext{
		Manifest: &model.Manifest{
			GlobalForward: []forward.GlobalForward{{Local: 8091, Remote: 8080, ServiceName: "api"}},
		},
		Forwarder: f,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	up.startGlobalForwards(ctx)

	requireGlobalForwardAdded(t, f, forward.Forward{Local: 8091, Remote: 8080, ServiceName: "api", Service: true, IsGlobal: true})
	require.Empty(t, up.GlobalForwarderStatus)
}

func TestGlobalForwardErrorsAreRetriedAfterReconnecting(t *testing.T) {
	t.Parallel()
	labels := map[string]string{"app": "api"}
	f := newFakeGlobalForwarder()
	f.lookupErr = assert.AnError
	f.addErrs[890] = assert.AnError
	up := &upContext{
		Manifest: &model.Manifest{
			GlobalForward: []forward.GlobalForward{
				{Local: 8091, Remote: 8080, Labels: labels},
				{Local: 890, Remote: 8080, ServiceName: "web"},
				{Local: 8092, Remote: 8080, ServiceName: "db"},
			},
		},
		Forwarder: f,
		success:   true,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	up.startGlobalForwards(ctx)

	// the forward without errors doesn't wait for the ones that fail
	requireGlobalForwardAdded(t, f, forward.Forward{Local: 8092, Remote: 8080, ServiceName: "db", Service: true, IsGlobal: true})
	requireGlobalForwardAdded(t, f, forward.Forward{Local: 8091, Remote: 8080, ServiceName: "found-by-label", Labels: labels, Service: true, IsGlobal: true})
	requireGlobalForwardAdded(t, f, forward.Forward{Local: 890, Remote: 8080, ServiceName: "web", Service: true, IsGlobal: true})
	require.Empty(t, up.GlobalForwarderStatus)
}

func TestGlobalForwardErrorsAreReturnedOnTheFirstActivation(t *testing.T) {
	t.Parallel()
	failingLookup := newFakeGlobalForwarder()
	failingLookup.lookupErr = assert.AnError
	failingAdd := newFakeGlobalForwarder()
	failingAdd.addErrs[890] = assert.AnError

	tests := []struct {
		name          string
		forwarder     *fakeGlobalForwarder
		globalForward forward.GlobalForward
	}{
		{
			name:          "no service with the labels",
			forwarder:     failingLookup,
			globalForward: forward.GlobalForward{Local: 8091, Remote: 8080, Labels: map[string]string{"app": "api"}},
		},
		{
			name:          "privileged port",
			forwarder:     failingAdd,
			globalForward: forward.GlobalForward{Local: 890, Remote: 8080, ServiceName: "api"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			up := &upContext{
				Manifest:  &model.Manifest{GlobalForward: []forward.GlobalForward{tt.globalForward}},
				Forwarder: tt.forwarder,
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			up.startGlobalForwards(ctx)

			requireGlobalForwardError(t, up, assert.AnError)
			require.Empty(t, tt.forwarder.added)
		})
	}
}
