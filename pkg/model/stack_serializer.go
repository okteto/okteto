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
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kballard/go-shellquote"
	"github.com/okteto/okteto/pkg/build"
	"github.com/okteto/okteto/pkg/cache"
	"github.com/okteto/okteto/pkg/env"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/filesystem"
	apiv1 "k8s.io/api/core/v1"
	resource "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	DefaultReplicasNumber = 1
)

// StackRaw represents an okteto stack
type StackRaw struct {
	Version   string                     `yaml:"version,omitempty"`
	Name      string                     `yaml:"name"`
	Services  map[string]*ServiceRaw     `yaml:"services,omitempty"`
	Endpoints EndpointSpec               `yaml:"endpoints,omitempty"`
	Volumes   map[string]*VolumeTopLevel `yaml:"volumes,omitempty"`

	// Extensions
	Extensions map[string]interface{} `yaml:",inline" json:"-"`

	// Docker-compose not implemented
	Networks *WarningType `yaml:"networks,omitempty"`

	Configs *WarningType               `yaml:"configs,omitempty"`
	Secrets map[string]*secretTopLevel `yaml:"secrets,omitempty"`

	Warnings StackWarnings
}

// secretTopLevel represents a top-level secret definition in a Docker Compose file.
type secretTopLevel struct {
	File           string                 `yaml:"file,omitempty"`
	Environment    string                 `yaml:"environment,omitempty"`
	Name           *WarningType           `yaml:"name,omitempty"`
	External       *WarningType           `yaml:"external,omitempty"`
	Labels         *WarningType           `yaml:"labels,omitempty"`
	Driver         *WarningType           `yaml:"driver,omitempty"`
	DriverOpts     *WarningType           `yaml:"driver_opts,omitempty"`
	TemplateDriver *WarningType           `yaml:"template_driver,omitempty"`
	Extensions     map[string]interface{} `yaml:",inline" json:"-"`
}

