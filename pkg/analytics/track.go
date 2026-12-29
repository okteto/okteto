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

package analytics

import (
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/dukex/mixpanel"
	"github.com/okteto/okteto/pkg/config"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model"
	"github.com/okteto/okteto/pkg/okteto"
)

const (
	// skipcq GSC-G101
	// This is mixpanel's public token, is needed to send analytics to the project
	mixpanelToken = "92fe782cdffa212d8f03861fbf1ea301"

	mixpanelURL = "https://analytics.okteto.com"

	// analyticsConnectTimeout bounds opening a connection to analytics.okteto.com,
	// or to the HTTPS_PROXY in front of it, e.g. a proxy that drops packets. It covers
	// the DNS lookup too, and leaves room for one lost SYN, which TCP resends after 1s.
	analyticsConnectTimeout = 2 * time.Second

	// analyticsSkipWindow is how long analytics requests are skipped after one times out.
	analyticsSkipWindow = time.Minute

	downEvent                     = "Down"
	downVolumesEvent              = "DownVolumes"
	restartEvent                  = "Restart Services"
	statusEvent                   = "Status"
	logsEvent                     = "Logs"
	doctorEvent                   = "Doctor"
	buildEvent                    = "Build"
	buildWithManifestVsDockerfile = "BuildWithManifestVsDockerfile"
	buildTransientErrorEvent      = "BuildTransientError"
	destroyEvent                  = "Destroy"
	deployStackEvent              = "Deploy Stack"
	namespaceEvent                = "Namespace"
	namespaceCreateEvent          = "CreateNamespace"
	namespaceDeleteEvent          = "DeleteNamespace"
	previewDeployEvent            = "DeployPreview"
	previewDestroyEvent           = "DestroyPreview"
	execEvent                     = "Exec"
	signupEvent                   = "Signup"
	contextEvent                  = "Context"
	disableEvent                  = "Disable Analytics"
	stackNotSupportedField        = "Stack Field Not Supported"
	buildPullErrorEvent           = "BuildPullError"
	deleteContexts                = "Contexts Deletion"
)

var (
	mixpanelClient mixpanel.Mixpanel
)

func init() {
	mixpanelClient = mixpanel.NewFromClient(newMixpanelHTTPClient(), mixpanelToken, mixpanelURL)
}

// newMixpanelHTTPClient returns the HTTP client used to send analytics. It honors
// HTTPS_PROXY / NO_PROXY, so users who can only reach the internet through a proxy
// still send events. Events are sent while the command runs, so after a request
// times out the next ones are skipped for a while (analyticsTransport).
func newMixpanelHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   time.Second * 5,
		Transport: newAnalyticsTransport(analyticsConnectTimeout, analyticsSkipWindow),
	}
}

// TrackNamespace sends a tracking event to mixpanel when the user changes a namespace
func TrackNamespace(success, withArg bool) {
	props := map[string]any{
		"withArg": withArg,
	}
	track(namespaceEvent, success, props)
}

// TrackCreateNamespace sends a tracking event to mixpanel when the user creates a namespace
func TrackCreateNamespace(success bool) {
	track(namespaceCreateEvent, success, nil)
}

// TrackDeleteNamespace sends a tracking event to mixpanel when the user deletes a namespace
func TrackDeleteNamespace(success bool) {
	track(namespaceDeleteEvent, success, nil)
}

// TrackPreviewDeploy sends a tracking event to mixpanel when the user creates a preview environment
func TrackPreviewDeploy(success bool, scope string) {
	props := map[string]any{
		"scope": scope,
	}
	track(previewDeployEvent, success, props)
}

// TrackPreviewDestroy sends a tracking event to mixpanel when the user deletes a preview environment
func TrackPreviewDestroy(success bool) {
	track(previewDestroyEvent, success, nil)
}

// TrackExecMetadata is the metadata added to execEvent
type TrackExecMetadata struct {
	Mode                   string
	FirstArgIsDev          bool
	Success                bool
	IsOktetoRepository     bool
	IsInteractive          bool
	HasBuildSection        bool
	HasDeploySection       bool
	HasDependenciesSection bool
}

// TrackExec sends a tracking event to mixpanel when the user runs the exec command
func TrackExec(m *TrackExecMetadata) {
	props := map[string]any{
		"isFirstArgDev": m.FirstArgIsDev,
		// defined dict for Exec event
		"mode":                   m.Mode,
		"isOktetoRepository":     m.IsOktetoRepository,
		"isInteractive":          m.IsInteractive,
		"hasDependenciesSection": m.HasDependenciesSection,
		"hasBuildSection":        m.HasBuildSection,
		"hasDeploySection":       m.HasDeploySection,
	}
	track(execEvent, m.Success, props)
}

