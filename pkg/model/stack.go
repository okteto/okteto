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

package model

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/compose-spec/godotenv"
	"github.com/okteto/okteto/pkg/build"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/discovery"
	"github.com/okteto/okteto/pkg/env"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/filesystem"
	"github.com/okteto/okteto/pkg/format"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model/forward"
	"github.com/okteto/okteto/pkg/model/utils"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v2"
	apiv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

const (
	// stackSupportEnabledEnvVar is the environment variable to know if we should use compose or stacks
	stackSupportEnabledEnvVar = "OKTETO_SUPPORT_STACKS_ENABLED"
	// defaultValueStackSupportEnabledEnvVar is the default value for stackSupportEnabledEnvVar
	defaultValueStackSupportEnabledEnvVar = false
)

var (
	errBadStackName     = "must consist of lower case alphanumeric characters or '-', and must start and end with an alphanumeric character"
	deprecatedManifests = []string{"stack.yml", "stack.yaml"}
	errDependsOn        = errors.New("invalid depends_on")

	stackDeprecationWarningOnce = sync.Once{}
)

// Stack represents an okteto stack
type Stack struct {
	Volumes   map[string]*VolumeSpec `yaml:"volumes,omitempty"`
	Services  ComposeServices        `yaml:"services,omitempty"`
	Endpoints EndpointSpec           `yaml:"endpoints,omitempty"`
	Name      string                 `yaml:"name"`
	Namespace string                 `yaml:"namespace,omitempty"`
	Context   string                 `yaml:"context,omitempty"`
	Warnings  StackWarnings          `yaml:"-"`
	Manifest  []byte                 `yaml:"-"`
	Paths     []string               `yaml:"-"`
	IsCompose bool                   `yaml:"-"`
}

// ComposeServices represents the services declared in the compose
type ComposeServices map[string]*Service

func (cs ComposeServices) getNames() []string {
	names := []string{}
	for k := range cs {
		names = append(names, k)
	}
	return names
}

// EndpointMode represents the endpoint mode for a service
type EndpointMode string

const (
	// EndpointModeVIP assigns the service a virtual IP (VIP) that acts as the front end
	// for clients to reach the service on a network. This is the default mode.
	EndpointModeVIP EndpointMode = "vip"

	// EndpointModeDNSRR sets up DNS entries for the service such that a DNS query
	// for the service name returns a list of IP addresses (DNS round-robin)
	EndpointModeDNSRR EndpointMode = "dnsrr"
)

