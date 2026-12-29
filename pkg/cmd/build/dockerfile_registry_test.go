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

package build

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRegistryRefTranslator_Translate(t *testing.T) {
	rt := registryRefTranslator{registries: newOktetoRegistries(&mockOktetoContext{
		namespace:       "test-ns",
		globalNamespace: "global-ns",
		registryURL:     "registry.example.com",
	})}

	tests := []struct {
		name       string
		dockerfile string
		expected   string
	}{
		{
			name:       "copy from",
			dockerfile: "FROM alpine\nCOPY --from=okteto.dev/assets:1 /a /b\nCOPY --from=okteto.global/assets:1 /c /d\n",
			expected:   "FROM alpine\nCOPY --from=registry.example.com/test-ns/assets:1 /a /b\nCOPY --from=registry.example.com/global-ns/assets:1 /c /d\n",
		},
		{
			name:       "from of run mounts",
			dockerfile: "FROM alpine\nRUN --mount=type=bind,from=okteto.dev/tools:1,target=/t --mount=type=cache,target=/c --mount=type=bind,FROM=okteto.global/tools:1,target=/g ls /t /g\n",
			expected:   "FROM alpine\nRUN --mount=type=bind,from=registry.example.com/test-ns/tools:1,target=/t --mount=type=cache,target=/c --mount=type=bind,FROM=registry.example.com/global-ns/tools:1,target=/g ls /t /g\n",
		},
		{
			name:       "global arg used in from",
			dockerfile: "ARG BASE=okteto.dev/base:1\nFROM ${BASE}\n",
			expected:   "ARG BASE=registry.example.com/test-ns/base:1\nFROM ${BASE}\n",
		},
		{
			name:       "arg with the registry alone",
			dockerfile: "ARG REGISTRY=okteto.dev\nFROM ${REGISTRY}/base:1\n",
			expected:   "ARG REGISTRY=registry.example.com/test-ns\nFROM ${REGISTRY}/base:1\n",
		},
		{
			name:       "several args in one instruction",
			dockerfile: "FROM alpine\nARG XIMAGE=1 IMAGE=okteto.dev/app:1 EMPTY GLOBAL=okteto.global/app:1\n",
			expected:   "FROM alpine\nARG XIMAGE=1 IMAGE=registry.example.com/test-ns/app:1 EMPTY GLOBAL=registry.example.com/global-ns/app:1\n",
		},
		{
			name:       "quoted references",
			dockerfile: "FROM alpine\nARG IMAGE=\"okteto.dev/app:1\"\nCOPY --from='okteto.dev/assets:1' /a /b\nRUN --mount=\"type=bind,from=okteto.dev/tools:1,target=/t\" ls /t\n",
			expected:   "FROM alpine\nARG IMAGE=\"registry.example.com/test-ns/app:1\"\nCOPY --from='registry.example.com/test-ns/assets:1' /a /b\nRUN --mount=\"type=bind,from=registry.example.com/test-ns/tools:1,target=/t\" ls /t\n",
		},
		{
			name:       "reference on a continuation line",
			dockerfile: "FROM alpine\nCOPY --chown=1000 \\\n    # was --from=okteto.dev/old:1\n    --from=okteto.dev/assets:1 /a /b\n",
			expected:   "FROM alpine\nCOPY --chown=1000 \\\n    # was --from=okteto.dev/old:1\n    --from=registry.example.com/test-ns/assets:1 /a /b\n",
		},
		{
			name:       "onbuild triggers",
			dockerfile: "FROM alpine\nONBUILD COPY --from=okteto.dev/assets:1 /a /b\nONBUILD RUN --mount=type=bind,from=okteto.dev/tools:1,target=/t ls /t\n",
			expected:   "FROM alpine\nONBUILD COPY --from=registry.example.com/test-ns/assets:1 /a /b\nONBUILD RUN --mount=type=bind,from=registry.example.com/test-ns/tools:1,target=/t ls /t\n",
		},
		{
			name:       "the command, heredocs and env are not touched",
			dockerfile: "FROM alpine\nRUN --mount=type=bind,from=okteto.dev/tools:1,target=/t docker run -e IMAGE=okteto.dev/app:1 alpine <<EOF\nIMAGE=okteto.dev/app:1\nEOF\nENV IMAGE=okteto.dev/app:1\n",
			expected:   "FROM alpine\nRUN --mount=type=bind,from=registry.example.com/test-ns/tools:1,target=/t docker run -e IMAGE=okteto.dev/app:1 alpine <<EOF\nIMAGE=okteto.dev/app:1\nEOF\nENV IMAGE=okteto.dev/app:1\n",
		},
		{
			name:       "stages and other registries are not touched",
			dockerfile: "FROM alpine AS okteto\nCOPY --from=okteto /a /b\nCOPY --from=docker.io/okteto.dev/x:1 /c /d\nCOPY --from=okteto.devx/x:1 /e /f\nARG IMAGE=okteto.dev.example.com/x:1 OTHER=$REGISTRY/x:1\n",
			expected:   "FROM alpine AS okteto\nCOPY --from=okteto /a /b\nCOPY --from=docker.io/okteto.dev/x:1 /c /d\nCOPY --from=okteto.devx/x:1 /e /f\nARG IMAGE=okteto.dev.example.com/x:1 OTHER=$REGISTRY/x:1\n",
		},
		{
			name:       "line endings and the rest of the file stay as written",
			dockerfile: "# assets\r\nFROM alpine\r\n\r\nCOPY --from=okteto.dev/assets:1 /a /b",
			expected:   "# assets\r\nFROM alpine\r\n\r\nCOPY --from=registry.example.com/test-ns/assets:1 /a /b",
		},
		{
			name:       "from with quotes or a default value",
			dockerfile: "ARG BASE\nFROM \"okteto.dev/base:1\" AS a\nFROM --platform=linux/amd64 ${BASE:-okteto.dev/base:1}\nFROM \"${BASE-okteto.global}/base:1\"\n",
			expected:   "ARG BASE\nFROM \"registry.example.com/test-ns/base:1\" AS a\nFROM --platform=linux/amd64 ${BASE:-registry.example.com/test-ns/base:1}\nFROM \"${BASE-registry.example.com/global-ns}/base:1\"\n",
		},
		{
			name:       "arg with a default value",
			dockerfile: "ARG BASE=${OTHER:-okteto.dev/base:1}\nFROM ${BASE}\n",
			expected:   "ARG BASE=${OTHER:-registry.example.com/test-ns/base:1}\nFROM ${BASE}\n",
		},
		{
			name:       "flags the CLI doesn't know",
			dockerfile: "FROM alpine\nCOPY --newflag=x --from=okteto.dev/assets:1 /a /b\nRUN --newflag=x --mount=type=bind,from=okteto.dev/tools:1,target=/t ls /t\n",
			expected:   "FROM alpine\nCOPY --newflag=x --from=registry.example.com/test-ns/assets:1 /a /b\nRUN --newflag=x --mount=type=bind,from=registry.example.com/test-ns/tools:1,target=/t ls /t\n",
		},
		{
			name:       "mount from a similar host before the reference",
			dockerfile: "FROM alpine\nRUN --mount=from=okteto.dev.example.com/a:1,target=/a --mount=from=okteto.dev/b:1,target=/b ls\n",
			expected:   "FROM alpine\nRUN --mount=from=okteto.dev.example.com/a:1,target=/a --mount=from=registry.example.com/test-ns/b:1,target=/b ls\n",
		},
		{
			name:       "arg with an unclosed quote is not changed",
			dockerfile: "FROM alpine\nARG BAD=\"okteto.dev/app:1\nCOPY --from=okteto.dev/assets:1 /a /b\n",
			expected:   "FROM alpine\nARG BAD=\"okteto.dev/app:1\nCOPY --from=registry.example.com/test-ns/assets:1 /a /b\n",
		},
		{
			name:       "reference split by a line continuation is not changed",
			dockerfile: "FROM alpine\nCOPY --from=okteto.\\\ndev/assets:1 /a /b\n",
			expected:   "FROM alpine\nCOPY --from=okteto.\\\ndev/assets:1 /a /b\n",
		},
		{
			name:       "dockerfile that doesn't parse is not changed",
			dockerfile: "FROM alpine\nCOPY --from=okteto.dev/assets:1 /a /b\nRUN <<EOF\necho unterminated\n",
			expected:   "FROM alpine\nCOPY --from=okteto.dev/assets:1 /a /b\nRUN <<EOF\necho unterminated\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := rt.translate([]byte(tt.dockerfile))

			assert.Equal(t, tt.expected, string(result))
		})
	}
}

func TestOktetoRegistries_ExpandBuildArgs(t *testing.T) {
	registries := newOktetoRegistries(&mockOktetoContext{namespace: "test-ns", registryURL: "registry.example.com"})
	buildArgs := []string{
		"BASE=okteto.dev/base:1",
		"GLOBAL=okteto.global/base:1",
		"REGISTRY=okteto.dev",
		"OTHER=docker.io/okteto.dev/x:1",
		"HOST=okteto.devx/x:1",
		"TEXT=see okteto.dev/x:1",
		"EMPTY=",
		"NOVALUE",
	}

	result := registries.expandBuildArgs(buildArgs)

	expected := []string{
		"BASE=registry.example.com/test-ns/base:1",
		"GLOBAL=registry.example.com/okteto/base:1",
		"REGISTRY=registry.example.com/test-ns",
		"OTHER=docker.io/okteto.dev/x:1",
		"HOST=okteto.devx/x:1",
		"TEXT=see okteto.dev/x:1",
		"EMPTY=",
		"NOVALUE",
	}
	assert.Equal(t, expected, result)
}