// ServiceRaw represents an okteto stack service
type ServiceRaw struct {
	MemSwappiness            *WarningType           `yaml:"mem_swappiness,omitempty"`
	CredentialSpec           *WarningType           `yaml:"credential_spec,omitempty"`
	Extensions               map[string]interface{} `yaml:",inline" json:"-"`
	VolumesFrom              *WarningType           `yaml:"volumes_from,omitempty"`
	UsernsMode               *WarningType           `yaml:"userns_mode,omitempty"`
	Ulimits                  *WarningType           `yaml:"ulimits,omitempty"`
	Tty                      *WarningType           `yaml:"tty,omitempty"`
	Tmpfs                    *WarningType           `yaml:"tmpfs,omitempty"`
	Sysctls                  *WarningType           `yaml:"sysctls,omitempty"`
	StorageOpts              *WarningType           `yaml:"storage_opts,omitempty"`
	StopSignal               *WarningType           `yaml:"stop_signal,omitempty"`
	StdinOpen                *WarningType           `yaml:"stdin_open,omitempty"`
	ShmSize                  *WarningType           `yaml:"shm_size,omitempty"`
	SecurityOpt              *WarningType           `yaml:"security_opt,omitempty"`
	Secrets                  *WarningType           `yaml:"secrets,omitempty"`
	Healthcheck              *HealthCheck           `yaml:"healthcheck,omitempty"`
	IdentityToken            *ServiceIdentityToken  `json:"x-okteto-identity-token,omitempty" yaml:"x-okteto-identity-token,omitempty"`
	Runtime                  *WarningType           `yaml:"runtime,omitempty"`
	Labels                   Labels                 `json:"labels,omitempty" yaml:"labels,omitempty"`
	Annotations              Annotations            `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	NodeSelector             Selector               `json:"x-node-selector,omitempty" yaml:"x-node-selector,omitempty"`
	EnableServiceLinks       *bool                  `json:"x-enable-service-links,omitempty" yaml:"x-enable-service-links,omitempty"`
	ServiceAccount           *string                `json:"x-okteto-service-account,omitempty" yaml:"x-okteto-service-account,omitempty"`
	ReadOnly                 *WarningType           `yaml:"read_only,omitempty"`
	PullPolicy               *WarningType           `yaml:"pull_policy,omitempty"`
	ContainerName            *WarningType           `yaml:"container_name,omitempty"`
	Profiles                 *WarningType           `yaml:"profiles,omitempty"`
	Scale                    *int32                 `yaml:"scale"`
	StopGracePeriodSneakCase *RawMessage            `yaml:"stop_grace_period,omitempty"`
	StopGracePeriod          *RawMessage            `yaml:"stopGracePeriod,omitempty"`
	User                     *StackSecurityContext  `yaml:"user,omitempty"`
	Privileged               *WarningType           `yaml:"privileged,omitempty"`
	Platform                 *WarningType           `yaml:"platform,omitempty"`
	PidLimit                 *WarningType           `yaml:"pid_limit,omitempty"`
	DependsOn                DependsOn              `yaml:"depends_on,omitempty"`
	Pid                      *WarningType           `yaml:"pid,omitempty"`
	Replicas                 *int32                 `yaml:"replicas"`
	Resources                *StackResources        `yaml:"resources,omitempty"`
	BlkioConfig              *WarningType           `yaml:"blkio_config,omitempty"`
	CpuPercent               *WarningType           `yaml:"cpu_percent,omitempty"`
	CpuShares                *WarningType           `yaml:"cpu_shares,omitempty"`
	CpuPeriod                *WarningType           `yaml:"cpu_period,omitempty"`
	CpuQuota                 *WarningType           `yaml:"cpu_quota,omitempty"`
	CpuRtRuntime             *WarningType           `yaml:"cpu_rt_runtime,omitempty"`
	CpuRtPeriod              *WarningType           `yaml:"cpu_rt_period,omitempty"`
	Cpuset                   *WarningType           `yaml:"cpuset,omitempty"`
	CgroupParent             *WarningType           `yaml:"cgroup_parent,omitempty"`
	Networks                 *WarningType           `yaml:"networks,omitempty"`
	Build                    *composeBuildInfo      `yaml:"build,omitempty"`
	OomScoreAdj              *WarningType           `yaml:"oom_score_adj,omitempty"`
	DeviceCgroupRules        *WarningType           `yaml:"device_cgroup_rules,omitempty"`
	Devices                  *WarningType           `yaml:"devices,omitempty"`
	Dns                      *WarningType           `yaml:"dns,omitempty"`
	DnsOpt                   *WarningType           `yaml:"dns_opt,omitempty"`
	DnsSearch                *WarningType           `yaml:"dns_search,omitempty"`
	DomainName               *WarningType           `yaml:"domainname,omitempty"`
	Extends                  *WarningType           `yaml:"extends,omitempty"`
	ExternalLinks            *WarningType           `yaml:"external_links,omitempty"`
	ExtraHosts               *WarningType           `yaml:"extra_hosts,omitempty"`
	GroupAdd                 *WarningType           `yaml:"group_add,omitempty"`
	Hostname                 *WarningType           `yaml:"hostname,omitempty"`
	Init                     *WarningType           `yaml:"init,omitempty"`
	Ipc                      *WarningType           `yaml:"ipc,omitempty"`
	Isolation                *WarningType           `yaml:"isolation,omitempty"`
	Links                    *WarningType           `yaml:"links,omitempty"`
	Logging                  *WarningType           `yaml:"logging,omitempty"`
	Network_mode             *WarningType           `yaml:"network_mode,omitempty"`
	Configs                  *WarningType           `yaml:"configs,omitempty"`
	MacAddress               *WarningType           `yaml:"mac_address,omitempty"`
	Deploy                   *DeployInfoRaw         `yaml:"deploy,omitempty"`
	MemswapLimit             *WarningType           `yaml:"memswap_limit,omitempty"`
	OomKillDisable           *WarningType           `yaml:"oom_kill_disable,omitempty"`
	MemReservation           ComposeMemory          `yaml:"mem_reservation,omitempty"`
	CpuCount                 Quantity               `yaml:"cpu_count,omitempty"`
	Cpus                     Quantity               `yaml:"cpus,omitempty"`
	MemLimit                 ComposeMemory          `yaml:"mem_limit,omitempty"`
	Restart                  string                 `yaml:"restart,omitempty"`
	Image                    string                 `yaml:"image,omitempty"`
	Workdir                  string                 `yaml:"workdir,omitempty"`
	WorkingDirSneakCase      string                 `yaml:"working_dir,omitempty"`
	Command                  CommandStack           `yaml:"command,omitempty"`
	Volumes                  []build.VolumeMounts   `yaml:"volumes,omitempty"`
	CapAddSneakCase          []apiv1.Capability     `yaml:"cap_add,omitempty"`
	EnvFiles                 env.Files              `yaml:"envFile,omitempty"`
	EnvFilesSneakCase        composeEnvFiles        `yaml:"env_file,omitempty"`
	Args                     ArgsStack              `yaml:"args,omitempty"`
	Entrypoint               CommandStack           `yaml:"entrypoint,omitempty"`
	Environment              stackEnvironment       `yaml:"environment,omitempty"`
	Expose                   []PortRaw              `yaml:"expose,omitempty"`
	Ports                    []PortRaw              `yaml:"ports,omitempty"`
	CapDrop                  []apiv1.Capability     `yaml:"capDrop,omitempty"`
	CapDropSneakCase         []apiv1.Capability     `yaml:"cap_drop,omitempty"`
	CapAdd                   []apiv1.Capability     `yaml:"capAdd,omitempty"`
	Public                   bool                   `yaml:"public,omitempty"`
}

// stackEnvironment decodes values already expanded by ExpandStackEnvs.
// The shared env.Environment decoder also expands values, which would consume
// escaped dollars and interpolate variable contents a second time.
type stackEnvironment []env.Var

func (e *stackEnvironment) UnmarshalYAML(unmarshal func(interface{}) error) error {
	values := make(map[string]string)
	var list []string
	if err := unmarshal(&list); err == nil {
		for _, entry := range list {
			parts := strings.SplitN(entry, "=", 2)
			value := os.Getenv(parts[0])
			if len(parts) == 2 {
				value = parts[1]
			}
			values[parts[0]] = value
		}
	} else if err := unmarshal(&values); err != nil {
		return err
	}
	result := make(stackEnvironment, 0, len(values))
	for name, value := range values {
		result = append(result, env.Var{Name: name, Value: value})
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	*e = result
	return nil
}

// serviceAccountExtension is the compose service extension that sets the pod ServiceAccount
const serviceAccountExtension = "x-okteto-service-account"

type DeployInfoRaw struct {
	Replicas      *int32            `yaml:"replicas,omitempty"`
	Labels        Labels            `yaml:"labels,omitempty"`
	RestartPolicy *RestartPolicyRaw `yaml:"restart_policy,omitempty"`
	EndpointMode  string            `yaml:"endpoint_mode,omitempty"`

	Mode           *WarningType `yaml:"mode,omitempty"`
	Placement      *WarningType `yaml:"placement,omitempty"`
	Constraints    *WarningType `yaml:"constraints,omitempty"`
	Preferences    *WarningType `yaml:"preferences,omitempty"`
	RollbackConfig *WarningType `yaml:"rollback_config,omitempty"`
	UpdateConfig   *WarningType `yaml:"update_config,omitempty"`

	Extensions map[string]interface{} `yaml:",inline" json:"-"`

	Resources ResourcesRaw `yaml:"resources,omitempty"`
}

type RestartPolicyRaw struct {
	Delay       *WarningType           `yaml:"delay,omitempty"`
	Window      *WarningType           `yaml:"window,omitempty"`
	Extensions  map[string]interface{} `yaml:",inline" json:"-"`
	Condition   string                 `yaml:"condition,omitempty"`
	MaxAttempts int32                  `yaml:"max_attempts,omitempty"`
}

type PortRaw struct {
	Extensions    map[string]interface{} `yaml:",inline" json:"-"`
	Protocol      apiv1.Protocol
	ContainerPort int32
	HostPort      int32
	ContainerFrom int32
	ContainerTo   int32
	HostFrom      int32
	HostTo        int32
}

type WarningType struct {
	used bool
}

type ResourcesRaw struct {
	Extensions   map[string]interface{} `yaml:",inline" json:"-"`
	Limits       DeployComposeResources `json:"limits,omitempty" yaml:"limits,omitempty"`
	Reservations DeployComposeResources `json:"reservations,omitempty" yaml:"reservations,omitempty"`
}

type DeployComposeResources struct {
	Devices    *WarningType           `json:"devices,omitempty" yaml:"devices,omitempty"`
	Extensions map[string]interface{} `yaml:",inline" json:"-"`
	Cpus       Quantity               `json:"cpus,omitempty" yaml:"cpus,omitempty"`
	Memory     ComposeMemory          `json:"memory,omitempty" yaml:"memory,omitempty"`
}

type VolumeTopLevel struct {
	Labels      Labels                 `json:"labels,omitempty" yaml:"labels,omitempty"`
	Annotations Annotations            `json:"annotations,omitempty" yaml:"annotations,omitempty"`
	DriverOpts  map[string]string      `json:"driver_opts,omitempty" yaml:"driver_opts,omitempty"`
	Driver      *WarningType           `json:"driver,omitempty" yaml:"driver,omitempty"`
	External    *WarningType           `json:"external,omitempty" yaml:"external,omitempty"`
	Extensions  map[string]interface{} `yaml:",inline" json:"-"`
	Size        Quantity               `json:"size,omitempty" yaml:"size,omitempty"`
	Name        string                 `json:"name,omitempty" yaml:"name,omitempty"`
	Class       string                 `json:"class,omitempty" yaml:"class,omitempty"`
}
type RawMessage struct {
	unmarshal func(interface{}) error
}

type composeBuildInfo struct {
	Context          string               `yaml:"context,omitempty"`
	Dockerfile       string               `yaml:"dockerfile,omitempty"`
	CacheFrom        cache.From           `yaml:"cache_from,omitempty"`
	Target           string               `yaml:"target,omitempty"`
	Args             build.Args           `yaml:"args,omitempty"`
	Image            string               `yaml:"image,omitempty"`
	VolumesToInclude []build.VolumeMounts `yaml:"-"`
	ExportCache      cache.ExportCache    `yaml:"export_cache,omitempty"`
	Secrets          []string             `yaml:"secrets,omitempty"`
}

func (c *composeBuildInfo) toBuildInfo(topLevelSecrets map[string]*secretTopLevel) (*build.Info, error) {
	if c == nil {
		return nil, nil
	}
	var secrets build.Secrets
	for _, name := range c.Secrets {
		def, ok := topLevelSecrets[name]
		if !ok {
			return nil, fmt.Errorf("secret %q is not defined in the top-level secrets section", name)
		}
		if def == nil || (def.File == "" && def.Environment == "") {
			return nil, fmt.Errorf("secret %q has no 'file' or 'environment' defined", name)
		}
		if def.File != "" && def.Environment != "" {
			return nil, fmt.Errorf("secret %q cannot define both 'file' and 'environment'", name)
		}
		if secrets == nil {
			secrets = build.Secrets{}
		}
		// Docker Compose uses "environment"; build.Secret uses "Env"
		secrets[name] = build.Secret{File: def.File, Env: def.Environment}
	}
	return &build.Info{
		Context:          c.Context,
		Dockerfile:       c.Dockerfile,
		CacheFrom:        c.CacheFrom,
		Target:           c.Target,
		Args:             c.Args,
		Image:            c.Image,
		VolumesToInclude: c.VolumesToInclude,
		ExportCache:      c.ExportCache,
		Secrets:          secrets,
	}, nil
}

func (c *composeBuildInfo) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var rawString string
	err := unmarshal(&rawString)
	if err == nil {
		c.Context = rawString
		return nil
	}

	type composeBuildInfoExtended composeBuildInfo // prevent recursion
	var rawBuildInfo *composeBuildInfoExtended
	err = unmarshal(&rawBuildInfo)
	if err != nil {
		return err
	}
	*c = composeBuildInfo(*rawBuildInfo)
	return nil
}

func (s *Stack) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var stackRaw StackRaw
	err := unmarshal(&stackRaw)
	if err != nil {
		return err
	}

	if err := validateExtensions(stackRaw); err != nil {
		return err
	}
	s.Name = stackRaw.Name

	s.Endpoints = stackRaw.Endpoints

	s.Volumes = make(map[string]*VolumeSpec)
	for volumeName, volume := range stackRaw.Volumes {
		volumeSpec, err := unmarshalVolume(volume, s.IsCompose)
		if err != nil {
			return err
		}
		s.Volumes[sanitizeName(volumeName)] = volumeSpec
	}

	sanitizedServicesNames := make(map[string]string)
	s.Services = make(map[string]*Service)
	for svcName, svcRaw := range stackRaw.Services {
		if shouldBeSanitized(svcName) {
			newName := sanitizeName(svcName)
			sanitizedServicesNames[svcName] = newName
			svcName = newName
		}
		s.Services[svcName], err = svcRaw.toService(svcName, s, stackRaw.Secrets)
		if err != nil {
			return err
		}
	}

	// Endpoint rules reference services by their original name, so point them
	// to the sanitized name too or the endpoint never matches its service.
	for _, endpoint := range s.Endpoints {
		for i, rule := range endpoint.Rules {
			if newName, ok := sanitizedServicesNames[rule.Service]; ok {
				endpoint.Rules[i].Service = newName
			}
		}
	}

	s.Warnings.NotSupportedFields = getNotSupportedFields(&stackRaw)
	s.Warnings.SanitizedServices = sanitizedServicesNames
	s.Warnings.VolumeMountWarnings = make([]string, 0)
	return nil
}

func unmarshalVolume(volume *VolumeTopLevel, isCompose bool) (*VolumeSpec, error) {
	result := &VolumeSpec{
		Labels:      make(Labels),
		Annotations: make(Annotations),
	}

	if volume == nil {
		return result, nil
	}

	if isCompose {
		for key, value := range volume.Annotations {
			result.Labels[key] = value
		}
		for key, value := range volume.Labels {
			result.Annotations[key] = value
		}
	} else { // stack
		for key, value := range volume.Annotations {
			result.Annotations[key] = value
		}
		for key, value := range volume.Labels {
			result.Annotations[key] = value
		}
	}

	if volume.Size.Value.Cmp(resource.MustParse("0")) > 0 {
		result.Size = volume.Size
	}
	if volume.DriverOpts != nil {
		for key, value := range volume.DriverOpts {
			if key == "size" {
				qK8s, err := resource.ParseQuantity(value)
				if err != nil {
					return nil, err
				}
				result.Size.Value = qK8s
			}
			if key == "class" {
				result.Class = value
			}
		}
	}
	if result.Class == "" {
		result.Class = volume.Class
	}

	return result, nil

}

func getAccessiblePorts(ports []PortRaw) []PortRaw {
	accessiblePorts := make([]PortRaw, 0)
	for _, p := range ports {
		if p.HostPort != 0 && !IsSkippablePort(p.ContainerPort) {
			accessiblePorts = append(accessiblePorts, p)
		}
	}
	return accessiblePorts
}

func (serviceRaw *ServiceRaw) toService(svcName string, stack *Stack, topLevelSecrets map[string]*secretTopLevel) (*Service, error) {
	svc := &Service{}
	var err error

	svc.Resources = unmarshalDeployResources(serviceRaw.Deploy, serviceRaw.Resources, serviceRaw.CpuCount, serviceRaw.Cpus, serviceRaw.MemLimit.Quantity, serviceRaw.MemReservation.Quantity)

	svc.Replicas = unmarshalDeployReplicas(serviceRaw.Deploy, serviceRaw.Scale, serviceRaw.Replicas)

	svc.Image = serviceRaw.Image
	svc.Build, err = serviceRaw.Build.toBuildInfo(topLevelSecrets)
	if err != nil {
		return nil, err
	}

	svc.CapAdd = serviceRaw.CapAdd
	if len(serviceRaw.CapAddSneakCase) > 0 {
		svc.CapAdd = serviceRaw.CapAddSneakCase
	}
	svc.CapDrop = serviceRaw.CapDrop
	if len(serviceRaw.CapDropSneakCase) > 0 {
		svc.CapDrop = serviceRaw.CapDropSneakCase
	}

	if err := validateHealthcheck(serviceRaw.Healthcheck); err != nil {
		return nil, err
	}
	if serviceRaw.Healthcheck != nil && !serviceRaw.Healthcheck.Disable {
		svc.Healtcheck = serviceRaw.Healthcheck
		translateHealtcheckCurlToHTTP(svc.Healtcheck)
	}

	svc.NodeSelector = serviceRaw.NodeSelector

	svc.EnableServiceLinks = serviceRaw.EnableServiceLinks

	// an unset env var reaches here as "" (ExpandStackEnvs writes it as an empty string), so a nil value means the
	// field was omitted and an empty one is rejected instead of silently using the namespace default ServiceAccount
	if serviceRaw.ServiceAccount != nil {
		if err := validateServiceAccount(*serviceRaw.ServiceAccount); err != nil {
			return nil, fmt.Errorf("invalid '%s' for service '%s': %w", serviceAccountExtension, svcName, err)
		}
		svc.ServiceAccount = *serviceRaw.ServiceAccount
	}

	if serviceRaw.IdentityToken != nil {
		if err := validateIdentityToken(serviceRaw.IdentityToken); err != nil {
			return nil, fmt.Errorf("invalid 'x-okteto-identity-token' for service '%s': %w", svcName, err)
		}
		svc.IdentityToken = serviceRaw.IdentityToken
	}

	if svc.Labels == nil {
		svc.Labels = make(Labels)
	}
	if svc.Annotations == nil {
		svc.Annotations = make(Annotations)
	}

	if stack.IsCompose {
		if len(serviceRaw.Args.Values) > 0 {
			return nil, fmt.Errorf("unsupported field for services.%s: 'args'", svcName)
		}
		svc.Entrypoint.Values = serviceRaw.Entrypoint.Values
		svc.Command.Values = serviceRaw.Command.Values

		for key, value := range unmarshalLabels(serviceRaw.Labels, serviceRaw.Deploy) {
			svc.Annotations[key] = value
		}
		for key, value := range serviceRaw.Annotations {
			svc.Labels[key] = value
		}
	} else { // isOktetoStack
		if len(serviceRaw.Entrypoint.Values) > 0 {
			return nil, fmt.Errorf("unsupported field for services.%s: 'entrypoint'", svcName)
		}
		svc.Entrypoint.Values = serviceRaw.Command.Values
		if len(serviceRaw.Command.Values) == 1 {
			if strings.Contains(serviceRaw.Command.Values[0], " ") {
				svc.Entrypoint.Values = []string{"sh", "-c", serviceRaw.Command.Values[0]}
			}
		}
		svc.Command.Values = serviceRaw.Args.Values

		for key, value := range unmarshalLabels(serviceRaw.Labels, serviceRaw.Deploy) {
			svc.Labels[key] = value
		}
		svc.Annotations = serviceRaw.Annotations
	}

	svc.EnvFiles = serviceRaw.EnvFiles
	if len(serviceRaw.EnvFilesSneakCase.files) > 0 {
		svc.EnvFiles = serviceRaw.EnvFilesSneakCase.files
		svc.optionalEnvFiles = serviceRaw.EnvFilesSneakCase.optional
	}

	svc.Environment = env.Environment{}
	for _, env := range serviceRaw.Environment {
		if env.Value == "" {
			env.Value = os.Getenv(env.Name)
		}
		if env.Value != "" {
			svc.Environment = append(svc.Environment, env)
		}
	}

	svc.DependsOn = make(DependsOn)
	for name, condition := range serviceRaw.DependsOn {
		svc.DependsOn[sanitizeName(name)] = condition
	}

	svc.Public, svc.Ports, err = getSvcPorts(serviceRaw.Public, serviceRaw.Ports, serviceRaw.Expose)
	if err != nil {
		return nil, err
	}

	svc.StopGracePeriod, err = unmarshalDuration(serviceRaw.StopGracePeriod)
	if err != nil {
		return nil, err
	}

	if serviceRaw.StopGracePeriodSneakCase != nil {
		svc.StopGracePeriod, err = unmarshalDuration(serviceRaw.StopGracePeriodSneakCase)
		if err != nil {
			return nil, err
		}
	}

	svc.Volumes, svc.VolumeMounts = splitVolumesByType(serviceRaw.Volumes, stack)
	for idx, volume := range svc.VolumeMounts {
		if !isNamedVolumeDeclared(volume) {
			return nil, fmt.Errorf("named volume '%s' is used in service '%s' but no declaration was found in the volumes section", volume.ToString(), svcName)
		}
		volume.LocalPath, err = filepath.Abs(volume.LocalPath)
		if err != nil {
			return nil, err
		}
		svc.VolumeMounts[idx] = volume
	}

	svc.Workdir = serviceRaw.Workdir
	if serviceRaw.WorkingDirSneakCase != "" {
		svc.Workdir = serviceRaw.WorkingDirSneakCase
	}

	svc.User = serviceRaw.User

	var restartRetries int32
	svc.RestartPolicy, restartRetries, err = getRestartPolicy(svcName, serviceRaw.Deploy, serviceRaw.Restart)
	if err != nil {
		return nil, err
	}
	if serviceRaw.Deploy != nil && serviceRaw.Deploy.RestartPolicy != nil {
		svc.BackOffLimit = serviceRaw.Deploy.RestartPolicy.MaxAttempts
	}
	if svc.BackOffLimit == 0 {
		svc.BackOffLimit = restartRetries
	}

	// Extract endpoint_mode from deploy section
	if serviceRaw.Deploy != nil && serviceRaw.Deploy.EndpointMode != "" {
		switch serviceRaw.Deploy.EndpointMode {
		case string(EndpointModeVIP):
			svc.EndpointMode = EndpointModeVIP
		case string(EndpointModeDNSRR):
			svc.EndpointMode = EndpointModeDNSRR
		default:
			return nil, fmt.Errorf("unsupported endpoint_mode '%s' for service '%s': must be 'vip' or 'dnsrr'", serviceRaw.Deploy.EndpointMode, svcName)
		}
	} else {
		// Default to vip if not specified
		svc.EndpointMode = EndpointModeVIP
	}

	return svc, nil
}

type healthCheckunmarshaller struct {
	HTTP        *HTTPHealtcheck `yaml:"http,omitempty"`
	Readiness   *bool           `yaml:"x-okteto-readiness,omitempty"`
	Test        HealtcheckTest  `yaml:"test,omitempty"`
	Interval    time.Duration   `yaml:"interval,omitempty"`
	Timeout     time.Duration   `yaml:"timeout,omitempty"`
	StartPeriod time.Duration   `yaml:"start_period,omitempty"`
	Retries     int             `yaml:"retries,omitempty"`
	Disable     bool            `yaml:"disable,omitempty"`
	Liveness    bool            `yaml:"x-okteto-liveness,omitempty"`
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (hc *HealthCheck) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var rawHealthcheck healthCheckunmarshaller
	err := unmarshal(&rawHealthcheck)
	if err != nil {
		return fmt.Errorf("error reading healthchecks: %w", err)
	}

	var readiness bool
	if rawHealthcheck.Readiness == nil {
		readiness = true
	} else {
		readiness = *rawHealthcheck.Readiness
	}

	if !rawHealthcheck.Liveness && !readiness {
		return fmt.Errorf("error reading healthchecks: 'x-okteto-liveness' or 'x-okteto-readiness' must be true")
	}

	*hc = HealthCheck{
		HTTP:        rawHealthcheck.HTTP,
		Test:        rawHealthcheck.Test,
		Interval:    rawHealthcheck.Interval,
		Timeout:     rawHealthcheck.Timeout,
		Retries:     rawHealthcheck.Retries,
		StartPeriod: rawHealthcheck.StartPeriod,
		Disable:     rawHealthcheck.Disable,
		Liveness:    rawHealthcheck.Liveness,
		Readiness:   readiness,
	}
	return nil
}

func validateHealthcheck(healthcheck *HealthCheck) error {
	if healthcheck != nil && len(healthcheck.Test) != 0 && healthcheck.Test[0] == "NONE" {
		healthcheck.Test = make(HealtcheckTest, 0)
		healthcheck.Disable = true
	}
	if healthcheck != nil && healthcheck.HTTP == nil && len(healthcheck.Test) == 0 && !healthcheck.Disable {
		return fmt.Errorf("Healthcheck.test must be set")
	}
	if healthcheck != nil && healthcheck.HTTP != nil && len(healthcheck.Test) != 0 && !healthcheck.Disable {
		return fmt.Errorf("healthcheck.test can not be set along with healthcheck.http")
	}
	return nil
}

// withoutShellPrefix returns the command a shell healthcheck wraps, so the translation below
// still recognises `curl … || exit 1` written for `sh -c`.
func withoutShellPrefix(test HealtcheckTest) HealtcheckTest {
	if len(test) == len(shellTestPrefix)+1 && slices.Equal(test[:len(shellTestPrefix)], shellTestPrefix) {
		return test[len(shellTestPrefix):]
	}
	return test
}

func isLocalHealthcheckHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "0.0.0.0", "::1", "::":
		return true
	default:
		return false
	}
}

func isAllowedCurlTrailingTokens(tokens []string) bool {
	return len(tokens) == 0 || slices.Equal(tokens, []string{"||", "exit", "1"})
}

func translateHealtcheckCurlToHTTP(healthcheck *HealthCheck) {
	// Join and then split the strings by whitespace to ensure that
	// each element in the string slice is a contiguous string with
	// no spaces.
	s := strings.Join(withoutShellPrefix(healthcheck.Test), " ")
	testStrings := strings.Fields(s)

	minTestStrings := 2
	// There should be at least two strings, the curl binary and url.
	if len(testStrings) < minTestStrings {
		return
	}

	if testStrings[0] != "curl" {
		return
	}

	var checkURL *url.URL
	urlIdx := -1
	isHTTPS := false
	for i := 1; i < len(testStrings); i++ {
		possibleURL := testStrings[i]
		if possibleURL == "-f" || possibleURL == "--fail" {
			continue
		}

		u, err := url.ParseRequestURI(possibleURL)
		// It's possible to have a healthcheck url without the scheme. If
		// that happens then we inject one and attempt parsing again.
		if err != nil || u.Host == "" {
			u, err = url.ParseRequestURI("https://" + possibleURL)
			if err != nil {
				u = nil
				continue
			}
		} else {
			isHTTPS = strings.EqualFold(u.Scheme, "https")
		}
		checkURL = u
		urlIdx = i
		break
	}

	// Keep the curl command as exec if the probe cannot be represented losslessly
	// by an HTTPGet probe (HTTPS, non-local host, or extra flags/shell logic).
	if checkURL == nil || isHTTPS || !isLocalHealthcheckHost(checkURL.Hostname()) || !isAllowedCurlTrailingTokens(testStrings[urlIdx+1:]) {
		return
	}

	p := checkURL.Port()
	if p == "" {
		return
	}
	port, err := strconv.ParseInt(p, 10, 32)
	if err != nil {
		return
	}

	path := checkURL.RequestURI()

	healthcheck.HTTP = &HTTPHealtcheck{Path: path, Port: int32(port)}
	healthcheck.Test = make(HealtcheckTest, 0)
}

func getSvcPorts(public bool, rawPorts, rawExpose []PortRaw) (bool, []Port, error) {
	rawPorts = expandRangePorts(rawPorts)

	// If public is set at this point it means that it comes from an okteto stack and it's true
	if public {
		rawPorts = translateOktetoStacksPortsIntoComposeSyntax(rawPorts)
	}

	if !public && len(getAccessiblePorts(rawPorts)) == 1 {
		public = true
	}
	if len(rawExpose) > 0 && len(rawPorts) == 0 {
		public = false
	}

	ports := make([]Port, 0)
	for _, p := range rawPorts {
		if err := validatePort(p, ports); err == nil {
			ports = append(ports, Port{HostPort: p.HostPort, ContainerPort: p.ContainerPort, Protocol: p.Protocol})
		} else {
			return false, ports, err
		}
	}
	rawExpose = expandRangePorts(rawExpose)
	for _, p := range rawExpose {
		newPort := Port{HostPort: p.HostPort, ContainerPort: p.ContainerPort, Protocol: p.Protocol}
		if p.ContainerPort == 0 {
			if !IsAlreadyAdded(newPort, ports) {
				ports = append(ports, newPort)
			}
		} else {
			if !IsAlreadyAddedExpose(newPort, ports) {
				ports = append(ports, newPort)
			}
		}
	}
	return public, ports, nil
}

// translateOktetoStacksPortsIntoComposeSyntax translates okteto stack port syntax into compose ports syntax
// We need this translation because we are using the same serializer for okteto stacks and docker compose syntax
// Otherwise we don't know which ports should create an endpoint and which ones not
// Example 1:
// Stacks syntax  -> Compose syntax
// ports:         | ports:
//   - 5000       |   - 5000:5000
//   - 3000       |   - 3000:3000
//
// public: true   |
func translateOktetoStacksPortsIntoComposeSyntax(ports []PortRaw) []PortRaw {
	for idx, p := range ports {
		if p.HostPort == 0 {
			p.HostPort = p.ContainerPort
		}
		ports[idx] = p
	}
	return ports
}

func expandRangePorts(ports []PortRaw) []PortRaw {
	newPortList := make([]PortRaw, 0)
	for _, p := range ports {
		if p.ContainerPort != 0 {
			newPortList = append(newPortList, p)
		} else {
			portStart := p.ContainerFrom
			portFinish := p.ContainerTo
			aux := 0
			for portStart+int32(aux) != portFinish+1 {
				if p.HostFrom != 0 {
					newPortList = append(newPortList, PortRaw{ContainerPort: p.ContainerFrom + int32(aux), Protocol: p.Protocol})
				} else {
					newPortList = append(newPortList, PortRaw{ContainerPort: p.ContainerFrom + int32(aux), HostPort: 0, Protocol: p.Protocol})
				}
				if portStart > portFinish {
					aux--
				} else {
					aux++
				}

			}
		}
	}
	return newPortList
}

func validatePort(newPort PortRaw, ports []Port) error {
	for _, p := range ports {
		if newPort.ContainerPort == p.HostPort {
			return fmt.Errorf("container port '%d' is already declared as host port in port '%d:%d'", newPort.ContainerPort, p.HostPort, p.ContainerPort)
		}
		if newPort.HostPort == p.ContainerPort {
			if p.HostPort == 0 {
				return fmt.Errorf("host port '%d' is already declared as container port in port '%d'", newPort.HostPort, p.ContainerPort)
			} else {
				return fmt.Errorf("host port '%d' is already declared as container port in port '%d:%d'", newPort.HostPort, p.HostPort, p.ContainerPort)
			}
		}
	}
	return nil
}

func isNamedVolumeDeclared(volume build.VolumeMounts) bool {
	if volume.LocalPath != "" {
		wd, err := os.Getwd()
		if err != nil {
			return false
		}
		relative := true
		if filepath.IsAbs(volume.LocalPath) {
			_, err = filepath.Rel(wd, volume.LocalPath)
			relative = err == nil
		}

		if strings.HasPrefix(volume.LocalPath, "/") && relative {
			return true
		}
		if strings.HasPrefix(volume.LocalPath, "./") && relative {
			return true
		}
		if filesystem.FileExists(volume.LocalPath) && relative {
			return true
		}
	}
	return false
}

func splitVolumesByType(volumes []build.VolumeMounts, s *Stack) ([]build.VolumeMounts, []build.VolumeMounts) {
	topLevelVolumes := make([]build.VolumeMounts, 0)
	mountedVolumes := make([]build.VolumeMounts, 0)
	for _, volume := range volumes {
		if volume.LocalPath == "" || isInVolumesTopLevelSection(sanitizeName(volume.LocalPath), s) {
			volume.LocalPath = sanitizeName(volume.LocalPath)
			topLevelVolumes = append(topLevelVolumes, volume)
		} else {
			mountedVolumes = append(mountedVolumes, volume)
		}
	}
	return topLevelVolumes, mountedVolumes
}

func unmarshalLabels(labels Labels, deployInfo *DeployInfoRaw) Labels {
	result := Labels{}
	if deployInfo != nil {
		if deployInfo.Labels != nil {
			for key, value := range deployInfo.Labels {
				result[key] = value
			}
		}
	}
	for key, value := range labels {
		result[key] = value
	}
	return result
}

func (msg *RawMessage) UnmarshalYAML(unmarshal func(interface{}) error) error {
	msg.unmarshal = unmarshal
	return nil
}

func (msg *RawMessage) Unmarshal(v interface{}) error {
	return msg.unmarshal(v)
}

func (warning *WarningType) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var input interface{}
	a := unmarshal(&input)
	if a != nil {
		warning.used = true
	}
	return nil
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (sc *StackSecurityContext) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var rawSecurityContext string
	err := unmarshal(&rawSecurityContext)
	if err == nil {
		if strings.Contains(rawSecurityContext, ":") {
			securityContextLength := 2
			parts := strings.Split(rawSecurityContext, ":")
			if len(parts) != securityContextLength {
				return fmt.Errorf("user '%s' is malformed. Only 'dddd:dddd' is supported", rawSecurityContext)
			}
			runAsUser, err := strconv.ParseInt(parts[0], 10, 64)
			if err != nil {
				return fmt.Errorf("cannot obtain UID from '%s'", parts[0])
			}
			runAsGroup, err := strconv.ParseInt(parts[1], 10, 64)
			if err != nil {
				return fmt.Errorf("cannot obtain GID from '%s'", parts[1])
			}
			sc.RunAsUser = &runAsUser
			sc.RunAsGroup = &runAsGroup
		} else {
			runAsUser, err := strconv.ParseInt(rawSecurityContext, 10, 64)
			if err != nil {
				return fmt.Errorf("cannot obtain UID from '%s'", rawSecurityContext)
			}
			sc.RunAsUser = &runAsUser
		}
		return nil
	}
	type stackSecurityContext StackSecurityContext // prevent recursion
	var expandedSecurityContext stackSecurityContext
	err = unmarshal(&expandedSecurityContext)
	if err != nil {
		return err
	}
	sc.RunAsUser = expandedSecurityContext.RunAsUser
	sc.RunAsGroup = expandedSecurityContext.RunAsGroup
	return nil
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (dependsOn *DependsOn) UnmarshalYAML(unmarshal func(interface{}) error) error {
	result := make(DependsOn)

	type dependsOnSyntax DependsOn // prevent recursion
	var d dependsOnSyntax
	err := unmarshal(&d)
	if err == nil {
		for key, value := range d {
			if value.Condition != DependsOnServiceRunning && value.Condition != DependsOnServiceHealthy && value.Condition != DependsOnServiceCompleted {
				return fmt.Errorf("'%s' is unsupported. Condition must be one of '%s', '%s' or '%s'", value.Condition, DependsOnServiceRunning, DependsOnServiceHealthy, DependsOnServiceCompleted)
			}
			result[key] = value
		}
		*dependsOn = result
		return nil
	}
	var dList []string
	err = unmarshal(&dList)
	if err == nil {
		for _, svc := range dList {
			result[svc] = DependsOnConditionSpec{Condition: DependsOnServiceRunning}
		}
		*dependsOn = result
		return nil
	}
	return err
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (p *PortRaw) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var rawPortString string
	err := unmarshal(&rawPortString)
	if err != nil {
		return fmt.Errorf("Port field is only supported in short syntax")
	}

	if !strings.Contains(rawPortString, ":") {
		err = getPortWithoutMapping(p, rawPortString)
	} else {
		err = getPortWithMapping(p, rawPortString)
	}

	if err != nil {
		return err
	}
	return nil
}

func getPortWithoutMapping(p *PortRaw, portString string) error {
	var err error
	p.ContainerFrom, p.ContainerTo, p.Protocol, err = getRangePorts(portString)
	if err != nil {
		return err
	}
	if p.ContainerFrom == 0 {
		portDigit, protocol, err := getPortAndProtocol(portString, portString)
		if err != nil {
			return err
		}
		port, err := getPortFromString(portDigit, portString)
		if err != nil {
			return err
		}
		p.ContainerPort = port
		p.Protocol = protocol
	}
	return nil
}

func getRangePorts(portString string) (int32, int32, apiv1.Protocol, error) {
	if strings.Contains(portString, "-") {
		rangePortsLength := 2
		rangeSplitted := strings.Split(portString, "-")
		if len(rangeSplitted) != rangePortsLength {
			return 0, 0, "", fmt.Errorf("cannot convert '%s' to a port.", portString)
		}
		fromString, toString := rangeSplitted[0], rangeSplitted[1]
		toString, protocol, err := getPortAndProtocol(toString, portString)
		if err != nil {
			return 0, 0, "", err
		}
		fromPort, err := getPortFromString(fromString, portString)
		if err != nil {
			return 0, 0, "", err
		}
		toPort, err := getPortFromString(toString, portString)
		if err != nil {
			return 0, 0, "", err
		}
		return fromPort, toPort, protocol, nil
	}
	return 0, 0, "", nil
}

func getPortFromString(portString, originalPortString string) (int32, error) {
	port, err := strconv.ParseInt(portString, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("cannot convert '%s' to a port: %s is not a number", originalPortString, portString)
	}
	return int32(port), nil
}

func getPortAndProtocol(portString, originalPortString string) (string, apiv1.Protocol, error) {
	var err error
	protocol := apiv1.ProtocolTCP
	if strings.Contains(portString, "/") {
		protocolLength := 2
		portProtocolSplitted := strings.Split(portString, "/")
		if len(portProtocolSplitted) != protocolLength {
			return "", protocol, fmt.Errorf("cannot convert '%s' to a port", originalPortString)
		}
		portString = portProtocolSplitted[0]
		protocol, err = getProtocol(portProtocolSplitted[1])
		if err != nil {
			return "", protocol, fmt.Errorf("cannot convert '%s' to a port: %w", originalPortString, err)
		}
	}
	return portString, protocol, nil
}

func getPortWithMapping(p *PortRaw, portString string) error {
	localToContainer := strings.Split(portString, ":")
	maxLength := 3
	if len(localToContainer) > maxLength {
		return fmt.Errorf("cannot convert '%s' to a port: must be of the form 'hostPort:containerPort'", portString)
	}

	containerPortString := localToContainer[len(localToContainer)-1]
	var err error
	p.ContainerFrom, p.ContainerTo, p.Protocol, err = getRangePorts(containerPortString)
	if err != nil {
		return err
	}
	hostPortString := strings.Join(localToContainer[:len(localToContainer)-1], ":")
	p.HostFrom, p.HostTo, _, err = getRangePorts(hostPortString)
	if err != nil {
		return err
	}
	if (p.ContainerFrom - p.ContainerTo) != (p.HostFrom - p.HostTo) {
		return fmt.Errorf("cannot convert '%s' to a port: Ranges must be of the same length", portString)
	}

	if p.ContainerFrom == 0 {
		if strings.Contains(hostPortString, ":") {
			return fmt.Errorf("cannot convert '%s' to a port: Host IP is not allowed", portString)
		}

		p.HostPort, err = getPortFromString(hostPortString, portString)
		if err != nil {
			return err
		}

		portDigit, protocol, err := getPortAndProtocol(containerPortString, portString)
		if err != nil {
			return err
		}
		port, err := getPortFromString(portDigit, portString)
		if err != nil {
			return err
		}
		p.ContainerPort = port
		p.Protocol = protocol
	}
	return nil
}

func IsSkippablePort(port int32) bool {
	skippablePorts := map[int32]string{3306: "MySQL", 1521: "OracleDB", 1830: "OracleDB", 5432: "PostgreSQL",
		1433: "SQL Server", 1434: "SQL Server", 7210: "MaxDB", 7473: "Neo4j", 7474: "Neo4j", 8529: "ArangoDB",
		7000: "Cassandra", 7001: "Cassandra", 9042: "Cassandra", 8086: "InfluxDB", 9200: "Elasticsearch", 9300: "Elasticsearch",
		5984: "CouchDB", 27017: "MongoDB", 27018: "MongoDB", 27019: "MongoDB", 28017: "MongoDB", 6379: "Redis",
		8087: "Riak", 8098: "Riak", 29015: "Rethink", 28015: "Rethink", 7574: "Solr", 8983: "Solr",
		2345: "Golang debugger", 5858: "Node debugger", 9229: "Node debugger", 5005: "Java debugger", 1234: "Ruby debugger",
		4444: "Python pdb", 5678: "Python debugpy"}
	if _, ok := skippablePorts[port]; ok {
		return true
	}
	return false
}

// MarshalYAML Implements the marshaler interface of the yaml pkg.
func (p *Port) MarshalYAML() (interface{}, error) {
	return Port{ContainerPort: p.ContainerPort, Protocol: p.Protocol}, nil
}

// getRestartPolicy returns the restart policy and, for the compose
// `restart: on-failure[:max-retries]` form, the retry count (0 when none is
// given). deploy.restart_policy.condition wins over restart when set.
func getRestartPolicy(svcName string, deployInfo *DeployInfoRaw, restartPolicy string) (apiv1.RestartPolicy, int32, error) {
	var restart string
	if deployInfo != nil && deployInfo.RestartPolicy != nil {
		restart = deployInfo.RestartPolicy.Condition
	}
	if restart == "" {
		if policy, retries, found := strings.Cut(restartPolicy, ":"); found && policy == "on-failure" {
			maxRetries, err := strconv.ParseInt(retries, 10, 32)
			if err != nil || maxRetries < 0 {
				return apiv1.RestartPolicyAlways, 0, fmt.Errorf("cannot create container for service %s: invalid restart policy '%s'", svcName, restartPolicy)
			}
			return apiv1.RestartPolicyOnFailure, int32(maxRetries), nil
		}
		restart = restartPolicy
	}
	switch restart {
	case "none", "never", "no":
		return apiv1.RestartPolicyNever, 0, nil
	case "always", "", "unless-stopped", "any":
		return apiv1.RestartPolicyAlways, 0, nil
	case "on-failure":
		return apiv1.RestartPolicyOnFailure, 0, nil
	default:
		return apiv1.RestartPolicyAlways, 0, fmt.Errorf("cannot create container for service %s: invalid restart policy '%s'", svcName, restart)
	}
}
func unmarshalDeployResources(deployInfo *DeployInfoRaw, resources *StackResources, cpuCount, cpus, memLimit, memReservation Quantity) *StackResources {
	if resources == nil {
		resources = &StackResources{}
	}
	if deployInfo != nil {
		deployInfo.Resources.Limits.applyTo(&resources.Limits)
		deployInfo.Resources.Reservations.applyTo(&resources.Requests)
	}

	if resources.Limits.CPU.Value.IsZero() && !cpuCount.Value.IsZero() {
		resources.Limits.CPU = cpuCount
	}

	if resources.Requests.CPU.Value.IsZero() && !cpus.Value.IsZero() {
		resources.Requests.CPU = cpus
	}

	if resources.Limits.Memory.Value.IsZero() && !memLimit.Value.IsZero() {
		resources.Limits.Memory = memLimit
	}

	if resources.Requests.Memory.Value.IsZero() && !memReservation.Value.IsZero() {
		resources.Requests.Memory = memReservation
	}

	return resources
}

// ComposeMemory is a compose memory value. Compose uses its own byte units
// ("300m" is 300 MiB, "1g" / "1gb" is 1 GiB), which Kubernetes reads
// differently ("300m" is 0.3 bytes) or rejects, so those are converted here.
// Other values, like "512Mi" or a plain byte count, are parsed as before.
type ComposeMemory struct {
	Quantity
}

var composeBytesRegex = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(b|k|kb|m|mb|g|gb)$`)

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (m *ComposeMemory) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var raw string
	if err := unmarshal(&raw); err == nil {
		if bytes, ok := parseComposeBytes(raw); ok {
			m.Value = *resource.NewQuantity(bytes, resource.BinarySI)
			return nil
		}
	}
	return m.Quantity.UnmarshalYAML(unmarshal)
}