// Service represents an okteto stack service
type Service struct {
	Healtcheck         *HealthCheck          `yaml:"healthcheck,omitempty"`
	Labels             Labels                `json:"labels,omitempty" yaml:"labels,omitempty"`
	Resources          *StackResources       `yaml:"resources,omitempty"` // For okteto stack only
	NodeSelector       Selector              `json:"x-node-selector,omitempty" yaml:"x-node-selector,omitempty"`
	EnableServiceLinks *bool                 `json:"x-enable-service-links,omitempty" yaml:"x-enable-service-links,omitempty"`
	ServiceAccount     string                `json:"x-okteto-service-account,omitempty" yaml:"x-okteto-service-account,omitempty"`
	User               *StackSecurityContext `yaml:"user,omitempty"`
	DependsOn          DependsOn             `yaml:"depends_on,omitempty"`
	Build              *build.Info           `yaml:"build,omitempty"`
	IdentityToken      *ServiceIdentityToken `json:"x-okteto-identity-token,omitempty" yaml:"x-okteto-identity-token,omitempty"`
	Workdir            string                `yaml:"workdir,omitempty"`
	Image              string                `yaml:"image,omitempty"`
	RestartPolicy      apiv1.RestartPolicy   `yaml:"restart,omitempty"`

	Environment     env.Environment      `yaml:"environment,omitempty"`
	Ports           []Port               `yaml:"ports,omitempty"`
	Volumes         []build.VolumeMounts `yaml:"volumes,omitempty"`
	CapAdd          []apiv1.Capability   `yaml:"cap_add,omitempty"`
	CapDrop         []apiv1.Capability   `yaml:"cap_drop,omitempty"`
	VolumeMounts    []build.VolumeMounts `yaml:"-"`
	EnvFiles        env.Files            `yaml:"env_file,omitempty"`
	Command         Command              `yaml:"command,omitempty"`
	Annotations     Annotations          `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	Entrypoint      Entrypoint           `yaml:"entrypoint,omitempty"`
	StopGracePeriod int64                `yaml:"stop_grace_period,omitempty"`

	Replicas     int32 `yaml:"replicas,omitempty"` // For okteto stack only
	BackOffLimit int32 `yaml:"max_attempts,omitempty"`

	Public bool `yaml:"public,omitempty"` // For okteto stack only

	EndpointMode EndpointMode `yaml:"endpoint_mode,omitempty"` // For compose services.deploy.endpoint_mode

	optionalEnvFiles map[string]bool
}

// minIdentityTokenExpirationSeconds is the minimum expiration (in seconds) the kubelet accepts for a projected service account token
const minIdentityTokenExpirationSeconds int64 = 600

// ServiceIdentityToken projects a Kubernetes ServiceAccount token into the service container so the
// application can authenticate against OIDC-based identity providers (e.g. AWS STS web identity
// federation) without static credentials. The token is audience-scoped and refreshed automatically
// by the kubelet.
type ServiceIdentityToken struct {
	ExpirationSeconds *IdentityTokenExpiration `json:"expiration_seconds,omitempty" yaml:"expiration_seconds,omitempty"`
	Audience          string                   `json:"audience,omitempty" yaml:"audience,omitempty"`
	MountPath         string                   `json:"mount_path,omitempty" yaml:"mount_path,omitempty"`
}

// IdentityTokenExpiration is the projected token expiration in seconds. It unmarshals from either a
// YAML integer (the common case, e.g. expiration_seconds: 3600) or a numeric string, so a value
// supplied through environment-variable expansion (e.g. expiration_seconds: ${EXP}) — which arrives as
// a string after manifest expansion — is parsed correctly.
type IdentityTokenExpiration int64

// StackSecurityContext defines which user and group to use
type StackSecurityContext struct {
	RunAsUser  *int64 `json:"runAsUser,omitempty" yaml:"runAsUser,omitempty"`
	RunAsGroup *int64 `json:"runAsGroup,omitempty" yaml:"runAsGroup,omitempty"`
}

type VolumeSpec struct {
	Labels      Labels      `yaml:"labels,omitempty"`
	Annotations Annotations `yaml:"annotations,omitempty"`
	Size        Quantity    `json:"size,omitempty" yaml:"size,omitempty"`
	Class       string      `json:"class,omitempty" yaml:"class,omitempty"`
}
type Envs struct {
	List env.Environment
}
type HealthCheck struct {
	HTTP        *HTTPHealtcheck `yaml:"http,omitempty"`
	Test        HealtcheckTest  `yaml:"test,omitempty"`
	Interval    time.Duration   `yaml:"interval,omitempty"`
	Timeout     time.Duration   `yaml:"timeout,omitempty"`
	Retries     int             `yaml:"retries,omitempty"`
	StartPeriod time.Duration   `yaml:"start_period,omitempty"`
	Disable     bool            `yaml:"disable,omitempty"`
	Liveness    bool            `yaml:"x-okteto-liveness,omitempty"`
	Readiness   bool            `default:"true" yaml:"x-okteto-readiness,omitempty"`
}

type HTTPHealtcheck struct {
	Path string `yaml:"path,omitempty"`
	Port int32  `yaml:"port,omitempty"`
}

type HealtcheckTest []string

// StackResources represents okteto stack resources
type StackResources struct {
	Limits   ServiceResources `json:"limits,omitempty" yaml:"limits,omitempty"`
	Requests ServiceResources `json:"requests,omitempty" yaml:"requests,omitempty"`
}

// ServiceResources represents okteto stack service resources
type ServiceResources struct {
	CPU     Quantity        `json:"cpu,omitempty" yaml:"cpu,omitempty"`
	Memory  Quantity        `json:"memory,omitempty" yaml:"memory,omitempty"`
	Storage StorageResource `json:"storage,omitempty" yaml:"storage,omitempty"`
}

// StorageResource represents an okteto stack service storage resource
type StorageResource struct {
	Size  Quantity `json:"size,omitempty" yaml:"size,omitempty"`
	Class string   `json:"class,omitempty" yaml:"class,omitempty"`
}

// Quantity represents a resource quantity (cpu, memory or storage size) of an okteto stack service
type Quantity struct {
	Value resource.Quantity
}

type PortInterface interface {
	GetHostPort() int32
	GetContainerPort() int32
	GetProtocol() apiv1.Protocol
}

type Port struct {
	Protocol      apiv1.Protocol
	HostPort      int32
	ContainerPort int32
}

func (p Port) GetHostPort() int32          { return p.HostPort }
func (p Port) GetContainerPort() int32     { return p.ContainerPort }
func (p Port) GetProtocol() apiv1.Protocol { return p.Protocol }

type EndpointSpec map[string]Endpoint

// Endpoint represents an okteto stack ingress
type Endpoint struct {
	Labels      Labels         `json:"labels,omitempty" yaml:"labels,omitempty"`
	Annotations Annotations    `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	Rules       []EndpointRule `yaml:"rules,omitempty"`
}

// CommandStack represents an okteto stack command
type CommandStack struct {
	Values []string
}

// ArgsStack represents okteto stack args
type ArgsStack struct {
	Values []string
}

// EndpointRule represents an okteto ingress rule
type EndpointRule struct {
	Path    string `yaml:"path,omitempty"`
	Service string `yaml:"service,omitempty"`
	Port    int32  `yaml:"port,omitempty"`
}

