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
	"regexp"
	"strings"

	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"google.golang.org/grpc/status"
)

var (
	// ErrBuildConnecionFailed is returned when the connection to buildkit fails
	ErrBuildConnecionFailed = errors.New("build connection failure")

	grpcRetryableCodes = map[uint32]interface{}{
		13: nil, // transport is closing (e.g. client buildkit pod is being deleted)
		14: nil, // unavailable (e.g. no buildkit service available)
		15: nil, // Data loss: request did not complete
	}
)

type CommandErr struct {
	Err    error
	Stage  string
	Output string
}

func (e CommandErr) Error() string {
	if e.Output == "test" {
		return fmt.Sprintf("test container '%s' failed", e.Stage)
	}
	return fmt.Sprintf("error on stage %s: %s", e.Stage, e.Err.Error())
}

// Is reports a CommandErr as an oktetoErrors.ErrCommandFailed: a command of a
// remote deploy, destroy or test container that failed. Packages that can't
// import buildkit (e.g. analytics) can recognize it that way.
func (CommandErr) Is(target error) bool {
	return target == oktetoErrors.ErrCommandFailed
}

var (
	oktetoRemoteCLIRepository      = "okteto/okteto"
	oktetoPipelineRunnerRepository = "okteto/pipeline-runner"
	dockerhubOktetoRegistry        = "docker.io/okteto"
)

func hasOktetoRegistryImage(err error) bool {
	return (strings.Contains(err.Error(), oktetoRemoteCLIRepository) || strings.Contains(err.Error(), oktetoPipelineRunnerRepository)) &&
		strings.Contains(err.Error(), dockerhubOktetoRegistry)
}

func hasOktetoForkImage(err error) bool {
	return strings.Contains(err.Error(), oktetoRemoteCLIRepository) || strings.Contains(err.Error(), oktetoPipelineRunnerRepository)
}

// Messages of BuildKit's errors for a failed Dockerfile step: a RUN that exits with an error and a
// Dockerfile syntax error. A COPY or ADD of a missing file is matched by isFailedChecksum.
const (
	runStepFailedMsg   = "did not complete successfully"
	dockerfileParseMsg = "dockerfile parse error"
)

// IsBuildStepFailure returns true when err is BuildKit's error for a failed Dockerfile step: a RUN that
// exits with an error, a COPY or ADD of a missing file, or a Dockerfile syntax error. Their message holds
// the user's command or Dockerfile line, so it must not be matched against registry or connection errors.
func IsBuildStepFailure(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, runStepFailedMsg) || isFailedChecksum(err) || strings.Contains(msg, dockerfileParseMsg)
}

func isImageIsNotAccessibleErr(err error) bool {
	return isLoggedIntoRegistryButDontHavePermissions(err) ||
		isNotLoggedIntoRegistry(err) ||
		isPullAccessDenied(err) ||
		isNotFound(err) ||
		isHostNotFound(err) ||
		isRegistryAccessDenied(err)
}

// GetSolveErrorMessage returns the parsed error message
func GetSolveErrorMessage(err error) error {
	if err == nil {
		return nil
	}
	// The messages below replace the original error, so keep it in the debug logs
	oktetoLog.Debugf("build failed: %s", err)

	imageFromError := extractImageFromError(err)
	isOktetoRegistry := hasOktetoRegistryImage(err)
	isOktetoForkRegistry := !hasOktetoRegistryImage(err) && hasOktetoForkImage(err)
	registryImage, registryStatus, isRegistryServerErr := getRegistryServerError(err)

	switch {
	// A failed Dockerfile step is not rewritten: its message holds the user's command, which can contain
	// any of the texts matched below
	case IsBuildStepFailure(err):
		return unrecognizedSolveError(err)

	// A registry answering with a 5xx status during a pull or a push is a registry error, not a BuildKit one
	case isRegistryServerErr:
		err = oktetoErrors.UserError{
			E: fmt.Errorf("the registry returned '%s' for the image '%s'", registryStatus, registryImage),
			Hint: `This is a registry error, not a build error. Please try again later.
    If it keeps failing for this image, the registry logs show the cause.`,
		}

	case isBuildkitServiceUnavailable(err):
		err = oktetoErrors.UserError{
			E:    fmt.Errorf("buildkit service is not available at the moment"),
			Hint: "Please try again later.",
		}

	// Usually, the failed to calculate checksum error happens when some file doesn't exist and the dockerfile
	// has an instruction to copy it. In that case, the error contains "not found", which makes it look like
	// a permission error. That is why we add also the extra check to make sure it is not a failed checksum error
	case isImageIsNotAccessibleErr(err) && !isFailedChecksum(err):
		err = oktetoErrors.UserError{
			E: fmt.Errorf("the image '%s' is not accessible or it does not exist", imageFromError),
			Hint: `Please verify the name of the image to make sure it exists.
    When using private registries, make sure Okteto Registry Credentials are correctly configured.
    See more at: https://www.okteto.com/docs/admin/registry-credentials/`,
		}

		if isOktetoRegistry {
			err = oktetoErrors.UserError{
				E: fmt.Errorf("the image '%s' is not accessible or it does not exist", imageFromError),
				Hint: `Please verify you have access to Docker Hub.
    If you are using an airgapped environment, make sure Okteto Remote is correctly configured in airgapped environments:
    See more at: https://www.okteto.com/docs/self-hosted/manage/air-gapped/`,
			}

		}
		if isOktetoForkRegistry {
			err = oktetoErrors.UserError{
				E: fmt.Errorf("the image '%s' is not accessible or it does not exist", imageFromError),
				Hint: `Please verify you have migrated correctly to the current version for remote.
    If you are using an airgapped environment, make sure Okteto Remote is correctly configured in airgapped environments:
    See more at: https://www.okteto.com/docs/self-hosted/manage/air-gapped/`,
			}
		}

	default:
		return unrecognizedSolveError(err)
	}
	return err
}