func parseComposeBytes(value string) (int64, bool) {
	match := composeBytesRegex.FindStringSubmatch(strings.TrimSpace(value))
	if match == nil {
		return 0, false
	}
	number, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, false
	}
	multiplier := map[string]float64{
		"b": 1,
		"k": 1 << 10, "kb": 1 << 10,
		"m": 1 << 20, "mb": 1 << 20,
		"g": 1 << 30, "gb": 1 << 30,
	}[strings.ToLower(match[2])]
	return int64(number * multiplier), true
}

func unmarshalDeployReplicas(deployInfo *DeployInfoRaw, scale, replicas *int32) int32 {
	if replicas != nil {
		return *replicas
	}
	if deployInfo != nil && deployInfo.Replicas != nil {
		return *deployInfo.Replicas
	}
	if scale != nil {
		return *scale
	}
	return DefaultReplicasNumber
}

// applyTo overrides only the values set under deploy.resources, so the service's own
// resources (including storage) are kept
func (r DeployComposeResources) applyTo(resources *ServiceResources) {
	if !r.Cpus.Value.IsZero() {
		resources.CPU = r.Cpus
	}
	if !r.Memory.Value.IsZero() {
		resources.Memory = r.Memory.Quantity
	}
}

func (endpoint *EndpointSpec) UnmarshalYAML(unmarshal func(interface{}) error) error {
	result := make(EndpointSpec)
	if endpoint == nil {
		*endpoint = result
	}
	var directRule Endpoint
	err := unmarshal(&directRule)
	if err == nil {
		result[""] = directRule
		*endpoint = result
		return nil
	}
	var expandedAnnotation map[string]Endpoint
	err = unmarshal(&expandedAnnotation)
	if err != nil {
		return err
	}

	*endpoint = expandedAnnotation
	return nil
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (s *StackResources) UnmarshalYAML(unmarshal func(interface{}) error) error {
	type stackResources StackResources // prevent recursion
	var r stackResources
	err := unmarshal(&r)
	if err == nil {
		s.Limits = r.Limits
		s.Requests = r.Requests
		return nil
	}

	var resources ServiceResources
	err = unmarshal(&resources)
	if err != nil {
		return err
	}
	s.Limits.CPU = resources.CPU
	s.Limits.Memory = resources.Memory
	s.Requests.Storage = resources.Storage
	return nil
}

func unmarshalDuration(raw *RawMessage) (int64, error) {
	var duration int64
	if raw == nil {
		return duration, nil
	}

	var durationString string
	err := raw.unmarshal(&durationString)
	if err != nil {
		return duration, err
	}
	seconds, err := strconv.Atoi(durationString)
	if err != nil {
		var d time.Duration
		err = raw.unmarshal(&d)
		if err != nil {
			return duration, err
		}
		return int64(d.Seconds()), nil
	}
	return int64(seconds), nil

}
func (httpHealtcheck *HTTPHealtcheck) UnmarshalYAML(unmarshal func(interface{}) error) error {
	type httpHealtCheck HTTPHealtcheck // prevent recursion
	var healthcheck httpHealtCheck
	err := unmarshal(&healthcheck)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(healthcheck.Path, "/") {
		return fmt.Errorf("HTTP path must start with '/'")
	}

	httpHealtcheck.Path = healthcheck.Path
	httpHealtcheck.Port = healthcheck.Port
	return nil
}
func (healthcheckTest *HealtcheckTest) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var rawList []string
	err := unmarshal(&rawList)

	healthCheckLength := 2
	if err == nil {
		if len(rawList) == 0 {
			return fmt.Errorf("healthcheck.test can not be an empty list")
		}
		switch rawList[0] {
		case "NONE":
			*healthcheckTest = rawList[:1]
			return nil
		case "CMD":
			*healthcheckTest = rawList[1:]
		case "CMD-SHELL":
			if len(rawList) != healthCheckLength {
				return fmt.Errorf("'CMD-SHELL' healthcheck.test must have exactly 2 elements")
			}
			*healthcheckTest, err = splitShellTest(rawList[1])
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("when 'healthcheck.test' is a list the first item must be either 'NONE', 'CMD' or 'CMD-SHELL'")
		}
		return nil
	}

	var rawString string
	err = unmarshal(&rawString)
	if err != nil {
		return err
	}
	*healthcheckTest, err = splitShellTest(rawString)
	if err != nil {
		return err
	}
	return nil
}