type StackWarnings struct {
	NotSupportedFields  []string          `yaml:"-"`
	SanitizedServices   map[string]string `yaml:"-"`
	VolumeMountWarnings []string          `yaml:"-"`
}
type DependsOn map[string]DependsOnConditionSpec

type DependsOnConditionSpec struct {
	Required  *bool              `json:"required,omitempty" yaml:"required,omitempty"`
	Condition DependsOnCondition `json:"condition,omitempty" yaml:"condition,omitempty"`
	Restart   bool               `json:"restart,omitempty" yaml:"restart,omitempty"`
}

type DependsOnCondition string

const (
	DependsOnServiceHealthy DependsOnCondition = "service_healthy"

	DependsOnServiceRunning DependsOnCondition = "service_started"

	DependsOnServiceCompleted DependsOnCondition = "service_completed_successfully"
)

// GetStackFromPath returns an okteto stack object from a given file
func GetStackFromPath(name, stackPath string, isCompose bool, fs afero.Fs) (*Stack, error) {
	b, err := os.ReadFile(stackPath)
	if err != nil {
		return nil, err
	}

	if isEmptyManifestFile(b) {
		return nil, fmt.Errorf("%w: %s", oktetoErrors.ErrInvalidManifest, oktetoErrors.ErrEmptyManifest)
	}

	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := os.Chdir(cwd); err != nil {
			oktetoLog.Infof("failed to change directory to %s: %s", cwd, err)
		}
	}()

	stackWorkingDir := filesystem.GetWorkdirFromManifestPath(stackPath)
	if err := os.Chdir(stackWorkingDir); err != nil {
		return nil, err
	}
	stackPath = filesystem.GetManifestPathFromWorkdir(stackPath, stackWorkingDir)

	s, err := ReadStack(b, isCompose)
	if err != nil {
		return nil, err
	}
	s.Paths = []string{stackPath}
	s.Name, err = getStackName(name, stackPath, s.Name)
	if err != nil {
		return nil, err
	}

	if endpoint, ok := s.Endpoints[""]; ok {
		// s.Name should be sanitized and compliant with url format
		s.Endpoints[format.ResourceK8sMetaString(s.Name)] = endpoint
		delete(s.Endpoints, "")
	}

	stackDir, err := filepath.Abs(filepath.Dir(stackPath))
	if err != nil {
		return nil, err
	}

	for svcName, svc := range s.Services {
		if err := loadEnvFiles(svc, svcName); err != nil {
			return nil, err
		}
		if svc.Build == nil {
			continue
		}

		if uri, err := url.ParseRequestURI(svc.Build.Context); err == nil || (uri != nil && (uri.Scheme != "" || uri.Host != "")) {
			svc.Build.Dockerfile = ""
		} else {
			svc.Build.Context = loadAbsPath(stackDir, svc.Build.Context, fs)
			svc.Build.Dockerfile = loadAbsPath(svc.Build.Context, svc.Build.Dockerfile, fs)
		}
		copy(svc.Build.VolumesToInclude, svc.Volumes)
	}
	return s, nil
}

// getStackName returns the stack name based on the following criteria
//   - If `name` is set, that value is used as stack name. This represents the value provided by
//     the user with `--name`
//   - If `actualStackName` is provided, that is the value used. This represents the value provided
//     in the okteto-stack file with the property `name`
//   - If none of them is provided, we get the name from the repository (if any) in the folder where
//     the stack/compose file is (`stackPath`)
//   - If no repository is found, we get the name from the folder where the stack/compose file is (`stackPath`)
func getStackName(name, stackPath, actualStackName string) (string, error) {
	if name != "" {
		if err := os.Setenv(constants.OktetoNameEnvVar, name); err != nil {
			return "", err
		}
		return name, nil
	}
	if actualStackName == "" {
		nameEnvVar := os.Getenv(constants.OktetoNameEnvVar)
		if nameEnvVar != "" {
			// this name might not be sanitized when running at pipeline installer
			return nameEnvVar, nil
		}
		name, err := getValidNameFromGitRepo(filepath.Dir(stackPath))
		if err != nil {
			name, err = utils.GetValidNameFromFolder(filepath.Dir(stackPath))
			if err != nil {
				return "", err
			}
		}
		if err := os.Setenv(constants.OktetoNameEnvVar, name); err != nil {
			return "", err
		}
		return name, nil
	}
	if err := os.Setenv(constants.OktetoNameEnvVar, actualStackName); err != nil {
		return "", err
	}
	return actualStackName, nil
}

// getValidNameFromGitRepo returns a name from a repository url
func getValidNameFromGitRepo(folder string) (string, error) {
	repo, err := utils.GetRepositoryURL(folder)
	if err != nil {
		return "", err
	}
	name := utils.TranslateURLToName(repo)
	return name, nil
}