// unrecognizedSolveError returns a CommandErr as it is, and any other error as a UserError with its own message
func unrecognizedSolveError(err error) error {
	var cmdErr CommandErr
	if errors.As(err, &cmdErr) {
		return cmdErr
	}
	return oktetoErrors.UserError{
		E: err,
	}
}

var (
	// regexForImageFromFailedToSolveErr is the regex to extract the image from an error message
	// buildkit solve errors provide the image name between :
	regexForImageFromFailedToSolveErr = regexp.MustCompile(`: ([a-zA-Z0-9\.\/_-]+(:[a-zA-Z0-9.-]+)?):`)

	// regexForImageFromPushErr is the regex to extract the image from a buildkit push error, which names it as
	// "failed to push <image>: <cause>". The cause has no image between ':', so the regex above doesn't find it.
	// BuildKit has already parsed the image as a reference, so it has no spaces, but it can have a port, a digest
	// or an IPv6 host between brackets
	regexForImageFromPushErr = regexp.MustCompile(`failed to push (\S+): `)

	// regexForRegistryServerErr is the regex to extract the URL and the status of a registry 5xx response from the
	// containerd registry client errors, e.g.
	// "unexpected status from HEAD request to https://<registry>/v2/<name>/manifests/<tag>: 500 Internal Server Error"
	regexForRegistryServerErr = regexp.MustCompile(`unexpected status from [A-Z]+ request to (\S+): (5\d\d[A-Za-z ]*)`)

	// regexForRegistryAccessDeniedErr matches a registry 401 or 403 response in the containerd registry client errors,
	// e.g. "unexpected status from HEAD request to https://<registry>/v2/<name>/manifests/<tag>: 403 Forbidden"
	regexForRegistryAccessDeniedErr = regexp.MustCompile(`unexpected status from [A-Z]+ request to \S+: 40[13] `)
)

func extractImageFromError(err error) string {
	// The push regex goes first: in a push error, the generic regex matches a word of the cause instead
	// of the image, like "insufficient_scope" in Docker Hub's push access denied error
	for _, re := range []*regexp.Regexp{regexForImageFromPushErr, regexForImageFromFailedToSolveErr} {
		if matches := re.FindStringSubmatch(err.Error()); len(matches) > 1 {
			return matches[1]
		}
	}
	return ""
}

// getRegistryServerError returns the image and the status of a registry 5xx response in err
func getRegistryServerError(err error) (string, string, bool) {
	matches := regexForRegistryServerErr.FindStringSubmatch(err.Error())
	if len(matches) != 3 {
		return "", "", false
	}
	u, parseErr := url.Parse(matches[1])
	if parseErr != nil {
		return "", "", false
	}
	return imageFromRegistryURL(u), strings.TrimSpace(matches[2]), true
}