// shellMetacharacters mark a healthcheck command that only behaves as written when a shell
// interprets it, like the `||` in `pg_isready -U postgres || exit 1`.
const shellMetacharacters = "|&;<>$`"

// shellTestPrefix runs a healthcheck command through the container shell, the way Compose
// defines the CMD-SHELL form and the string form of `test`.
var shellTestPrefix = []string{"sh", "-c"}

// splitShellTest turns a shell healthcheck command into the command to run. Commands that use
// shell syntax keep their shell, so the probe runs exactly what was written; commands without
// it are split into an exec form, as before.
func splitShellTest(command string) (HealtcheckTest, error) {
	if strings.ContainsAny(command, shellMetacharacters) {
		test := make(HealtcheckTest, 0, len(shellTestPrefix)+1)
		test = append(test, shellTestPrefix...)
		return append(test, command), nil
	}
	return shellquote.Split(command)
}

func getProtocol(protocolName string) (apiv1.Protocol, error) {
	protocolName = strings.ToLower(protocolName)
	switch protocolName {
	case "tcp":
		return apiv1.ProtocolTCP, nil
	case "udp":
		return apiv1.ProtocolUDP, nil
	case "sctp":
		return apiv1.ProtocolSCTP, nil
	default:
		return apiv1.ProtocolTCP, fmt.Errorf("%s is not supported as a protocol", protocolName)
	}
}