// TrackRestart sends a tracking event to mixpanel when the user restarts a development environment
func TrackRestart(success bool) {
	track(restartEvent, success, nil)
}

// TrackLogs sends a tracking event to mixpanel when the command okteto logs is executed
func TrackLogs(success, all bool) {
	props := map[string]any{
		"all": all,
	}
	track(logsEvent, success, props)
}

// TrackStatus sends a tracking event to mixpanel when the user uses the status command
func TrackStatus(success, showInfo bool) {
	props := map[string]any{
		"showInfo": showInfo,
	}
	track(statusEvent, success, props)
}

// TrackDoctor sends a tracking event to mixpanel when the user uses the doctor command
func TrackDoctor(success bool) {
	track(doctorEvent, success, nil)
}

func trackDisable(success bool) {
	track(disableEvent, success, nil)
}

func TrackBuildWithManifestVsDockerfile(isDockerfile bool) {
	props := map[string]any{
		"isDockerfile": isDockerfile,
	}
	track(buildWithManifestVsDockerfile, true, props)

}

// TrackBuild sends a tracking event to mixpanel when the user builds on remote
func TrackBuild(success bool) {
	track(buildEvent, success, nil)
}

// TrackBuildTransientError sends a tracking event to mixpanel when the user build fails because of a transient error
func TrackBuildTransientError(success bool) {
	track(buildTransientErrorEvent, success, nil)
}

// TrackDeployStack sends a tracking event to mixpanel when the user deploys a stack
func TrackDeployStack(success, isCompose bool) {
	props := map[string]any{
		"isCompose":  isCompose,
		"deployType": "stack",
	}
	track(deployStackEvent, success, props)
}

// TrackSignup sends a tracking event to mixpanel when the user signs up
func TrackSignup(success bool, userID string) {
	if err := mixpanelClient.Alias(get().MachineID, userID); err != nil {
		oktetoLog.Errorf("failed to alias %s to %s", get().MachineID, userID)
	}

	track(signupEvent, success, nil)
}

// TrackContext sends a tracking event to mixpanel when the user uses okteto context
func TrackContext(success bool) {
	if config.RunningInInstaller() {
		return
	}
	track(contextEvent, success, nil)
}

func TrackStackWarnings(warnings []string) {
	re := regexp.MustCompile(`\[(.*?)\]`)
	for _, warning := range warnings {
		found := re.FindString(warning)
		if found != "" {
			warning = strings.Replace(warning, found, "", 1)
		}
		props := map[string]any{
			"field": warning,
		}
		track(stackNotSupportedField, true, props)
	}
}

// TrackBuildPullError sends a tracking event to mixpanel when the build was successful but the image can't be pulled from registry
func TrackBuildPullError(success bool) {
	track(buildPullErrorEvent, success, nil)
}

// TrackContextDelete sends a tracking event to mixpanel indicating one or more contexts have been deleted
func TrackContextDelete(ctxs int, success bool) {
	props := map[string]any{
		"totalContextsDeleted": ctxs,
	}
	track(deleteContexts, success, props)
}

func track(event string, success bool, props map[string]any) {
	if !analyticsEnabled() {
		return
	}
	if props == nil {
		props = map[string]any{}
	}
	addTrackProperties(props, success)

	e := &mixpanel.Event{Properties: props}
	if err := mixpanelClient.Track(getTrackID(), event, e); err != nil {
		oktetoLog.Infof("Failed to send analytics: %s", err)
	}
}

// addTrackProperties adds the properties track() sends on every event.
// Must only be called after analyticsEnabled() returns true.
func addTrackProperties(props map[string]any, success bool) {
	// record the origin so events from nested okteto deploys and manifest dependencies ("okteto-deploy") can be told apart
	origin := config.GetDeployOrigin()

	mpOS := ""
	switch runtime.GOOS {
	case "darwin":
		mpOS = "Mac OS X"
	case "windows":
		mpOS = "Windows"
	case "linux":
		mpOS = "Linux"
	}

	props["$os"] = mpOS
	props["version"] = config.VersionString
	props["machine_id"] = get().MachineID
	if okteto.GetContext().ClusterType != "" {
		props["clusterType"] = okteto.GetContext().ClusterType
	}

	props["source"] = origin
	props["origin"] = origin
	props["success"] = success
	props["contextType"] = getContextType()
	props["isOkteto"] = okteto.GetContext().IsOkteto
	if termType := os.Getenv(model.TermEnvVar); termType == "" {
		props["term-type"] = "other"
	} else {
		props["term-type"] = termType
	}

	props["context"] = okteto.GetContext().CompanyName
	props["isTrial"] = okteto.GetContext().IsTrial
}

func disabledByOktetoAdmin() bool {
	return !okteto.GetContext().Analytics
}