// ReadStack reads an okteto stack
func ReadStack(bytes []byte, isCompose bool) (*Stack, error) {
	s := &Stack{
		Manifest:  bytes,
		IsCompose: isCompose,
	}
	expandedManifest, err := ExpandStackEnvs(bytes)
	if err != nil {
		return nil, err
	}

	if err := yaml.UnmarshalStrict(expandedManifest, s); err != nil {
		if strings.HasPrefix(err.Error(), "yaml: unmarshal errors:") {
			var sb strings.Builder
			_, _ = sb.WriteString("Invalid compose manifest:\n")
			l := strings.Split(err.Error(), "\n")
			for i := 1; i < len(l); i++ {
				e := strings.TrimSuffix(l[i], "in type model.Stack")
				e = strings.TrimSpace(e)
				_, _ = sb.WriteString(fmt.Sprintf("    - %s\n", e))
			}

			_, _ = sb.WriteString("    See https://okteto.com/docs/reference/docker-compose/ for details")
			return nil, errors.New(sb.String())
		}
		if errors.Is(err, oktetoErrors.ErrServiceEmpty) {
			return nil, err
		}

		msg := strings.Replace(err.Error(), "yaml: unmarshal errors:", "invalid compose manifest:", 1)
		msg = strings.TrimSuffix(msg, "in type model.Stack")
		return nil, errors.New(msg)
	}
	for svcName, svc := range s.Services {
		if svc.Build != nil {

			svc.Build.SetBuildDefaults()
		}
		if svc.Resources.Requests.Storage.Size.Value.Cmp(resource.MustParse("0")) == 0 {
			svc.Resources.Requests.Storage.Size.Value = resource.MustParse("1Gi")
		}

		if svc.IsJob() {
			for idx, volume := range svc.Volumes {
				volumeName := fmt.Sprintf("pvc-%s-0", svcName)
				if volume.LocalPath == "" {
					volume.LocalPath = volumeName
					s.Volumes[volumeName] = &VolumeSpec{Size: svc.Resources.Requests.Storage.Size}
				}
				svc.Volumes[idx] = volume

			}
		}
	}
	for _, volume := range s.Volumes {
		if volume.Size.Value.Cmp(resource.MustParse("0")) == 0 {
			volume.Size.Value = resource.MustParse("1Gi")
		}
	}
	return s, nil
}

func (svc *Service) ignoreSyncVolumes() {
	notIgnoredVolumes := make([]build.VolumeMounts, 0)
	wd, err := os.Getwd()
	if err != nil {
		oktetoLog.Info("could not get wd to ignore sync volumes")
	}
	for _, volume := range svc.VolumeMounts {
		if filepath.IsAbs(volume.LocalPath) {
			relPath, err := filepath.Rel(wd, volume.LocalPath)
			if err != nil {
				oktetoLog.Infof("could not get rel: %s", err)
			}
			volume.LocalPath = relPath
		}
		if filesystem.FileExists(volume.LocalPath) {
			notIgnoredVolumes = append(notIgnoredVolumes, volume)
			continue
		}
		if !strings.HasPrefix(volume.LocalPath, "/") {
			notIgnoredVolumes = append(notIgnoredVolumes, volume)
		}
	}
	svc.VolumeMounts = notIgnoredVolumes
}

// ToDev translates a service into a dev
func (svc *Service) ToDev(svcName string) (*Dev, error) {
	d := NewDev()
	for _, p := range svc.Ports {
		if p.HostPort != 0 {
			d.Forward = append(d.Forward, forward.Forward{Local: int(p.HostPort), Remote: int(p.ContainerPort)})
		}
	}
	for _, v := range svc.VolumeMounts {
		if pathExistsAndDir(v.LocalPath) {
			d.Sync.Folders = append(d.Sync.Folders, SyncFolder(v))
		}
	}
	d.Command = svc.Command
	d.EnvFiles = svc.EnvFiles
	d.Environment = svc.Environment
	d.Name = svcName
	err := d.SetDefaults()
	if err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Stack) Validate() error {
	// in case name is coming from option "name" at deploy this might not be sanitized
	if err := validateStackName(format.ResourceK8sMetaString(s.Name)); err != nil {
		return fmt.Errorf("invalid compose name: %w", err)
	}
	if len(s.Services) == 0 {
		return fmt.Errorf("invalid stack: 'services' cannot be empty")
	}

	for endpointName, endpoint := range s.Endpoints {
		for _, endpointRule := range endpoint.Rules {
			if service, ok := s.Services[endpointRule.Service]; ok {
				if !IsPortInService(endpointRule.Port, service.Ports) {
					return fmt.Errorf("invalid endpoint '%s': service '%s' does not have port '%d'", endpointName, endpointRule.Service, endpointRule.Port)
				}
			}
		}
	}

	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	for name, svc := range s.Services {
		if err := validateStackName(name); err != nil {
			return fmt.Errorf("invalid service name '%s': %s", name, err)
		}

		if svc.Image == "" && svc.Build == nil {
			return fmt.Errorf("invalid service '%s': image cannot be empty", name)
		}

		for _, v := range svc.VolumeMounts {
			if svc.Build == nil && filesystem.FileExists(v.LocalPath) {
				continue
			}
			if _, err := filepath.Rel(wd, v.LocalPath); err != nil {
				s.Warnings.VolumeMountWarnings = append(s.Warnings.VolumeMountWarnings, fmt.Sprintf("[%s]: volume '%s:%s' will be ignored. You can synchronize code to your containers using 'okteto up'. More information available here: https://okteto.com/docs/reference/okteto-cli/#up", name, v.LocalPath, v.RemotePath))
			}
			if !strings.HasPrefix(v.RemotePath, "/") {
				return fmt.Errorf("invalid volume '%s' in service '%s': must be an absolute path", v.ToString(), name)
			}
		}
		svc.ignoreSyncVolumes()
	}
	return s.Services.ValidateDependsOn(s.Services.getNames())
}