func hasUppercase(name string) bool {
	for _, s := range name {
		if unicode.IsUpper(s) {
			return true
		}
	}
	return false
}

func hasEmptySpace(name string) bool {
	return strings.Contains(name, " ")
}

func hasUnderscore(name string) bool {
	return strings.Contains(name, "_")
}

func shouldBeSanitized(name string) bool {
	return hasEmptySpace(name) || hasUnderscore(name) || hasUppercase(name)
}

func sanitizeName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, " ", "-")
	name = strings.ReplaceAll(name, "_", "-")
	name = strings.ToLower(name)
	return name
}

func getNotSupportedFields(s *StackRaw) []string {
	notSupportedFields := make([]string, 0)
	notSupportedFields = append(notSupportedFields, getTopLevelNotSupportedFields(s)...)
	for name, svcInfo := range s.Services {
		notSupportedFields = append(notSupportedFields, getServiceNotSupportedFields(name, svcInfo)...)
	}
	for name, volumeInfo := range s.Volumes {
		if volumeInfo != nil {
			notSupportedFields = append(notSupportedFields, getVolumesNotSupportedFields(name, volumeInfo)...)
		}
	}
	return notSupportedFields
}

func getTopLevelNotSupportedFields(s *StackRaw) []string {
	notSupported := make([]string, 0)
	if s.Networks != nil {
		notSupported = append(notSupported, "networks")
	}
	if s.Configs != nil {
		notSupported = append(notSupported, "configs")
	}
	for secretName, secretDef := range s.Secrets {
		if secretDef == nil {
			continue
		}
		if secretDef.Name != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].name", secretName))
		}
		if secretDef.External != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].external", secretName))
		}
		if secretDef.Labels != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].labels", secretName))
		}
		if secretDef.Driver != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].driver", secretName))
		}
		if secretDef.DriverOpts != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].driver_opts", secretName))
		}
		if secretDef.TemplateDriver != nil {
			notSupported = append(notSupported, fmt.Sprintf("secrets[%s].template_driver", secretName))
		}
	}
	return notSupported
}