// imageFromRegistryURL returns the image of a registry API URL: <registry>/<name>:<tag> (or @<digest>) for
// https://<registry>/v2/<name>/manifests/<reference>, and <registry>/<name> for https://<registry>/v2/<name>/blobs/...
// Other URLs, like uploads redirected to a storage service, return <host>/<path>: the user info and the query can
// have credentials or signatures
func imageFromRegistryURL(u *url.URL) string {
	if u.Host == "" || !strings.HasPrefix(u.Path, "/v2/") {
		return u.Host + u.Path
	}
	path := strings.TrimPrefix(u.Path, "/v2/")
	if i := strings.LastIndex(path, "/manifests/"); i > 0 {
		name, reference := path[:i], path[i+len("/manifests/"):]
		if strings.Contains(reference, ":") {
			return fmt.Sprintf("%s/%s@%s", u.Host, name, reference)
		}
		return fmt.Sprintf("%s/%s:%s", u.Host, name, reference)
	}
	if i := strings.LastIndex(path, "/blobs/"); i > 0 {
		return fmt.Sprintf("%s/%s", u.Host, path[:i])
	}
	return u.Host + u.Path
}

// IsRetryable returns true if err represents a transient registry error
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if s, ok := status.FromError(err); ok {
		if _, ok := grpcRetryableCodes[uint32(s.Code())]; ok {
			return true
		}
	}

	switch {
	case strings.Contains(err.Error(), "failed commit on ref") && strings.Contains(err.Error(), "500 Internal Server Error"),
		strings.Contains(err.Error(), "transport is closing"):
		return true
	case strings.Contains(err.Error(), "transport: error while dialing: dial tcp: i/o timeout"):
		return true
	case strings.Contains(err.Error(), "error reading from server: EOF"):
		return true
	case strings.Contains(err.Error(), "error while dialing: dial tcp: lookup buildkit") && strings.Contains(err.Error(), "no such host"):
		return true
	case strings.Contains(err.Error(), "failed commit on ref") && strings.Contains(err.Error(), "400 Bad Request"):
		return true
	case strings.Contains(err.Error(), "failed to do request") && strings.Contains(err.Error(), "http: server closed idle connection"):
		return true
	case strings.Contains(err.Error(), "failed to do request") && strings.Contains(err.Error(), "tls: use of closed connection"):
		return true
	case strings.Contains(err.Error(), "Canceled") && strings.Contains(err.Error(), "the client connection is closing"):
		return true
	case strings.Contains(err.Error(), "Canceled") && strings.Contains(err.Error(), "context canceled"):
		return true
	case strings.Contains(err.Error(), "NotFound") && strings.Contains(err.Error(), "no such job"):
		return true

	default:
		return false
	}
}

// IsLoggedIntoRegistryButDontHavePermissions returns true when the error is because the user is logged into the registry but doesn't have permissions to push the image
func isLoggedIntoRegistryButDontHavePermissions(err error) bool {
	return strings.Contains(err.Error(), "insufficient_scope: authorization failed") && !isPullAccessDenied(err)
}

// IsNotLoggedIntoRegistry returns true when the error is because the user is not logged into the registry
func isNotLoggedIntoRegistry(err error) bool {
	return strings.Contains(err.Error(), "failed to authorize: failed to fetch anonymous token") ||
		strings.Contains(err.Error(), "UNAUTHORIZED: authentication required")
}

// IsBuildkitServiceUnavailable returns true when an error is because buildkit is unavailable
func isBuildkitServiceUnavailable(err error) bool {
	return strings.Contains(err.Error(), "connect: connection refused") || strings.Contains(err.Error(), "500 Internal Server Error") || strings.Contains(err.Error(), "context canceled")
}

// IsPullAccessDenied returns true when pulling an image fails because the user does not have permissions
func isPullAccessDenied(err error) bool {
	return strings.Contains(err.Error(), "pull access denied")
}

// IsNotFound returns true when the error is because the resource is not found
func isNotFound(err error) bool {
	return strings.Contains(err.Error(), "not found")
}

// isHostNotFound returns true when the error is because the host is not found
func isHostNotFound(err error) bool {
	return strings.Contains(err.Error(), "failed to do request") && strings.Contains(err.Error(), "no such host")
}

// isRegistryAccessDenied returns true when the registry answers 401 or 403, which is what basic-auth registries like
// ECR return when the credentials are missing, invalid or expired
func isRegistryAccessDenied(err error) bool {
	return regexForRegistryAccessDeniedErr.MatchString(err.Error())
}

// isFailedChecksum returns true when the error is because the build process cannot calculate checksum of a layer.
// It usually happens when copying a non-existent file
func isFailedChecksum(err error) bool {
	return strings.Contains(err.Error(), "failed to calculate checksum of ref")
}
