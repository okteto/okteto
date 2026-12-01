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

package buildkit

import (
	"errors"
	"fmt"
	"net/url"
	"testing"

	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errUnparseableRegistryURL = errors.New("failed to solve: unexpected status from GET request to https://registry.example.com/%zz: 502 Bad Gateway")

func Test_GetSolveErrorMessage(t *testing.T) {
	tests := []struct {
		err      error
		expected error
		name     string
	}{
		{
			name:     "no error",
			err:      nil,
			expected: nil,
		},
		{
			name: "not authenticated",
			err:  errors.New("failed to solve: image: failed to authorize: failed to fetch anonymous token"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'image' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "authenticated, not authorized",
			err:  errors.New("failed to solve: image: insufficient_scope: authorization failed"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'image' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "buildkit service unavailable - connection refused",
			err:  errors.New("failed to solve: image: connect: connection refused"),
			expected: oktetoErrors.UserError{
				E:    fmt.Errorf("buildkit service is not available at the moment"),
				Hint: "Please try again later.",
			},
		},
		{
			name: "buildkit service unavailable - context canceled",
			err:  errors.New("failed to solve: image: context canceled"),
			expected: oktetoErrors.UserError{
				E:    fmt.Errorf("buildkit service is not available at the moment"),
				Hint: "Please try again later.",
			},
		},
		{
			name: "registry server error - push of a tag",
			err:  errors.New("failed to solve: failed to push registry.example.com/ns/app:dev: unexpected status from HEAD request to https://registry.example.com/v2/ns/app/manifests/dev: 500 Internal Server Error"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the registry returned '500 Internal Server Error' for the image 'registry.example.com/ns/app:dev'"),
				Hint: `This is a registry error, not a build error. Please try again later.
    If it keeps failing for this image, the registry logs show the cause.`,
			},
		},
		{
			name: "registry server error - pull of a digest",
			err:  errors.New("failed to solve: failed to resolve source metadata for registry.example.com/ns/base@sha256:abc: unexpected status from GET request to https://registry.example.com/v2/ns/base/manifests/sha256:abc: 502 Bad Gateway"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the registry returned '502 Bad Gateway' for the image 'registry.example.com/ns/base@sha256:abc'"),
				Hint: `This is a registry error, not a build error. Please try again later.
    If it keeps failing for this image, the registry logs show the cause.`,
			},
		},
		{
			name: "registry server error - blob",
			err:  errors.New("failed to solve: failed to copy: unexpected status from GET request to https://registry-1.docker.io/v2/library/golang/blobs/sha256:abc: 503 Service Unavailable"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the registry returned '503 Service Unavailable' for the image 'registry-1.docker.io/library/golang'"),
				Hint: `This is a registry error, not a build error. Please try again later.
    If it keeps failing for this image, the registry logs show the cause.`,
			},
		},
		{
			name: "registry server error - upload to another host with a signed URL",
			err:  errors.New("failed to solve: failed to push registry.example.com/ns/app:dev: unexpected status from PUT request to https://storage.example.com/bucket/uploads/abc?X-Signature=secret: 503 Service Unavailable"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the registry returned '503 Service Unavailable' for the image 'storage.example.com/bucket/uploads/abc'"),
				Hint: `This is a registry error, not a build error. Please try again later.
    If it keeps failing for this image, the registry logs show the cause.`,
			},
		},
		{
			name: "registry server error - URL that can't be parsed",
			err:  errUnparseableRegistryURL,
			expected: oktetoErrors.UserError{
				E: errUnparseableRegistryURL,
			},
		},
		{
			name: "buildkit service unavailable - internal server error",
			err:  errors.New("failed to solve: image: 500 Internal Server Error"),
			expected: oktetoErrors.UserError{
				E:    fmt.Errorf("buildkit service is not available at the moment"),
				Hint: "Please try again later.",
			},
		},
		{
			name: "pull access denied",
			err:  errors.New("failed to solve: image: pull access denied, repository does not exist or may require authorization: server message: insufficient_scope: authorization failed"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'image' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "image not found at registry",
			err:  errors.New("failed to solve: image: not found"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'image' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry access denied - HEAD 403 from ECR",
			err:  errors.New("build failed: failed to solve: 123456789012.dkr.ecr.eu-west-1.amazonaws.com/deploy:1.0: failed to resolve source metadata for 123456789012.dkr.ecr.eu-west-1.amazonaws.com/deploy:1.0: unexpected status from HEAD request to https://123456789012.dkr.ecr.eu-west-1.amazonaws.com/v2/deploy/manifests/1.0: 403 Forbidden"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image '123456789012.dkr.ecr.eu-west-1.amazonaws.com/deploy:1.0' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry access denied - GET 401",
			err:  errors.New("failed to solve: registry.example.com/ns/base:1.0: failed to resolve source metadata for registry.example.com/ns/base:1.0: unexpected status from GET request to https://registry.example.com/v2/ns/base/manifests/1.0: 401 Unauthorized"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'registry.example.com/ns/base:1.0' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry access denied - push 403",
			err:  errors.New("failed to solve: failed to push registry.example.com/ns/app:dev: unexpected status from PUT request to https://registry.example.com/v2/ns/app/manifests/dev: 403 Forbidden"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'registry.example.com/ns/app:dev' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry access denied - push HEAD 401 from ECR",
			err:  errors.New("failed to solve: failed to push 123456789012.dkr.ecr.us-east-1.amazonaws.com/app:push: unexpected status from HEAD request to https://123456789012.dkr.ecr.us-east-1.amazonaws.com/v2/app/manifests/push: 401 Unauthorized"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image '123456789012.dkr.ecr.us-east-1.amazonaws.com/app:push' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "push access denied - Docker Hub insufficient scope",
			err:  errors.New("failed to solve: failed to push docker.io/myuser/app:dev: push access denied, repository does not exist or may require authorization: server message: insufficient_scope: authorization failed"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'docker.io/myuser/app:dev' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry other 4xx status",
			err:  errors.New("failed to solve: registry.example.com/ns/base:1.0: failed to resolve source metadata for registry.example.com/ns/base:1.0: unexpected status from GET request to https://registry.example.com/v2/ns/base/manifests/1.0: 400 Bad Request"),
			expected: oktetoErrors.UserError{
				E: errors.New("failed to solve: registry.example.com/ns/base:1.0: failed to resolve source metadata for registry.example.com/ns/base:1.0: unexpected status from GET request to https://registry.example.com/v2/ns/base/manifests/1.0: 400 Bad Request"),
			},
		},
		{
			name: "registry host not found",
			err:  errors.New("failed to solve: image: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'image' is not accessible or it does not exist"),
				Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
			},
		},
		{
			name: "registry host not found - airgapped with official okteto cli image",
			err:  errors.New("failed to solve: docker.io/okteto/okteto:1.2.4: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'docker.io/okteto/okteto:1.2.4' is not accessible or it does not exist"),
				Hint: `Please verify you have access to Docker Hub.
    If you are using an airgapped environment, make sure Okteto Remote is correctly configured in airgapped environments:
    See more at: https://www.okteto.com/docs/self-hosted/manage/air-gapped/`,
			},
		},
		{
			name: "registry host not found - airgapped with forked okteto cli image",
			err:  errors.New("failed to solve: myregistry.com/okteto/okteto:1.2.4: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'myregistry.com/okteto/okteto:1.2.4' is not accessible or it does not exist"),
				Hint: `Please verify you have migrated correctly to the current version for remote.
    If you are using an airgapped environment, make sure Okteto Remote is correctly configured in airgapped environments:
    See more at: https://www.okteto.com/docs/self-hosted/manage/air-gapped/`,
			},
		},
		{
			name: "okteto image not found",
			err:  errors.New("build failed: failed to solve: okteto/pipeline-runner:1.27.0-rc.14: failed to resolve source metadata for docker.io/okteto/pipeline-runner:1.27.0-rc.14: failed to do request: Head \"https://registry-1.docker.io/v2/okteto/pipeline-runner/manifests/1.27.0-rc.14\": dial tcp: lookup registry-1.docker.io on 10.96.0.10:53: no such host"),
			expected: oktetoErrors.UserError{
				E: fmt.Errorf("the image 'okteto/pipeline-runner:1.27.0-rc.14' is not accessible or it does not exist"),
				Hint: `Please verify you have access to Docker Hub.
    If you are using an airgapped environment, make sure Okteto Remote is correctly configured in airgapped environments:
    See more at: https://www.okteto.com/docs/self-hosted/manage/air-gapped/`,
			},
		},
		{
			name: "failed RUN step whose command contains a connection error",
			err:  errors.New(`failed to solve: process "/bin/sh -c curl localhost:8080 || echo 'connect: connection refused' && false" did not complete successfully: exit code: 1`),
			expected: oktetoErrors.UserError{
				E: errors.New(`failed to solve: process "/bin/sh -c curl localhost:8080 || echo 'connect: connection refused' && false" did not complete successfully: exit code: 1`),
			},
		},
		{
			name: "failed RUN step whose command contains not found",
			err:  errors.New(`failed to solve: process "/bin/sh -c which jq || (echo 'jq not found' && false)" did not complete successfully: exit code: 1`),
			expected: oktetoErrors.UserError{
				E: errors.New(`failed to solve: process "/bin/sh -c which jq || (echo 'jq not found' && false)" did not complete successfully: exit code: 1`),
			},
		},
		{
			name: "failed RUN step whose command contains a registry 5xx",
			err:  errors.New(`failed to solve: process "/bin/sh -c echo 'unexpected status from GET request to https://registry.example.com/v2/app/manifests/1: 500 Internal Server Error' && false" did not complete successfully: exit code: 1`),
			expected: oktetoErrors.UserError{
				E: errors.New(`failed to solve: process "/bin/sh -c echo 'unexpected status from GET request to https://registry.example.com/v2/app/manifests/1: 500 Internal Server Error' && false" did not complete successfully: exit code: 1`),
			},
		},
		{
			name: "dockerfile syntax error",
			err:  errors.New("failed to solve: dockerfile parse error on line 3: unknown instruction: FOO, instruction not found"),
			expected: oktetoErrors.UserError{
				E: errors.New("failed to solve: dockerfile parse error on line 3: unknown instruction: FOO, instruction not found"),
			},
		},
		{
			name: "cmd error whose message is a failed step",
			err: CommandErr{
				Err:   errors.New(`process "/bin/sh -c make" did not complete successfully: exit code: 2`),
				Stage: "deploy",
			},
			expected: CommandErr{
				Err:   errors.New(`process "/bin/sh -c make" did not complete successfully: exit code: 2`),
				Stage: "deploy",
			},
		},
		{
			name: "cmd error",
			err: CommandErr{
				Err:    assert.AnError,
				Stage:  "stage",
				Output: "test",
			},
			expected: CommandErr{
				Err:    assert.AnError,
				Stage:  "stage",
				Output: "test",
			},
		},
		{
			name: "default error",
			err:  assert.AnError,
			expected: oktetoErrors.UserError{
				E: assert.AnError,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := GetSolveErrorMessage(tt.err)
			assert.Equal(t, tt.expected, err)
		})
	}
}

func Test_imageFromRegistryURL(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		expected string
	}{
		{
			name:     "manifest by tag",
			url:      "https://registry.example.com/v2/ns/app/manifests/dev",
			expected: "registry.example.com/ns/app:dev",
		},
		{
			name:     "manifest by digest",
			url:      "https://registry.example.com/v2/ns/app/manifests/sha256:abc",
			expected: "registry.example.com/ns/app@sha256:abc",
		},
		{
			name:     "manifest in a registry with a port",
			url:      "https://registry.example.com:5000/v2/app/manifests/1.0",
			expected: "registry.example.com:5000/app:1.0",
		},
		{
			name:     "blob",
			url:      "https://registry.example.com/v2/ns/app/blobs/sha256:abc",
			expected: "registry.example.com/ns/app",
		},
		{
			name:     "blob upload",
			url:      "https://registry.example.com/v2/ns/app/blobs/uploads/0b8f?_state=x",
			expected: "registry.example.com/ns/app",
		},
		{
			name:     "manifest with user info",
			url:      "https://user:secret@registry.example.com/v2/ns/app/manifests/dev",
			expected: "registry.example.com/ns/app:dev",
		},
		{
			name:     "not a registry API URL",
			url:      "https://registry.example.com/token",
			expected: "registry.example.com/token",
		},
		{
			name:     "not a registry API URL with user info, query and fragment",
			url:      "https://user:secret@storage.example.com/bucket/uploads/abc?X-Signature=secret#part",
			expected: "storage.example.com/bucket/uploads/abc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, err := url.Parse(tt.url)
			assert.NoError(t, err)
			assert.Equal(t, tt.expected, imageFromRegistryURL(u))
		})
	}
}

func Test_isTransientError(t *testing.T) {
	tests := []struct {
		err      error
		name     string
		expected bool
	}{
		{
			name:     "contains 'failed commit on ref' and '500 Internal Server Error'",
			err:      fmt.Errorf("failed commit on ref: 500 Internal Server Error"),
			expected: true,
		},
		{
			name:     "contains 'transport is closing'",
			err:      fmt.Errorf("transport is closing"),
			expected: true,
		},
		{
			name:     "contains 'transport: error while dialing: dial tcp: i/o timeout'",
			err:      fmt.Errorf("transport: error while dialing: dial tcp: i/o timeout"),
			expected: true,
		},
		{
			name:     "contains 'error reading from server: EOF'",
			err:      fmt.Errorf("error reading from server: EOF"),
			expected: true,
		},
		{
			name:     "contains 'error while dialing: dial tcp: lookup buildkit' and 'no such host'",
			err:      fmt.Errorf("error while dialing: dial tcp: lookup buildkit: no such host"),
			expected: true,
		},
		{
			name:     "contains 'failed commit on ref' and '400 Bad Request'",
			err:      fmt.Errorf("failed commit on ref: 400 Bad Request"),
			expected: true,
		},
		{
			name:     "contains 'failed to do request' and 'http: server closed idle connection'",
			err:      fmt.Errorf("failed to do request: http: server closed idle connection"),
			expected: true,
		},
		{
			name:     "contains 'failed to do request' and 'tls: use of closed connection'",
			err:      fmt.Errorf("failed to do request: tls: use of closed connection"),
			expected: true,
		},
		{
			name:     "contains 'Canceled' and 'the client connection is closing'",
			err:      fmt.Errorf("Canceled: the client connection is closing"),
			expected: true,
		},
		{
			name:     "contains 'Canceled' and 'context canceled'",
			err:      fmt.Errorf("Canceled: context canceled"),
			expected: true,
		},
		{
			name:     "contains 'NotFound' and 'no such job'",
			err:      fmt.Errorf("rpc error: code = NotFound desc = no such job"),
			expected: true,
		},
		{
			name:     "contains other error",
			err:      fmt.Errorf("some other error"),
			expected: false,
		},
		{
			name:     "nil error",
			err:      nil,
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := IsRetryable(tt.err)
			assert.Equal(t, tt.expected, res)
		})
	}
}

func TestExtractImageTagFromPullAccessDeniedError(t *testing.T) {
	tests := []struct {
		err      error
		expected string
	}{
		{
			err:      errors.New("pull access denied"),
			expected: "",
		},
		{
			err:      errors.New("failed to solve: registry/myimage: pull access denied, repository does not exist or may require authorization"),
			expected: "registry/myimage",
		},
		{
			err:      errors.New("failed to solve: myimage: pull access denied, repository does not exist or may require authorization"),
			expected: "myimage",
		},
		{
			err:      errors.New("failed to solve: okteto.dev/myimage: pull access denied, repository does not exist or may require authorization"),
			expected: "okteto.dev/myimage",
		},
		{
			err:      errors.New("failed to solve: myregistry.com/my-namespace/myimage: pull access denied, repository does not exist or may require authorization"),
			expected: "myregistry.com/my-namespace/myimage",
		},
		{
			err:      errors.New("failed to solve: registry/my-namespace:my-tag: pull access denied, repository does not exist or may require authorization"),
			expected: "registry/my-namespace:my-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			got := extractImageFromError(tt.err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func Test_extractImageTagFromNotFoundError(t *testing.T) {
	tests := []struct {
		err      error
		expected string
	}{
		{
			err:      errors.New("not found"),
			expected: "",
		},
		{
			err:      errors.New("failed to solve: registry/myimage: not found"),
			expected: "registry/myimage",
		},
		{
			err:      errors.New("failed to solve: registry/myimage:tag: not found"),
			expected: "registry/myimage:tag",
		},
		{
			err:      errors.New("failed to solve: myimage: not found"),
			expected: "myimage",
		},
		{
			err:      errors.New("failed to solve: okteto.dev/myimage: not found"),
			expected: "okteto.dev/myimage",
		},
		{
			err:      errors.New("failed to solve: myregistry.com/my-namespace/myimage: not found"),
			expected: "myregistry.com/my-namespace/myimage",
		},
		{
			err:      errors.New("failed to solve: registry/my-namespace:my-tag: not found"),
			expected: "registry/my-namespace:my-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			got := extractImageFromError(tt.err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestExtractImageTagFromHostNotFound(t *testing.T) {
	tests := []struct {
		err      error
		expected string
	}{
		{
			err:      errors.New("failed to do request"),
			expected: "",
		},
		{
			err:      errors.New("failed to solve: registry/myimage: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: "registry/myimage",
		},
		{
			err:      errors.New("failed to solve: myimage: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: "myimage",
		},
		{
			err:      errors.New("failed to solve: okteto.dev/myimage: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: "okteto.dev/myimage",
		},
		{
			err:      errors.New("failed to solve: myregistry.com/my-namespace/myimage: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: "myregistry.com/my-namespace/myimage",
		},
		{
			err:      errors.New("failed to solve: registry/my-namespace:my-tag: failed to do request: Head 'https://non-existing.okteto.dev/v2/xxxx/cli/manifests/debug-4': dial tcp: lookup non-existing.okteto.dev on xx.xxxx.x.xx:xx: no such host"),
			expected: "registry/my-namespace:my-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			got := extractImageFromError(tt.err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestExtractImageTagFromFailedToAuthorize(t *testing.T) {
	tests := []struct {
		err      error
		expected string
	}{
		{
			err:      errors.New("failed to authorize: failed to fetch anonymous token"),
			expected: "",
		},
		{
			err:      errors.New("failed to solve: registry/myimage: failed to authorize: failed to fetch anonymous token"),
			expected: "registry/myimage",
		},
		{
			err:      errors.New("failed to solve: myimage: failed to authorize: failed to fetch anonymous token"),
			expected: "myimage",
		},
		{
			err:      errors.New("failed to solve: okteto.dev/myimage: failed to authorize: failed to fetch anonymous token"),
			expected: "okteto.dev/myimage",
		},
		{
			err:      errors.New("failed to solve: myregistry.com/my-namespace/myimage: failed to authorize: failed to fetch anonymous token"),
			expected: "myregistry.com/my-namespace/myimage",
		},
		{
			err:      errors.New("failed to solve: registry/my-namespace:my-tag: failed to authorize: failed to fetch anonymous token"),
			expected: "registry/my-namespace:my-tag",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			got := extractImageFromError(tt.err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestExtractImageFromPushError(t *testing.T) {
	tests := []struct {
		err      error
		expected string
	}{
		{
			err:      errors.New("failed to solve: failed to push 123456789012.dkr.ecr.us-east-1.amazonaws.com/app:push: unexpected status from HEAD request to https://123456789012.dkr.ecr.us-east-1.amazonaws.com/v2/app/manifests/push: 401 Unauthorized"),
			expected: "123456789012.dkr.ecr.us-east-1.amazonaws.com/app:push",
		},
		{
			err:      errors.New("failed to solve: failed to push docker.io/myuser/app:dev: push access denied, repository does not exist or may require authorization: server message: insufficient_scope: authorization failed"),
			expected: "docker.io/myuser/app:dev",
		},
		{
			err:      errors.New("failed to solve: failed to push registry.example.com:5000/ns/app:1.0: unexpected status from PUT request to https://registry.example.com:5000/v2/ns/app/manifests/1.0: 403 Forbidden"),
			expected: "registry.example.com:5000/ns/app:1.0",
		},
		{
			err:      errors.New("failed to solve: failed to push registry.example.com/ns/app@sha256:abc: unexpected status from PUT request to https://registry.example.com/v2/ns/app/manifests/sha256:abc: 403 Forbidden"),
			expected: "registry.example.com/ns/app@sha256:abc",
		},
		{
			err:      errors.New("failed to solve: failed to push [fd00::10]:5000/ns/app:dev: unexpected status from PUT request to https://[fd00::10]:5000/v2/ns/app/manifests/dev: 403 Forbidden"),
			expected: "[fd00::10]:5000/ns/app:dev",
		},
	}

	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			got := extractImageFromError(tt.err)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestIsBuildStepFailure(t *testing.T) {
	tests := []struct {
		err      error
		name     string
		expected bool
	}{
		{name: "nil", err: nil, expected: false},
		{name: "failed RUN", err: errors.New(`failed to solve: process "/bin/sh -c false" did not complete successfully: exit code: 1`), expected: true},
		{name: "COPY of a missing file", err: errors.New(`failed to solve: failed to compute cache key: failed to calculate checksum of ref abc::def: "/app.json": not found`), expected: true},
		{name: "dockerfile syntax error", err: errors.New("failed to solve: dockerfile parse error on line 2: unknown instruction: FOO"), expected: true},
		{name: "base image not found", err: errors.New("failed to solve: docker.io/library/nope:latest: not found"), expected: false},
		{name: "connection refused", err: errors.New("rpc error: code = Unavailable desc = connect: connection refused"), expected: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, IsBuildStepFailure(tt.err))
		})
	}
}

func TestCommandErrIsErrCommandFailed(t *testing.T) {
	tests := []struct {
		err  error
		name string
	}{
		{
			name: "remote command",
			err:  CommandErr{Stage: "make test", Err: errors.New("exit code 2")},
		},
		{
			name: "test container",
			err:  CommandErr{Stage: "unit", Err: errors.New("exit code 1"), Output: "test"},
		},
		{
			name: "wrapped",
			err:  fmt.Errorf("deploy failed: %w", CommandErr{Stage: "make deploy", Err: errors.New("exit code 1")}),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.ErrorIs(t, tt.err, oktetoErrors.ErrCommandFailed)
		})
	}
}

func TestCommandErrIsNotOtherErrors(t *testing.T) {
	err := CommandErr{Stage: "make test", Err: oktetoErrors.ErrTimeout}

	require.NotErrorIs(t, err, oktetoErrors.ErrTimeout)
	require.NotErrorIs(t, err, ErrBuildConnecionFailed)
}