func getServiceNotSupportedFields(svcName string, svcInfo *ServiceRaw) []string {
	notSupported := make([]string, 0)
	if svcInfo.Deploy != nil {
		notSupported = append(notSupported, getDeployNotSupportedFields(svcName, svcInfo.Deploy)...)
	}

	if svcInfo.BlkioConfig != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].blkio_config", svcName))
	}
	if svcInfo.CpuPercent != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_percent", svcName))
	}
	if svcInfo.CpuShares != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_shares", svcName))
	}
	if svcInfo.CpuPeriod != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_period", svcName))
	}
	if svcInfo.CpuQuota != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_quota", svcName))
	}
	if svcInfo.CpuRtRuntime != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_rt_runtime", svcName))
	}
	if svcInfo.CpuRtPeriod != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpu_rt_period", svcName))
	}
	if svcInfo.Cpuset != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cpuset", svcName))
	}
	if svcInfo.CgroupParent != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].cgroup_parent", svcName))
	}
	if svcInfo.Configs != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].configs", svcName))
	}
	if svcInfo.CredentialSpec != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].credential_spec", svcName))
	}
	if svcInfo.DeviceCgroupRules != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].device_cgroup_rules", svcName))
	}
	if svcInfo.Devices != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].devices", svcName))
	}
	if svcInfo.Dns != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].dns", svcName))
	}
	if svcInfo.DnsOpt != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].dns_opt", svcName))
	}
	if svcInfo.DnsSearch != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].dns_search", svcName))
	}
	if svcInfo.DomainName != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].domainname", svcName))
	}
	if svcInfo.Extends != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].extends", svcName))
	}
	if svcInfo.ExternalLinks != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].external_links", svcName))
	}
	if svcInfo.ExtraHosts != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].extra_hosts", svcName))
	}
	if svcInfo.GroupAdd != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].group_add", svcName))
	}
	if svcInfo.Hostname != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].hostname", svcName))
	}
	if svcInfo.Init != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].init", svcName))
	}
	if svcInfo.Ipc != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].ipc", svcName))
	}
	if svcInfo.Isolation != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].isolation", svcName))
	}
	if svcInfo.Links != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].links", svcName))
	}
	if svcInfo.Logging != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].logging", svcName))
	}
	if svcInfo.Network_mode != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].network_mode", svcName))
	}
	if svcInfo.Networks != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].networks", svcName))
	}
	if svcInfo.MacAddress != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].mac_address", svcName))
	}
	if svcInfo.MemSwappiness != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].mem_swappiness", svcName))
	}
	if svcInfo.MemswapLimit != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].memswap_limit", svcName))
	}
	if svcInfo.OomKillDisable != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].oom_kill_disable", svcName))
	}
	if svcInfo.OomScoreAdj != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].oom_score_adj", svcName))
	}
	if svcInfo.Pid != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].pid", svcName))
	}
	if svcInfo.PidLimit != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].pid_limit", svcName))
	}
	if svcInfo.Platform != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].platform", svcName))
	}
	if svcInfo.Privileged != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].privileged", svcName))
	}
	if svcInfo.Profiles != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].profiles", svcName))
	}
	if svcInfo.PullPolicy != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].pull_policy", svcName))
	}
	if svcInfo.ReadOnly != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].read_only", svcName))
	}
	if svcInfo.Runtime != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].runtime", svcName))
	}
	if svcInfo.Secrets != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].secrets", svcName))
	}
	if svcInfo.SecurityOpt != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].security_opt", svcName))
	}
	if svcInfo.ShmSize != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].shm_size", svcName))
	}
	if svcInfo.StdinOpen != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].stdin_open", svcName))
	}
	if svcInfo.StopSignal != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].stop_signal", svcName))
	}
	if svcInfo.StorageOpts != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].storage_opts", svcName))
	}
	if svcInfo.Sysctls != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].sysctls", svcName))
	}
	if svcInfo.Tmpfs != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].tmpfs", svcName))
	}
	if svcInfo.Tty != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].tty", svcName))
	}
	if svcInfo.Ulimits != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].ulimits", svcName))
	}
	if svcInfo.UsernsMode != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].userns_mode", svcName))
	}
	if svcInfo.VolumesFrom != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].volumes_from", svcName))
	}
	return notSupported
}