// validateStackName checks if the name is compliant
// name param is sanitized
func validateStackName(name string) error {
	if name == "" {
		return fmt.Errorf("name cannot be empty")
	}
	if ValidKubeNameRegex.MatchString(name) {
		return fmt.Errorf("%s", errBadStackName)
	}
	if strings.HasPrefix(name, "-") || strings.HasSuffix(name, "-") {
		return fmt.Errorf("%s", errBadStackName)
	}
	return nil
}

type errDependsOnItself struct {
	service string
}

func (e *errDependsOnItself) Error() string {
	return fmt.Sprintf("%s: Service '%s' cannot depend on itself.", errDependsOn.Error(), e.service)
}

func (e *errDependsOnItself) Unwrap() error {
	return errDependsOn
}

type errDependsOnUndefined struct {
	svc          string
	dependentSvc string
}

func (e *errDependsOnUndefined) Error() string {
	return fmt.Errorf("%w: Service '%s' depends on service '%s' which is undefined", errDependsOn, e.svc, e.dependentSvc).Error()
}

func (e *errDependsOnUndefined) Unwrap() error {
	return errDependsOn
}

func (cs ComposeServices) ValidateDependsOn(svcs []string) error {
	for _, svcName := range svcs {
		svc, ok := cs[svcName]
		if !ok {
			return fmt.Errorf("service '%s' is not defined in the stack", svcName)
		}
		for dependentSvc, condition := range svc.DependsOn {
			if svcName == dependentSvc {
				return &errDependsOnItself{service: svcName}
			}
			if _, ok := cs[dependentSvc]; !ok {
				return &errDependsOnUndefined{svc: svcName, dependentSvc: dependentSvc}
			}
			if condition.Condition == DependsOnServiceCompleted && !cs[dependentSvc].IsJob() {
				return fmt.Errorf("%w: Service '%s' is not a job. Please make sure the 'restart_policy' is not set to 'always' in service '%s' ", errDependsOn, dependentSvc, dependentSvc)
			}
		}
	}

	dependencyCycle := utils.GetDependentCyclic(cs.toGraph())
	if len(dependencyCycle) > 0 {
		svcsDependents := fmt.Sprintf("%s and %s", strings.Join(dependencyCycle[:len(dependencyCycle)-1], ", "), dependencyCycle[len(dependencyCycle)-1])
		return fmt.Errorf("%w: There was a cyclic dependency between %s", errDependsOn, svcsDependents)
	}
	return nil
}

// GetLabelSelector returns the label selector for the stack name
func (s *Stack) GetLabelSelector() string {
	// we need to sanitize the stack name in case this is overridden by the deploy options name
	return fmt.Sprintf("%s=%s", StackNameLabel, format.ResourceK8sMetaString(s.Name))
}

// GetStackConfigMapName returns the configmap name for the stack
func GetStackConfigMapName(stackName string) string {
	// we need to sanitize the stack name in case this is overridden by the deploy options name
	return fmt.Sprintf("okteto-%s", format.ResourceK8sMetaString(stackName))
}

func IsPortInService(port int32, ports []Port) bool {
	for _, p := range ports {
		if p.ContainerPort == port {
			return true
		}
	}
	return false
}

// SetLastBuiltAnnotation sets the last built annotation timestamp of the service
func (svc *Service) SetLastBuiltAnnotation() {
	if svc.Annotations == nil {
		svc.Annotations = Annotations{}
	}
	svc.Annotations[LastBuiltAnnotation] = time.Now().UTC().Format(constants.TimeFormat)
}

// IsAlreadyAdded checks if a port is already on port list
func IsAlreadyAdded(p PortInterface, ports []Port) bool {
	for _, port := range ports {
		if port.GetContainerPort() == p.GetContainerPort() {
			oktetoLog.Infof("Port '%d:%d' is already declared on port '%d:%d'", p.GetHostPort(), p.GetContainerPort(), port.GetHostPort(), port.GetContainerPort())
			return true
		}
	}
	return false
}

