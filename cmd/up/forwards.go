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
	"errors"
	"fmt"
	"net"
	"slices"
	"time"

	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	forwardk8s "github.com/okteto/okteto/pkg/k8s/forward"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model/forward"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/okteto/okteto/pkg/ssh"
	"github.com/okteto/okteto/pkg/syncthing"
)

// addToForwarderTimeout is how long addToForwarder retries creating the local ports before giving up
const addToForwarderTimeout = 10 * time.Second

func (up *upContext) forwards(ctx context.Context) error {
	msg := "Configuring SSH tunnel to your development container..."
	if up.Dev.IsHybridModeEnabled() {
		msg = "Configuring reverse tunnel to your development environment..."
	}
	oktetoLog.Spinner(msg)
	oktetoLog.StartSpinner()
	defer oktetoLog.StopSpinner()

	if up.Dev.RemoteModeEnabled() {
		return up.sshForwards(ctx)
	}

	k8sClient, restConfig, err := up.K8sClientProvider.Provide(okteto.GetContext().Cfg)
	if err != nil {
		return err
	}

	oktetoLog.Infof("starting port forwards")
	up.Forwarder = forwardk8s.NewPortForwardManager(ctx, up.Dev.Interface, restConfig, k8sClient, up.Namespace)

	for idx, f := range up.Dev.Forward {
		if f.Labels != nil {
			forwardWithServiceName, err := up.Forwarder.TransformLabelsToServiceName(f)
			if err != nil {
				return err
			}
			up.Dev.Forward[idx] = forwardWithServiceName
			f = forwardWithServiceName
		}
		if err := up.Forwarder.Add(f); err != nil {
			return err
		}
	}

	if err := up.Forwarder.Add(forward.Forward{Local: up.Sy.RemotePort, Remote: syncthing.ClusterPort}); err != nil {
		return err
	}

	if err := up.Forwarder.Add(forward.Forward{Local: up.Sy.RemoteGUIPort, Remote: syncthing.GUIPort}); err != nil {
		return err
	}

	err = up.Forwarder.Start(up.Pod.Name, up.Namespace)
	if err != nil {
		return err
	}

	up.startGlobalForwards(ctx)

	return nil
}

func (up *upContext) sshForwards(ctx context.Context) error {
	k8sClient, restConfig, err := up.K8sClientProvider.Provide(okteto.GetContext().Cfg)
	if err != nil {
		return err
	}

	// assign the SSH tunnel port right before creating the forward, to minimize
	// the window between choosing a free port and binding it. If it is already
	// assigned (user-pinned or a previous connection), the same port is reused.
	up.Dev.AssignRemotePort()

	oktetoLog.Infof("starting SSH port forwards")
	f := forwardk8s.NewPortForwardManager(ctx, up.Dev.Interface, restConfig, k8sClient, up.Namespace)
	if err := f.Add(forward.Forward{Local: up.Dev.RemotePort, Remote: up.Dev.SSHServerPort}); err != nil {
		return err
	}

	// Use an explicit host. Dialing ":port" targets 0.0.0.0 and breaks SSH
	// handshakes on some platforms (e.g. macOS with a VPN default route).
	sshAddr := net.JoinHostPort(up.Dev.Interface, fmt.Sprintf("%d", up.Dev.RemotePort))
	up.Forwarder = ssh.NewForwardManager(ctx, sshAddr, up.Dev.Interface, "0.0.0.0", f, up.Namespace)
	if err := up.Forwarder.Add(forward.Forward{Local: up.Sy.RemotePort, Remote: syncthing.ClusterPort}); err != nil {
		return err
	}

	if err := up.Forwarder.Add(forward.Forward{Local: up.Sy.RemoteGUIPort, Remote: syncthing.GUIPort}); err != nil {
		return err
	}

	if err := addToForwarder(up); err != nil {
		return err
	}

	err = up.Forwarder.Start(up.Pod.Name, up.Namespace)
	if err != nil {
		return err
	}

	if err := ssh.AddEntry(up.Dev.Name, up.Dev.Interface, up.Dev.RemotePort); err != nil {
		oktetoLog.Infof("failed to add entry to your SSH config file: %s", err)
		return fmt.Errorf("failed to add entry to your SSH config file")
	}

	up.startGlobalForwards(ctx)

	return nil
}