func getDeployNotSupportedFields(svcName string, deploy *DeployInfoRaw) []string {
	notSupported := make([]string, 0)

	if deploy.Resources.Limits.Devices != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.resources.limits.devices", svcName))
	}
	if deploy.Resources.Reservations.Devices != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.resources.reservations.devices", svcName))
	}

	if deploy.RestartPolicy != nil {
		if deploy.RestartPolicy.Delay != nil {
			notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.restart_policy.delay", svcName))
		}
		if deploy.RestartPolicy.Window != nil {
			notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.restart_policy.window", svcName))
		}
	}
	if deploy.Mode != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.mode", svcName))
	}
	if deploy.Placement != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.placement", svcName))
	}
	if deploy.Constraints != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.constraints", svcName))
	}
	if deploy.Preferences != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.preferences", svcName))
	}
	if deploy.RollbackConfig != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.rollback_config", svcName))
	}
	if deploy.UpdateConfig != nil {
		notSupported = append(notSupported, fmt.Sprintf("services[%s].deploy.update_config", svcName))
	}

	return notSupported
}

func getVolumesNotSupportedFields(volumeName string, volumeInfo *VolumeTopLevel) []string {
	notSupported := make([]string, 0)

	if volumeInfo.Driver != nil {
		notSupported = append(notSupported, fmt.Sprintf("volumes[%s].driver", volumeName))
	}
	if volumeInfo.DriverOpts != nil {
		for key := range volumeInfo.DriverOpts {
			if key != "size" && key != "class" {
				notSupported = append(notSupported, fmt.Sprintf("volumes[%s].driver_opts.%s", volumeName, key))
			}
		}
	}

	if volumeInfo.External != nil {
		notSupported = append(notSupported, fmt.Sprintf("volumes[%s].external", volumeName))
	}
	return notSupported

}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (c *CommandStack) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var multi []string
	err := unmarshal(&multi)
	if err != nil {
		var single string
		err := unmarshal(&single)
		if err != nil {
			return err
		}
		if strings.Contains(single, " && ") {
			c.Values = []string{"sh", "-c", single}
		} else {
			c.Values, err = shellquote.Split(single)
			if err != nil {
				return err
			}
		}
	} else {
		c.Values = multi
	}
	return nil
}