func IsAlreadyAddedExpose(p Port, ports []Port) bool {
	for _, port := range ports {
		if p.HostPort == 0 && (port.ContainerPort == p.ContainerPort || port.HostPort == p.ContainerPort) {
			oktetoLog.Infof("Expose port '%d:%d' is already declared on port '%d:%d'", p.HostPort, p.ContainerPort, port.HostPort, port.ContainerPort)
			return true

		} else if p.HostPort != 0 && (port.ContainerPort == p.ContainerPort || port.ContainerPort == p.HostPort || port.HostPort == p.HostPort || port.HostPort == p.ContainerPort) {
			oktetoLog.Infof("Expose port '%d:%d' is already declared on port '%d:%d'", p.HostPort, p.ContainerPort, port.HostPort, port.ContainerPort)
			return true
		}
	}
	return false
}

func GroupWarningsBySvc(fields []string) []string {
	notSupportedMap := make(map[string][]string)
	result := make([]string, 0)
	for _, field := range fields {

		if strings.Contains(field, "[") {
			bracketStart := strings.Index(field, "[")
			bracketEnds := strings.Index(field, "]")

			svcName := field[bracketStart+1 : bracketEnds]

			beforeBrackets := field[:bracketStart]
			afterBrackets := field[bracketEnds+1:]
			field = beforeBrackets + "[%s]" + afterBrackets
			if elem, ok := notSupportedMap[field]; ok {
				elem = append(elem, svcName)
				notSupportedMap[field] = elem
			} else {
				notSupportedMap[field] = []string{svcName}
			}
		} else {
			result = append(result, field)
		}
	}
	for f, svcNames := range notSupportedMap {
		names := strings.Join(svcNames, ", ")
		result = append(result, fmt.Sprintf(f, names))
	}
	return result
}

func isInVolumesTopLevelSection(volumeName string, s *Stack) bool {
	_, ok := s.Volumes[volumeName]
	return ok
}

func (svc *Service) IsDeployment() bool {
	return len(svc.Volumes) == 0 && (svc.RestartPolicy == apiv1.RestartPolicyAlways || (svc.RestartPolicy == apiv1.RestartPolicyOnFailure && svc.BackOffLimit == 0))
}
func (svc *Service) IsStatefulset() bool {
	return len(svc.Volumes) != 0 && (svc.RestartPolicy == apiv1.RestartPolicyAlways || (svc.RestartPolicy == apiv1.RestartPolicyOnFailure && svc.BackOffLimit == 0))
}
func (svc *Service) IsJob() bool {
	return svc.RestartPolicy == apiv1.RestartPolicyNever || (svc.RestartPolicy == apiv1.RestartPolicyOnFailure && svc.BackOffLimit != 0)
}

func (stack *Stack) Merge(otherStack *Stack) *Stack {
	if stack == nil {
		return otherStack
	}
	if otherStack.Namespace != "" {
		stack.Namespace = otherStack.Namespace
	}
	// Merge per key so an override file only replaces the entries it declares
	// instead of dropping everything defined in the base file.
	if len(otherStack.Endpoints) > 0 {
		if stack.Endpoints == nil {
			stack.Endpoints = EndpointSpec{}
		}
		for name, endpoint := range otherStack.Endpoints {
			stack.Endpoints[name] = endpoint
		}
	}
	if len(otherStack.Volumes) > 0 {
		if stack.Volumes == nil {
			stack.Volumes = map[string]*VolumeSpec{}
		}
		for name, volume := range otherStack.Volumes {
			stack.Volumes[name] = volume
		}
	}
	stack.Paths = append(stack.Paths, otherStack.Paths...)
	stack = stack.mergeServices(otherStack)
	return stack
}