func addToForwarder(up *upContext) error {
	ticker := time.NewTicker(1 * time.Second)
	to := time.NewTicker(addToForwarderTimeout)
	var forwardErr error
	alreadyAdded := map[int]bool{}
	for {
		select {
		case <-ticker.C:
			forwardErr = nil

			for idx, f := range up.Dev.Forward {
				if _, ok := alreadyAdded[f.Local]; ok {
					continue
				}
				if f.Labels != nil {
					forwardWithServiceName, err := up.Forwarder.TransformLabelsToServiceName(f)
					if err != nil {
						oktetoLog.Infof("could not create forward port: %s", err)
						forwardErr = err
						continue
					}
					up.Dev.Forward[idx] = forwardWithServiceName
					f = forwardWithServiceName
					alreadyAdded[f.Local] = true
				}
				if err := up.Forwarder.Add(f); err != nil {
					oktetoLog.Infof("could not create forward port: %s", err)
					forwardErr = err
					continue
				}
				alreadyAdded[f.Local] = true
			}
			if forwardErr != nil {
				continue
			}

			for _, r := range up.Dev.Reverse {
				if _, ok := alreadyAdded[r.Local]; ok {
					continue
				}
				if err := up.Forwarder.AddReverse(r); err != nil {
					oktetoLog.Infof("could not create reverse port: %s", err)
					forwardErr = err
					continue
				}
				alreadyAdded[r.Local] = true
			}

			if forwardErr != nil {
				continue
			}
			return nil
		case <-to.C:
			if forwardErr != nil {
				return forwardErr
			}
			return fmt.Errorf("could not create local ports after %s", addToForwarderTimeout)
		}
	}
}

// startGlobalForwards opens the global forwards in the background. Every activation creates a new forwarder, so the
// forwards already added are tracked per activation: tracking them in the manifest would leave the ports closed after
// a reconnection.
func (up *upContext) startGlobalForwards(ctx context.Context) {
	pending := slices.Clone(up.Manifest.GlobalForward)
	if !isNeededGlobalForwarder(pending) {
		return
	}

	status := make(chan error, 1)
	up.GlobalForwarderStatus = status
	// up.success is only true at this point if the development container was already running before this activation
	isReconnection := up.success
	go up.setGlobalForwardsIfRequiredLoop(ctx, up.Forwarder, pending, isReconnection, status)
}

func (up *upContext) setGlobalForwardsIfRequiredLoop(ctx context.Context, fw forwarder, pending []forward.GlobalForward, isReconnection bool, status chan<- error) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for isNeededGlobalForwarder(pending) {
		select {
		case <-ticker.C:
			if err := addGlobalForwards(up, fw, pending, isReconnection); err != nil {
				status <- err
				return
			}

			if err := fw.StartGlobalForwarding(); err != nil {
				status <- err
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func isNeededGlobalForwarder(globalForwards []forward.GlobalForward) bool {
	for _, f := range globalForwards {
		if !f.IsAdded {
			return true
		}
	}

	return false
}

// addGlobalForwards adds the pending global forwards to the forwarder. The ones whose local port is taken stay pending.
// Any other error is returned, unless it is a reconnection: a session that was already working must not finish because
// of a global forward, so the forward stays pending too
func addGlobalForwards(up *upContext, fw forwarder, pending []forward.GlobalForward, isReconnection bool) error {
	for idx := range pending {
		if pending[idx].IsAdded {
			continue
		}

		err := addGlobalForward(up, fw, idx, pending[idx])
		if err == nil {
			pending[idx].IsAdded = true
			continue
		}
		if errors.Is(err, oktetoErrors.ErrPortAlreadyAllocated) {
			continue
		}
		if !isReconnection {
			return err
		}
		oktetoLog.Infof("could not add global forward '%s' after reconnecting, retrying: %s", pending[idx].String(), err)
	}

	return nil
}

func addGlobalForward(up *upContext, fw forwarder, idx int, gf forward.GlobalForward) error {
	f := forward.Forward{
		Local:       gf.Local,
		Remote:      gf.Remote,
		Service:     true,
		IsGlobal:    true,
		ServiceName: gf.ServiceName,
		Labels:      gf.Labels,
	}

	if gf.Labels != nil {
		forwardWithServiceName, err := fw.TransformLabelsToServiceName(f)
		if err != nil {
			return err
		}
		up.Manifest.GlobalForward[idx].ServiceName = forwardWithServiceName.ServiceName
		f = forwardWithServiceName
	}

	return fw.Add(f)
}