// UnmarshalYAML Implements the Unmarshaler interface of the yaml pkg.
func (a *ArgsStack) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var multi []string
	err := unmarshal(&multi)
	if err != nil {
		var single string
		err := unmarshal(&single)
		if err != nil {
			return err
		}
		a.Values, err = shellquote.Split(single)
		if err != nil {
			return err
		}
	} else {
		a.Values = multi
	}
	return nil
}

func (e *IdentityTokenExpiration) UnmarshalYAML(unmarshal func(interface{}) error) error {
	// A plain YAML integer (the common case) unmarshals directly.
	var i int64
	if err := unmarshal(&i); err == nil {
		*e = IdentityTokenExpiration(i)
		return nil
	}
	// Otherwise it is a string — e.g. the result of env-var expansion (${EXP}) which keeps the YAML
	// string tag. Parse it as an integer.
	var s string
	if err := unmarshal(&s); err != nil {
		return err
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return fmt.Errorf("invalid 'expiration_seconds' value '%s': must be an integer", s)
	}
	*e = IdentityTokenExpiration(parsed)
	return nil
}

func validateIdentityToken(token *ServiceIdentityToken) error {
	if token.Audience == "" {
		return fmt.Errorf("'audience' is required")
	}
	if token.MountPath == "" {
		return fmt.Errorf("'mount_path' is required")
	}
	// mount_path is a Kubernetes container path (always POSIX), so use path.IsAbs rather than the
	// OS-dependent filepath.IsAbs — otherwise a valid "/var/..." path is rejected on Windows.
	if !path.IsAbs(token.MountPath) {
		return fmt.Errorf("'mount_path' must be an absolute path, got '%s'", token.MountPath)
	}
	if token.ExpirationSeconds != nil && int64(*token.ExpirationSeconds) < minIdentityTokenExpirationSeconds {
		return fmt.Errorf("'expiration_seconds' must be at least %d seconds", minIdentityTokenExpirationSeconds)
	}
	return nil
}

func validateServiceAccount(name string) error {
	if name == "" {
		return fmt.Errorf("value can't be empty (an unset environment variable expands to an empty value)")
	}
	if errs := validation.IsDNS1123Subdomain(name); len(errs) > 0 {
		return fmt.Errorf("%q is not a valid ServiceAccount name: %s", name, strings.Join(errs, "; "))
	}
	return nil
}

func validateExtensions(stack StackRaw) error {
	nonValidFields := make([]string, 0)
	for extension := range stack.Extensions {
		if !strings.HasPrefix(extension, "x-") {
			nonValidFields = append(nonValidFields, extension)
		}
	}

	for svcName, svc := range stack.Services {
		if svc == nil {
			return fmt.Errorf("%w: %w", oktetoErrors.ErrInvalidManifest, oktetoErrors.ErrServiceEmpty)
		}
		for extension := range svc.Extensions {
			nonValidFields = append(nonValidFields, fmt.Sprintf("services[%s].%s", svcName, extension))
		}
		if svc.Deploy != nil {
			for extension := range svc.Deploy.Extensions {
				nonValidFields = append(nonValidFields, fmt.Sprintf("services[%s].deploy.%s", svcName, extension))
			}
		}
	}

	for secretName, secret := range stack.Secrets {
		if secret == nil {
			continue
		}
		for extension := range secret.Extensions {
			if !strings.HasPrefix(extension, "x-") {
				nonValidFields = append(nonValidFields, fmt.Sprintf("secrets[%s].%s", secretName, extension))
			}
		}
	}
	if len(nonValidFields) == 1 {
		return fmt.Errorf("invalid compose manifest: Field '%s' is not supported.\n    More information is available here: https://okteto.com/docs/reference/docker-compose/", nonValidFields[0])
	} else if len(nonValidFields) > 1 {
		return fmt.Errorf(`invalid compose manifest: The following fields are not supported.
    - %s
    More information is available here: https://okteto.com/docs/reference/docker-compose/`, strings.Join(nonValidFields, "\n    - "))
	}
	return nil
}

// composeEnvFile is an env_file entry: a path, or the long syntax with "required"
type composeEnvFile struct {
	Required *bool  `yaml:"required,omitempty"`
	Path     string `yaml:"path"`
}

func (f *composeEnvFile) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var path string
	if err := unmarshal(&path); err == nil {
		f.Path = path
		return nil
	}
	type composeEnvFileRaw composeEnvFile
	var raw composeEnvFileRaw
	if err := unmarshal(&raw); err != nil {
		return err
	}
	if raw.Path == "" {
		return fmt.Errorf("env_file entry requires a path")
	}
	*f = composeEnvFile(raw)
	return nil
}

type composeEnvFiles struct {
	optional map[string]bool
	files    env.Files
}

func (c *composeEnvFiles) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var single string
	if err := unmarshal(&single); err == nil {
		c.files = env.Files{single}
		return nil
	}
	var entries []composeEnvFile
	if err := unmarshal(&entries); err != nil {
		return err
	}
	for _, entry := range entries {
		c.files = append(c.files, entry.Path)
		if entry.Required != nil && !*entry.Required {
			if c.optional == nil {
				c.optional = map[string]bool{}
			}
			c.optional[entry.Path] = true
		}
	}
	return nil
}