func (stack *Stack) mergeServices(otherStack *Stack) *Stack {
	for svcName, svc := range otherStack.Services {
		if _, ok := stack.Services[svcName]; !ok {
			stack.Services[svcName] = svc
			continue
		}
		resultSvc := stack.Services[svcName]
		if svc.Image != "" {
			resultSvc.Image = svc.Image
		}
		if svc.RestartPolicy != apiv1.RestartPolicyAlways {
			resultSvc.RestartPolicy = svc.RestartPolicy
		}
		if svc.Workdir != "" {
			resultSvc.Workdir = svc.Workdir
		}
		if svc.Replicas != 1 {
			resultSvc.Replicas = svc.Replicas
		}
		if svc.StopGracePeriod != 0 {
			resultSvc.StopGracePeriod = svc.StopGracePeriod
		}
		if svc.BackOffLimit != 0 {
			resultSvc.BackOffLimit = svc.BackOffLimit
		}
		if svc.Build != nil {
			resultSvc.Build = svc.Build
		}
		if svc.Healtcheck != nil {
			resultSvc.Healtcheck = svc.Healtcheck
		}

		if len(svc.CapAdd) > 0 {
			resultSvc.CapAdd = svc.CapAdd
		}
		if len(svc.CapDrop) > 0 {
			resultSvc.CapDrop = svc.CapDrop
		}

		if len(svc.Entrypoint.Values) > 0 {
			resultSvc.Entrypoint = svc.Entrypoint
		}
		if len(svc.Command.Values) > 0 {
			resultSvc.Command = svc.Command
		}
		if len(svc.EnvFiles) > 0 {
			resultSvc.EnvFiles = svc.EnvFiles
		}
		// Merge per key so an override file only replaces the entries it declares
		// instead of dropping everything defined in the base file.
		if len(svc.DependsOn) > 0 {
			resultSvc.DependsOn = mergeMaps(resultSvc.DependsOn, svc.DependsOn)
		}
		if len(svc.Environment) > 0 {
			resultSvc.Environment = mergeEnvironment(resultSvc.Environment, svc.Environment)
		}
		if len(svc.Labels) > 0 {
			resultSvc.Labels = mergeMaps(resultSvc.Labels, svc.Labels)
		}
		if len(svc.Annotations) > 0 {
			resultSvc.Annotations = mergeMaps(resultSvc.Annotations, svc.Annotations)
		}
		if len(svc.NodeSelector) > 0 {
			resultSvc.NodeSelector = svc.NodeSelector
		}
		if svc.EnableServiceLinks != nil {
			resultSvc.EnableServiceLinks = svc.EnableServiceLinks
		}
		if svc.ServiceAccount != "" {
			resultSvc.ServiceAccount = svc.ServiceAccount
		}
		if svc.IdentityToken != nil {
			resultSvc.IdentityToken = svc.IdentityToken
		}
		if len(svc.Ports) > 0 {
			resultSvc.Ports = svc.Ports
		}
		if len(svc.Volumes) > 0 {
			resultSvc.Volumes = svc.Volumes
			resultSvc.VolumeMounts = svc.VolumeMounts
		}
		if !svc.Resources.IsDefaultValue() {
			resultSvc.Resources = svc.Resources
		}
	}
	return stack
}

// mergeMaps returns a new map with the entries of both maps. If a key is in both, override wins
func mergeMaps[M ~map[string]V, V any](base, override M) M {
	result := make(M, len(base)+len(override))
	maps.Copy(result, base)
	maps.Copy(result, override)
	return result
}

// mergeEnvironment returns a new list with the variables of both lists, sorted by name.
// If a variable is in both, override wins
func mergeEnvironment(base, override env.Environment) env.Environment {
	values := make(map[string]string, len(base)+len(override))
	for _, envVar := range base {
		values[envVar.Name] = envVar.Value
	}
	for _, envVar := range override {
		values[envVar.Name] = envVar.Value
	}
	result := make(env.Environment, 0, len(values))
	for _, name := range slices.Sorted(maps.Keys(values)) {
		result = append(result, env.Var{Name: name, Value: values[name]})
	}
	return result
}

func (r *StackResources) IsDefaultValue() bool {
	if r == nil {
		return true
	}
	if r.Limits.IsDefaultValue() && r.Requests.IsDefaultValue() {
		return true
	}
	return false
}

func (svcResources *ServiceResources) IsDefaultValue() bool {
	return svcResources.CPU.Value.IsZero() && svcResources.Memory.Value.IsZero() && svcResources.Storage.Size.Value.IsZero() && svcResources.Storage.Class == ""
}

// isFileCompose checks if the path is a compose file
// if the env var OKTETO_SUPPORT_STACKS_ENABLED is not set or is false, it will return true for any file no matter the name
// if the env var is set to true, it will only return true for files that start with "compose", "docker-compose" or "okteto-compose"
func isFileCompose(path string) bool {
	base := filepath.Base(path)
	isComposeFileName := strings.HasPrefix(base, "compose") || strings.HasPrefix(base, "docker-compose") || strings.HasPrefix(base, "okteto-compose")
	isStackSupported := env.LoadBooleanOrDefault(stackSupportEnabledEnvVar, defaultValueStackSupportEnabledEnvVar)
	if !isStackSupported {
		oktetoLog.Infof("%s is set to false. File will be treated as compose", stackSupportEnabledEnvVar)
		return true
	}

	oktetoLog.Infof("%s is set to true. Detecting if file is compose by name", stackSupportEnabledEnvVar)
	return isComposeFileName
}

func warnAboutComposeFileName(path string) {
	base := filepath.Base(path)
	isComposeFileName := strings.HasPrefix(base, "compose") || strings.HasPrefix(base, "docker-compose") || strings.HasPrefix(base, "okteto-compose")
	isStackSupported := env.LoadBooleanOrDefault(stackSupportEnabledEnvVar, defaultValueStackSupportEnabledEnvVar)
	if !isComposeFileName && isStackSupported {
		stackDeprecationWarningOnce.Do(func() {
			oktetoLog.Warning(`Okteto Stack syntax is deprecated.
    Please consider migrating to Docker Compose syntax: https://community.okteto.com/t/important-update-migrating-from-okteto-stacks-to-docker-compose/1262`)
		})
	}
}

