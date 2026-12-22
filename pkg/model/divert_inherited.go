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

package model

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"

	"github.com/okteto/okteto/pkg/constants"
)

// InheritedEnvVar returns the env var that a deploy with this divert configuration, in the given namespace, sets on
// the commands it runs, so an "okteto deploy" among them in the same namespace inherits it
func (d *DivertDeploy) InheritedEnvVar(namespace string) (string, error) {
	encoded, err := json.Marshal(inheritedDivert{Namespace: namespace, Divert: d})
	if err != nil {
		return "", fmt.Errorf("error encoding the divert configuration: %w", err)
	}
	return fmt.Sprintf("%s=%s", constants.OktetoInheritedDivertEnvVar, base64.StdEncoding.EncodeToString(encoded)), nil
}

// inheritedDivert is the value of the env var: the divert configuration of a deploy and the namespace it deploys to
type inheritedDivert struct {
	Divert    *DivertDeploy `json:"divert"`
	Namespace string        `json:"namespace"`
}

// GetInheritedDivert returns the divert configuration of the deploy that runs this command and the namespace that
// deploy deploys to, or nil if there is none
func GetInheritedDivert() (*DivertDeploy, string, error) {
	value := os.Getenv(constants.OktetoInheritedDivertEnvVar)
	if value == "" {
		return nil, "", nil
	}
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, "", fmt.Errorf("invalid value of '%s': %w", constants.OktetoInheritedDivertEnvVar, err)
	}
	result := inheritedDivert{}
	if err := json.Unmarshal(decoded, &result); err != nil {
		return nil, "", fmt.Errorf("invalid value of '%s': %w", constants.OktetoInheritedDivertEnvVar, err)
	}
	if result.Divert.IsEmpty() {
		return nil, "", nil
	}
	// It is validated again because it may come from another version of the CLI, like the one of a remote runner
	if err := result.Divert.Validate(); err != nil {
		return nil, "", fmt.Errorf("invalid value of '%s': %w", constants.OktetoInheritedDivertEnvVar, err)
	}
	return result.Divert, result.Namespace, nil
}
