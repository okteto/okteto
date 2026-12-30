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
	"testing/synctest"
	"time"

	"github.com/okteto/okteto/internal/test"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/model/forward"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/ssh"
	"github.com/stretchr/testify/assert"
)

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
			err := addGlobalForwards(tt.upContext)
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

// fakeForwarder records when each port is added and fails the first attempts of the given ports
type fakeForwarder struct {
	forwarder
	failures map[int]int
	start    time.Time
	calls    map[int][]time.Duration
}

func (f *fakeForwarder) add(port int) error {
	f.calls[port] = append(f.calls[port], time.Since(f.start))
	if len(f.calls[port]) <= f.failures[port] {
		return fmt.Errorf("port %d is already allocated", port)
	}
	return nil
}

func (f *fakeForwarder) Add(fwd forward.Forward) error    { return f.add(fwd.Local) }
func (f *fakeForwarder) AddReverse(r model.Reverse) error { return f.add(r.Local) }

func (*fakeForwarder) TransformLabelsToServiceName(fwd forward.Forward) (forward.Forward, error) {
	fwd.ServiceName = "svc"
	return fwd, nil
}

func TestAddToForwarderRetriesPortsSelectedByLabels(t *testing.T) {
	tests := []struct {
		name        string
		failures    int
		expectedErr bool
	}{
		{
			name:     "adds the port once it is free",
			failures: 1,
		},
		{
			name:        "fails if the port is never free",
			failures:    100,
			expectedErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeForwarder{failures: map[int]int{8080: tt.failures}, start: time.Now(), calls: map[int][]time.Duration{}}
				up := &upContext{
					Forwarder: f,
					Dev: &model.Dev{
						Forward: []forward.Forward{{Local: 8080, Remote: 8080, Labels: map[string]string{"app": "api"}}},
					},
				}

				err := addToForwarder(up)

				if tt.expectedErr {
					assert.Error(t, err)
					return
				}
				assert.NoError(t, err)
				assert.Len(t, f.calls[8080], tt.failures+1)
			})
		})
	}
}

func TestAddToForwarderTiming(t *testing.T) {
	tests := []struct {
		failures    map[int]int
		expected    map[int][]time.Duration
		name        string
		elapsed     time.Duration
		expectedErr bool
	}{
		{
			name:     "adds the ports without waiting",
			expected: map[int][]time.Duration{8080: {0}, 8081: {0}, 9000: {0}},
		},
		{
			name:     "retries only the failed port",
			failures: map[int]int{8081: 2},
			expected: map[int][]time.Duration{8080: {0}, 8081: {0, time.Second, 2 * time.Second}, 9000: {2 * time.Second}},
			elapsed:  2 * time.Second,
		},
		{
			name:        "gives up after the timeout",
			failures:    map[int]int{8080: 100},
			elapsed:     addToForwarderTimeout,
			expectedErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &fakeForwarder{failures: tt.failures, start: time.Now(), calls: map[int][]time.Duration{}}
				up := &upContext{
					Forwarder: f,
					Dev: &model.Dev{
						Forward: []forward.Forward{{Local: 8080, Remote: 8080}, {Local: 8081, Remote: 8081}},
						Reverse: []model.Reverse{{Local: 9000, Remote: 9000}},
					},
				}

				err := addToForwarder(up)

				assert.Equal(t, tt.elapsed, time.Since(f.start))
				if tt.expectedErr {
					assert.Error(t, err)
					return
				}
				assert.NoError(t, err)
				assert.Equal(t, tt.expected, f.calls)
			})
		})
	}
}