// LoadStack loads an okteto stack manifest checking "yml" and "yaml"
func LoadStack(name string, stackPaths []string, validate bool, fs afero.Fs) (*Stack, error) {
	var resultStack *Stack

	if len(stackPaths) == 0 {
		dir, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		stack, err := inferStack(dir, name, fs)
		if err != nil {
			return nil, err
		}
		resultStack = resultStack.Merge(stack)

	} else {
		for _, stackPath := range stackPaths {
			if filesystem.FileExists(stackPath) {
				stack, err := getStack(name, stackPath, fs)
				if err != nil {
					return nil, err
				}

				resultStack = resultStack.Merge(stack)
				continue
			}
			return nil, fmt.Errorf("'%s' does not exist", stackPath)
		}
	}
	if validate {
		if err := resultStack.Validate(); err != nil {
			return nil, err
		}
	}
	for _, path := range resultStack.Paths {
		warnAboutComposeFileName(path)
	}

	return resultStack, nil
}

func inferStack(wd, name string, fs afero.Fs) (*Stack, error) {
	composePath, err := discovery.GetComposePath(wd)
	if err != nil {
		return nil, err
	}
	return getStack(name, composePath, fs)
}

func getStack(name, manifestPath string, fs afero.Fs) (*Stack, error) {
	var isCompose bool
	if isDeprecatedExtension(manifestPath) {
		deprecatedFile := filepath.Base(manifestPath)
		oktetoLog.Warning("The file %s will be deprecated as a default compose file name in a future version. Please consider renaming your compose file to 'okteto-stack.yml'", deprecatedFile)
	}
	if isFileCompose(manifestPath) {
		isCompose = true
	}
	stack, err := GetStackFromPath(name, manifestPath, isCompose, fs)
	if err != nil {
		return nil, err
	}
	overrideStack, err := getOverrideFile(manifestPath, fs)
	if err == nil {
		oktetoLog.Info("override file detected. Merging it")
		stack = stack.Merge(overrideStack)
	}
	return stack, nil
}

func isDeprecatedExtension(stackPath string) bool {
	base := filepath.Base(stackPath)
	for _, deprecatedManifest := range deprecatedManifests {
		if deprecatedManifest == base {
			return true
		}
	}
	return false
}

func getOverrideFile(stackPath string, fs afero.Fs) (*Stack, error) {
	extension := filepath.Ext(stackPath)
	fileName := strings.TrimSuffix(stackPath, extension)
	overridePath := fmt.Sprintf("%s.override%s", fileName, extension)
	var isCompose bool
	if filesystem.FileExists(overridePath) {
		if isFileCompose(stackPath) {
			isCompose = true
		}
		stack, err := GetStackFromPath("", overridePath, isCompose, fs)
		if err != nil {
			return nil, err
		}
		return stack, nil
	}
	return nil, fmt.Errorf("override file not found")
}

func loadEnvFiles(svc *Service, svcName string) error {
	for i := len(svc.EnvFiles) - 1; i >= 0; i-- {
		envFilepath := svc.EnvFiles[i]
		if err := setEnvironmentFromFile(svc, envFilepath); err != nil {
			if svc.optionalEnvFiles[envFilepath] && errors.Is(err, os.ErrNotExist) {
				oktetoLog.Debugf("Skipping optional env_file '%s' from %s service: not found", envFilepath, svcName)
				continue
			}
			if filepath.Base(envFilepath) == ".env" {
				oktetoLog.Warning("Skipping '.env' file from %s service", svcName)
				continue
			}
			return err
		}
	}
	sort.SliceStable(svc.Environment, func(i, j int) bool {
		return strings.Compare(svc.Environment[i].Name, svc.Environment[j].Name) < 0
	})
	svc.EnvFiles = nil
	return nil
}

func setEnvironmentFromFile(svc *Service, filename string) error {
	var err error
	filename, err = env.ExpandEnv(filename)
	if err != nil {
		return err
	}

	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer func() {
		if err := f.Close(); err != nil {
			oktetoLog.Debugf("Error closing file %s: %s", filename, err)
		}
	}()

	envMap, err := godotenv.ParseWithLookup(f, os.LookupEnv)
	if err != nil {
		return fmt.Errorf("error parsing env_file %s: %w", filename, err)
	}

	for _, e := range svc.Environment {
		delete(envMap, e.Name)
	}

	for name, value := range envMap {
		if value == "" {
			value = os.Getenv(name)
		}
		svc.Environment = append(
			svc.Environment,
			env.Var{Name: name, Value: value},
		)
	}

	return nil
}

func (s ComposeServices) toGraph() utils.Graph {
	g := utils.Graph{}
	for svcName, svcInfo := range s {
		dependsOnList := []string{}
		for dependantSvc := range svcInfo.DependsOn {
			dependsOnList = append(dependsOnList, dependantSvc)
		}
		g[svcName] = dependsOnList
	}
	return g
}

func (stack *Stack) GetServicesWithBuildSection() map[string]bool {
	result := make(map[string]bool)
	for name, service := range stack.Services {
		if service.Build != nil || len(service.VolumeMounts) != 0 {
			result[name] = true
		}
	}
	return result
}
