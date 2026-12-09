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

package types

import "github.com/okteto/okteto/pkg/model"

// BuildSshSession is a reference to an ssh session which translates to a
// --mount=type=ssh,id={id} argument in a buildkit run.
// More info here: https://github.com/moby/buildkit/blob/master/frontend/dockerfile/docs/reference.md#run---mounttypessh
type BuildSshSession struct {
	// Id is the name of the key for the mount. Defaults to "default"
	Id string
	// Target is the path to the ssh-agent socket or to a *.pem file to mount
	Target string
}

type HostMap struct {
	Hostname string
	IP       string
}

// BuildOptions define the options available for build
type BuildOptions struct {
	Manifest *model.Manifest
	// LocalOutputPath sets for remote operation the root path to where the
	// exported files are written to
	LocalOutputPath string
	File            string
	// OriginalDockerfile is the user-facing Dockerfile path before translation
	// (e.g., "api/Dockerfile" instead of "/Users/.../.okteto/.dockerfile/buildkit-123")
	OriginalDockerfile string
	OutputMode         string
	Path               string
	Platform           string
	Tag                string
	Target             string
	Namespace          string
	K8sContext         string
	BuildArgs          []string
	Secrets            []string
	// RawSecrets have the format of Secrets, but they reach BuildKit as they are: their files aren't copied and their
	// content isn't expanded, so BuildKit reads each file when a RUN mounts it. They are for files that change while
	// the build runs, like a short-lived token
	RawSecrets []string
	// InMemorySecrets are build secrets by id, served to BuildKit straight from memory: never written to a file or the
	// environment
	InMemorySecrets map[string][]byte
	ExportCache     []string
	// CommandArgs comes from the user input on the command
	CommandArgs  []string
	SshSessions  []BuildSshSession
	ExtraHosts   []HostMap
	CacheFrom    []string
	NoCache      bool
	EnableStages bool
}
