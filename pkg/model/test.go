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

package model

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/okteto/okteto/pkg/env"
)

type Test struct {
	Image               string        `yaml:"image,omitempty"`
	Context             string        `yaml:"context,omitempty"`
	Commands            []TestCommand `yaml:"commands,omitempty"`
	DependsOn           []string      `yaml:"depends_on,omitempty"`
	Profiles            []string      `yaml:"profiles,omitempty"`
	Caches              []TestCache   `yaml:"caches,omitempty"`
	Artifacts           []Artifact    `yaml:"artifacts,omitempty"`
	Hosts               []Host        `yaml:"hosts,omitempty"`
	SkipIfNoFileChanges bool          `yaml:"skipIfNoFileChanges,omitempty"`
	// User is the user the commands run as, such as in the USER of a Dockerfile. When it's empty, they run as the user
	// of the image
	User string `yaml:"user,omitempty"`
}

type Host struct {
	Hostname string `yaml:"hostname,omitempty"`
	IP       string `yaml:"ip,omitempty"`
}

var (
	ErrNoTestsDefined = fmt.Errorf("no tests defined")

	ErrHostMalformed   = fmt.Errorf("host is malformed")
	ErrInvalidHostName = fmt.Errorf("invalid hostname")
	ErrInvalidIp       = fmt.Errorf("invalid ip")

	ErrInvalidTestUser = fmt.Errorf("user cannot contain spaces")

	// profileNameRegex is the format of the profile names, the same as in Docker Compose
	// but also allowing single-character names. It keeps commas out of the names, as the
	// OKTETO_PROFILES environment variable is a comma-separated list of profiles
	profileNameRegex = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
)

func (test ManifestTests) Validate() error {
	if test == nil {
		return ErrNoTestsDefined
	}

	if len(test) == 0 {
		return ErrNoTestsDefined
	}

	for k, t := range test {
		if t == nil || len(t.Commands) == 0 {
			return fmt.Errorf("test '%s' is invalid: no commands defined", k)
		}
		for _, profile := range t.Profiles {
			if !profileNameRegex.MatchString(profile) {
				return fmt.Errorf("test '%s' is invalid: profile '%s' must start with a letter or a number and only contain letters, numbers, '_', '.' or '-'", k, profile)
			}
		}
		if strings.ContainsAny(t.User, " \t\r\n") {
			return fmt.Errorf("test '%s' is invalid: %w", k, ErrInvalidTestUser)
		}
		for _, cache := range t.Caches {
			if err := cache.validate(); err != nil {
				return fmt.Errorf("test '%s' is invalid: %w", k, err)
			}
		}
	}
	return nil
}

func (test *Test) expandEnvVars() error {
	var err error
	if len(test.Image) > 0 {
		test.Image, err = env.ExpandEnv(test.Image)
		if err != nil {
			return err
		}
	}
	test.User, err = env.ExpandEnv(test.User)
	return err
}

func (t *Test) UnmarshalYAML(unmarshal func(interface{}) error) error {
	type testAlias Test
	var tt testAlias
	err := unmarshal(&tt)
	if err != nil {
		return err
	}
	if tt.Context == "" {
		tt.Context = "."
	}
	*t = Test(tt)
	return nil
}

type TestCommand struct {
	Name    string `yaml:"name,omitempty"`
	Command string `yaml:"command,omitempty"`
}

func (t *TestCommand) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var command string
	err := unmarshal(&command)
	if err == nil {
		t.Command = command
		t.Name = command
		return nil
	}

	// prevent recursion
	type testCommandAlias TestCommand
	var extendedCommand testCommandAlias
	err = unmarshal(&extendedCommand)
	if err != nil {
		return err
	}
	*t = TestCommand(extendedCommand)
	return nil
}

func (h *Host) UnmarshalYAML(unmarshal func(interface{}) error) error {
	numberOfHostFields := 2
	var hostnameIP string
	err := unmarshal(&hostnameIP)
	if err == nil {
		hostnameIPExpanded, err := env.ExpandEnv(hostnameIP)
		if err != nil {
			return err
		}
		splittedHostNameIP := strings.SplitN(hostnameIPExpanded, ":", numberOfHostFields)
		if len(splittedHostNameIP) != numberOfHostFields {
			return fmt.Errorf("%w: '%s'", ErrHostMalformed, hostnameIP)
		}
		*h = Host{
			Hostname: splittedHostNameIP[0],
			IP:       splittedHostNameIP[1],
		}
		if h.Hostname == "" {
			return fmt.Errorf("%w: '%s' hostname is empty", ErrInvalidHostName, hostnameIP)
		}
		if h.IP == "" {
			return fmt.Errorf("%w: '%s' ip is empty", ErrInvalidIp, hostnameIP)
		}
		return nil
	}

	type hostAlias Host
	var hh hostAlias
	err = unmarshal(&hh)
	if err != nil {
		return err
	}

	hostname, err := env.ExpandEnv(hh.Hostname)
	if err != nil {
		return err
	}
	ip, err := env.ExpandEnv(hh.IP)
	if err != nil {
		return err
	}
	hh.Hostname = hostname
	hh.IP = ip
	if hh.Hostname == "" {
		return fmt.Errorf("%w: hostname is empty", ErrInvalidHostName)
	}
	if hh.IP == "" {
		return fmt.Errorf("%w: ip is empty", ErrInvalidIp)
	}

	*h = Host(hh)
	return nil
}
