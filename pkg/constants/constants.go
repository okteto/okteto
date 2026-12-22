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

package constants

const (
	// OktetoNameEnvVar defines if the command is running inside okteto
	OktetoNameEnvVar = "OKTETO_NAME"

	// DevLabel indicates the deployment is in dev mode
	DevLabel = "dev.okteto.com"

	// OktetoURLAnnotation indicates the okteto cluster public url
	OktetoURLAnnotation = "dev.okteto.com/url"

	// OktetoDevModeAnnotation indicates the development mode in use (sync or hybrid)
	OktetoDevModeAnnotation = "dev.okteto.com/dev-mode"

	// OktetoExtension identifies the okteto extension in kubeconfig files
	OktetoExtension = "okteto"

	// OktetoSkipConfigCredentialsUpdate prevents the kubernetes config from being updated
	// with the okteto credentials
	OktetoSkipConfigCredentialsUpdate = "OKTETO_SKIP_CONFIG_CREDENTIALS_UPDATE"

	// OktetoDisableGitCredentialHelperEnvVar turns off Okteto's Git credential helper for GitHub:
	// remote runs don't install it, "okteto git-credential install" skips it and "get" gives nothing
	OktetoDisableGitCredentialHelperEnvVar = "OKTETO_DISABLE_GIT_CREDENTIAL_HELPER"

	// OktetoGitCredentialsEndpointEnvVar is the URL Okteto's Git credential helper gets the credentials from.
	// The backend sets it on the installer job. Remote runs get it as a build argument, from there or, when they
	// start from a laptop or CI, from the cluster metadata
	OktetoGitCredentialsEndpointEnvVar = "OKTETO_GIT_CREDENTIALS_ENDPOINT"

	// OktetoHomeEnvVar defines the path of okteto folder
	OktetoHomeEnvVar = "OKTETO_HOME"

	// KubeConfigEnvVar defines the path where kubeconfig is stored
	KubeConfigEnvVar = "KUBECONFIG"

	// OktetoWithinDeployCommandContextEnvVar defines if an okteto command is executed by deploy command
	OktetoWithinDeployCommandContextEnvVar = "OKTETO_WITHIN_DEPLOY_COMMAND_CONTEXT"

	// OktetoInheritedDivertEnvVar holds the divert configuration of a deploy, for the okteto deploys it runs in its
	// commands
	OktetoInheritedDivertEnvVar = "OKTETO_INHERITED_DIVERT"

	// OktetoDivertEnvVar is "false" on the commands and the dependencies of a deploy run with --divert=false, so the
	// okteto deploys among them ignore their divert configuration too
	OktetoDivertEnvVar = "OKTETO_DIVERT"

	// OktetoOriginEnvVar holds the origin of the action (cli, web, github-action, okteto-deploy...),
	// injected by the backend as a.Spec.Source and reported as trigger_source in analytics events.
	OktetoOriginEnvVar = "OKTETO_ORIGIN"

	// OktetoWorkflowIDEnvVar holds the workflow id injected by the backend when a deploy runs as part
	// of a workflow. When set, the CLI reuses it instead of generating a new one, so analytics events
	// correlate across the backend and CLI.
	OktetoWorkflowIDEnvVar = "OKTETO_WORKFLOW_ID"

	// OktetoParentWorkflowIDEnvVar holds the parent workflow id injected by the backend for nested
	// deploys, used to correlate a deploy with the workflow that triggered it.
	OktetoParentWorkflowIDEnvVar = "OKTETO_PARENT_WORKFLOW_ID"

	// OktetoDeployTypeEnvVar holds the deploy type injected by the backend, reported as deploy_type
	// in analytics events.
	OktetoDeployTypeEnvVar = "OKTETO_DEPLOY_TYPE"

	// OktetoFolderEnvVar defines the path of okteto folder
	OktetoFolderEnvVar = "OKTETO_FOLDER"

	// LastUpdatedAnnotation indicates update timestamp
	LastUpdatedAnnotation = "dev.okteto.com/last-updated"

	// TimeFormat is the format to use when storing timestamps as a string
	TimeFormat = "2006-01-02T15:04:05"

	// OktetoDeployRemote defines if deployment is executed remotely
	OktetoDeployRemote = "OKTETO_DEPLOY_REMOTE"

	// OktetoForceRemote defines whether a deploy/destroy operation is to be executed remotely
	OktetoForceRemote = "OKTETO_FORCE_REMOTE"

	// OktetoTlsCertBase64EnvVar defines the TLS certificate in base64 for --remote
	OktetoTlsCertBase64EnvVar = "OKTETO_TLS_CERT_BASE64"

	// OktetoInternalServerNameEnvVar defines the internal server name for --remote
	OktetoInternalServerNameEnvVar = "INTERNAL_SERVER_NAME"

	// OktetoInvalidateCacheEnvVar defines a random number to invalidate the "--remote" cache
	OktetoInvalidateCacheEnvVar = "OKTETO_INVALIDATE_CACHE"

	// OktetoPipelineRunnerImage defines image to use for remote deployments if empty
	OktetoPipelineRunnerImage = "okteto/pipeline-runner:1.0.2"

	// OktetoEnvFile defines the name for okteto env file
	OktetoEnvFile = "OKTETO_ENV"

	// OktetoProfilesEnvVar is a comma-separated list of the test container profiles to run with
	// 'okteto test'. It overrides the values of the --profile flag
	OktetoProfilesEnvVar = "OKTETO_PROFILES"

	// NamespaceStatusLabel label added to namespaces to indicate its status
	NamespaceStatusLabel = "space.okteto.com/status"

	// NamespaceStatusSleeping indicates that the namespace is sleeping
	NamespaceStatusSleeping = "Sleeping"

	// DevRegistry alias url for okteto registry
	DevRegistry = "okteto.dev"

	// GlobalRegistry alias url for okteto global registry
	GlobalRegistry = "okteto.global"

	// DefaultGlobalNamespace namespace where okteto app is running
	DefaultGlobalNamespace = "okteto"

	// OktetoGitBranchEnvVar is the name of the Git branch currently being deployed.
	OktetoGitBranchEnvVar = "OKTETO_GIT_BRANCH"

	// OktetoGitCommitEnvVar is the SHA1 hash of the last commit of the branch.
	OktetoGitCommitEnvVar = "OKTETO_GIT_COMMIT"

	// OktetoNamespaceLabel is the label used to identify the namespace where the resource lives
	OktetoNamespaceLabel = "dev.okteto.com/namespace"

	// OktetoDivertGatewayAPIDriver is the divert driver for gateway-api
	OktetoDivertGatewayAPIDriver = "gateway-api"

	// OktetoDivertLegacyNginxDriver is the deprecated name of the gateway-api divert driver
	OktetoDivertLegacyNginxDriver = "nginx"

	// OktetoDivertIstioDriver is the divert driver for istio
	OktetoDivertIstioDriver = "istio"

	// OktetoDivertBaggageHeader represents the baggage header
	OktetoDivertBaggageHeader = "baggage"

	// OktetoDivertHeaderName the default header name used by okteto to divert traffic
	OktetoDivertHeaderName = "okteto-divert"

	// OktetoDivertAnnotationTemplate annotation for the okteto mutation webhook to divert a virtual service
	OktetoDivertAnnotationTemplate = "divert.okteto.com/%s"

	// OktetoDeprecatedDivertAnnotationTemplate annotation for the okteto mutation webhook to divert a virtual service
	OktetoDeprecatedDivertAnnotationTemplate = "divert.okteto.com/%s-%s"

	// OktetoHybridModeFieldValue represents the hybrid mode field value
	OktetoHybridModeFieldValue = "hybrid"

	// OktetoSyncModeFieldValue represents the sync mode field value
	OktetoSyncModeFieldValue = "sync"

	// OktetoConfigMapVariablesField represents the field name related to variables section in config map
	OktetoConfigMapVariablesField = "variables"

	// OktetoDependencyEnvsKey the key on the config map that will store OKTETO_ENV values
	OktetoDependencyEnvsKey = "dependencyEnvs"

	// EnvironmentLabelKeyPrefix represents the prefix for the preview and pipeline labels
	EnvironmentLabelKeyPrefix = "label.okteto.com"

	// OktetoDeployableEnvVar Env variable containing the piece of Okteto manifest which is deployable in remote or local deploys
	OktetoDeployableEnvVar = "OKTETO_DEPLOYABLE"

	// OktetoIsPreviewEnvVar Env variable containing a boolean indicating if the environment is a preview environment
	OktetoIsPreviewEnvVar = "OKTETO_IS_PREVIEW_ENVIRONMENT"

	// OktetoIsRedeployEnvVar Env variable containing a boolean set by the installer indicating if the deploy is a redeploy of an existing development environment
	OktetoIsRedeployEnvVar = "OKTETO_IS_REDEPLOY"

	// CIEnvVar Env variable defines if the environment is a CI environment
	CIEnvVar = "CI"

	// OktetoSshAgentHostnameEnvVar Env variable defining the hostname where the SSH Agent is listening
	OktetoSshAgentHostnameEnvVar = "OKTETO_SSH_AGENT_HOSTNAME"

	// OktetoSshAgentPortEnvVar Env variable defining the port where the SSH Agent is listening
	OktetoSshAgentPortEnvVar = "OKTETO_SSH_AGENT_PORT"

	// OktetoSshAgentSocketEnvVar Env variable defining the socket where the ssh-forwarder will listen
	OktetoSshAgentSocketEnvVar = "OKTETO_SSH_AGENT_SOCKET"

	// OktetoInternalAPIIPEnvVar Env variable defining the internal IP of the Okteto API that remote builds reach its
	// internal routes through. It's empty when the installation doesn't publish a valid one
	OktetoInternalAPIIPEnvVar = "OKTETO_INTERNAL_API_IP"

	// OktetoOverlayEnvironmentEnvVar Env variable containing the namespaces that divert diverts from, separated by
	// commas
	OktetoOverlayEnvironmentEnvVar = "OKTETO_OVERLAY_ENVIRONMENT"

	// OktetoDivertedEnvironmentEnvVar Env variable containing the namespace of the diverted environment in divert
	OktetoDivertedEnvironmentEnvVar = "OKTETO_DIVERTED_ENVIRONMENT"

	// OktetoForceRedeployDependencies defines whether a deploy operation should redeploy dependencies
	OktetoForceRedeployDependencies = "OKTETO_FORCE_DEPLOY_DEPENDENCIES_FLAG"

	// OktetoForceDestroyDependencies defines whether a destroy operation should destroy dependencies
	OktetoForceDestroyDependencies = "OKTETO_FORCE_DESTROY_DEPENDENCIES_FLAG"

	// OktetoIsDependencyEnvVar defines if the command is executed inside a dependency
	OktetoIsDependencyEnvVar = "OKTETO_IS_DEPENDENCY"

	// OktetoManagedPodEnvVar defines if the pod is executed inside a ns managed by okteto
	OktetoManagedPodEnvVar = "OKTETO_MANAGED_POD"

	// OktetoHelm4EnabledEnvVar defines if Helm 4 should be used as the default helm binary
	OktetoHelm4EnabledEnvVar = "OKTETO_HELM_4_ENABLED"
)
