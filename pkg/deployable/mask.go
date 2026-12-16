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

package deployable

import (
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/okteto"
)

// maskContextTokens masks the token of the current context and the tokens of its kubeconfig
func maskContextTokens() {
	oktetoLog.AddMaskedWord(okteto.GetContext().Token)
	if cfg := okteto.GetContext().Cfg; cfg != nil {
		for _, authInfo := range cfg.AuthInfos {
			if authInfo != nil {
				oktetoLog.AddMaskedWord(authInfo.Token)
			}
		}
	}
}
