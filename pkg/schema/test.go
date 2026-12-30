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

package schema

import "github.com/kubeark/jsonschema"

type test struct{}

func (test) JSONSchema() *jsonschema.Schema {
	testProps := jsonschema.NewProperties()

	testProps.Set("artifacts", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "artifacts",
		Description: withManifestRefDocLink("A list of files and/or folders to be exported after the execution of the tests. They will be added relative to root context of the tests. If you want to export coverage reports and test results this is where they should go.", "artifacts-string-optional"),
		Items: &jsonschema.Schema{
			Type: &jsonschema.Type{Types: []string{"string"}},
		},
	})

	cacheProps := jsonschema.NewProperties()
	cacheProps.Set("path", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Description: "Path of the folder to cache",
		Pattern:     `^[^,\s]+$`,
	})
	cacheProps.Set("id", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Description: "Id of the cache. Caches with the same id share their content, including Dockerfile cache mounts with the same id. When it is not set, Okteto generates one",
		Pattern:     `^[^,\s]+$`,
	})
	cacheProps.Set("sharing", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Description: "How concurrent runs use the cache: 'shared' lets them write to it at the same time, 'private' gives each one its own copy, and 'locked' makes them wait until it is free",
		Enum:        []any{"shared", "private", "locked"},
		Default:     "private",
	})
	cacheProps.Set("uid", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"integer"}},
		Description: "User id of the owner of the cache folder. It must match the uid of the Dockerfile cache mounts that share the cache",
		Minimum:     "0",
	})
	cacheProps.Set("gid", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"integer"}},
		Description: "Group id of the owner of the cache folder. It must match the gid of the Dockerfile cache mounts that share the cache",
		Minimum:     "0",
	})
	cacheProps.Set("mode", &jsonschema.Schema{
		Description: "Permissions of the cache folder in octal, such as 0755. It must match the mode of the Dockerfile cache mounts that share the cache",
		OneOf: []*jsonschema.Schema{
			{
				Type:    &jsonschema.Type{Types: []string{"string"}},
				Pattern: "^[0-7]+$",
			},
			{
				// YAML reads an unquoted 0755 as a number
				Type:    &jsonschema.Type{Types: []string{"integer"}},
				Minimum: "0",
			},
		},
	})

	testProps.Set("caches", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "caches",
		Description: withManifestRefDocLink("A list of cache mounts to be used as part of running the tests. This is used to speed up recurrent test executions where, for example, dependencies will not be reinstalled and will instead be mounted from the cache.", "caches-string-optional"),
		Items: &jsonschema.Schema{
			OneOf: []*jsonschema.Schema{
				{
					Type:    &jsonschema.Type{Types: []string{"string"}},
					Pattern: `^[^,\s]+$`,
				},
				{
					Type:                 &jsonschema.Type{Types: []string{"object"}},
					Properties:           cacheProps,
					Required:             []string{"path"},
					AdditionalProperties: jsonschema.FalseSchema,
				},
			},
		},
	})

	commandProps := jsonschema.NewProperties()
	commandProps.Set("name", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Description: "Name of the command",
	})
	commandProps.Set("command", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Description: "Command to execute",
	})

	testProps.Set("commands", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "commands",
		Description: withManifestRefDocLink("Provide a list of commands to run the tests. For the tests to be considered successful, each command must exit with a zero exit code. If any command returns a non-zero exit code, the Test Container will be marked as failed", "commands-string-required"),
		Items: &jsonschema.Schema{
			OneOf: []*jsonschema.Schema{
				{
					Type: &jsonschema.Type{Types: []string{"string"}},
				},
				{
					Type:                 &jsonschema.Type{Types: []string{"object"}},
					Properties:           commandProps,
					Required:             []string{"command"},
					AdditionalProperties: jsonschema.FalseSchema,
				},
			},
		},
		Required: []string{"commands"},
	})

	testProps.Set("context", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Title:       "context",
		Description: withManifestRefDocLink("The folder to use as the root for running the tests. If this is empty, the location of the Okteto Manifest will be used (usually the root of the project).", "context-string-optional"),
	})

	testProps.Set("depends_on", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "depends_on",
		Description: withManifestRefDocLink("A list of Test Containers this test depends on. When a Test Container is executed, all its dependencies are executed first. The Test Containers defined in depends_on must exist in the current Okteto Manifest.", "depends_on-string-optional"),
		Items: &jsonschema.Schema{
			Type: &jsonschema.Type{Types: []string{"string"}},
		},
	})

	testProps.Set("profiles", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "profiles",
		Description: "A list of profiles the Test Container belongs to. Unless Test Containers are named in the command, 'okteto test' only runs the ones without profiles. Enable a profile with 'okteto test --profile <name>' or the OKTETO_PROFILES environment variable to run its Test Containers too. Their dependencies must have no profiles or an enabled profile.",
		Items: &jsonschema.Schema{
			Type:    &jsonschema.Type{Types: []string{"string"}},
			Pattern: `^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`, // the same format as Docker Compose, also allowing single-character names
		},
	})

	hostsItemProps := jsonschema.NewProperties()
	hostsItemProps.Set("hostname", &jsonschema.Schema{
		Type: &jsonschema.Type{Types: []string{"string"}},
	})
	hostsItemProps.Set("ip", &jsonschema.Schema{
		Type: &jsonschema.Type{Types: []string{"string"}},
	})

	testProps.Set("hosts", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"array"}},
		Title:       "hosts",
		Description: withManifestRefDocLink("A list of hostnames and ips. For each pair, an entry is created in /etc/hosts during the test execution. The following extended notation is also supported: hosts[0].hostname=hostname1 hosts[0].ip=ip1", "hosts-string-optional"),
		Items: &jsonschema.Schema{
			OneOf: []*jsonschema.Schema{
				{
					Type:    &jsonschema.Type{Types: []string{"string"}},
					Pattern: "^[a-zA-Z0-9.-]+:[0-9.]+$", // example: hostname:ip
				},
				{
					Type:                 &jsonschema.Type{Types: []string{"object"}},
					Properties:           hostsItemProps,
					Required:             []string{"hostname", "ip"},
					AdditionalProperties: jsonschema.FalseSchema,
				},
			},
		},
	})

	testProps.Set("image", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"string"}},
		Title:       "image",
		Description: withManifestRefDocLink("The base image used to run your test.", "image-string-optional-1"),
	})

	testProps.Set("user", &jsonschema.Schema{
		Title:       "user",
		Description: withManifestRefDocLink("The user the commands run as: a name or an id, with an optional group, such as node, 1000 or 1000:1000. By default, the user of the image.", "test"),
		OneOf: []*jsonschema.Schema{
			{
				Type:    &jsonschema.Type{Types: []string{"string"}},
				Pattern: `^\S+$`,
			},
			{
				Type:    &jsonschema.Type{Types: []string{"integer"}},
				Minimum: "0",
			},
		},
	})

	testProps.Set("skipIfNoFileChanges", &jsonschema.Schema{
		Type:        &jsonschema.Type{Types: []string{"boolean"}},
		Title:       "skipIfNoFileChanges",
		Description: "Skip the test execution if no files have changed since the last test run. This is useful to avoid running tests when the code hasn't changed.",
	})

	return &jsonschema.Schema{
		Type: &jsonschema.Type{Types: []string{"object"}},
		PatternProperties: map[string]*jsonschema.Schema{
			".*": {
				Type:                 &jsonschema.Type{Types: []string{"object"}},
				Properties:           testProps,
				Required:             []string{"commands"},
				AdditionalProperties: jsonschema.FalseSchema,
			},
		},
	}
}
