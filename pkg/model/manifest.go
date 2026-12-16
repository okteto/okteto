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
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/a8m/envsubst"
	"github.com/okteto/okteto/pkg/build"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/deps"
	"github.com/okteto/okteto/pkg/discovery"
	"github.com/okteto/okteto/pkg/env"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	"github.com/okteto/okteto/pkg/externalresource"
	"github.com/okteto/okteto/pkg/filesystem"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/model/forward"
	"github.com/spf13/afero"
	"gopkg.in/yaml.v2"
)

// Archetype represents the type of manifest
type Archetype string

var (
	// StackType represents a stack manifest type
	StackType Archetype = "compose"
	// OktetoType represents an okteto manifest type
	OktetoType Archetype = "okteto"
	// OktetoManifestType represents an okteto manifest type
	OktetoManifestType Archetype = "manifest"
	// PipelineType represents an okteto pipeline manifest type
	PipelineType Archetype = "pipeline"
)

var legacyNginxDriverWarningOnce = sync.Once{}

// ErrDivertNamespaceNotSupported is returned when the divert of the gateway-api driver is configured with the namespace
// to divert, instead of with the list of services and hosts to divert
var ErrDivertNamespaceNotSupported = errors.New("the field 'deploy.divert.namespace' is not supported with the gateway-api driver: list the services to divert in 'deploy.divert.services' and the HTTPRoutes whose hosts are diverted in 'deploy.divert.hosts', each one with its namespace")

// Manifest represents an okteto manifest
type Manifest struct {
	Fs           afero.Fs                 `json:"-" yaml:"-"`
	External     externalresource.Section `json:"external,omitempty" yaml:"external,omitempty"`
	Dependencies deps.ManifestSection     `json:"dependencies,omitempty" yaml:"dependencies,omitempty"`
	Build        build.ManifestBuild      `json:"build,omitempty" yaml:"build,omitempty"`
	Deploy       *DeployInfo              `json:"deploy,omitempty" yaml:"deploy,omitempty"`
	Dev          ManifestDevs             `json:"dev,omitempty" yaml:"dev,omitempty"`
	Name         string                   `json:"name,omitempty" yaml:"name,omitempty"`
	Icon         string                   `json:"icon,omitempty" yaml:"icon,omitempty"`
	ManifestPath string                   `json:"-" yaml:"-"`
	Destroy      *DestroyInfo             `json:"destroy,omitempty" yaml:"destroy,omitempty"`
	Test         ManifestTests            `json:"test,omitempty" yaml:"test,omitempty"`

	Type          Archetype               `json:"-" yaml:"-"`
	GlobalForward []forward.GlobalForward `json:"forward,omitempty" yaml:"forward,omitempty"`
	Manifest      []byte                  `json:"-" yaml:"-"`
}

// ManifestDevs defines all the dev section
type ManifestDevs map[string]*Dev

// ManifestTests defines all the test sections
type ManifestTests map[string]*Test

// ImageFromManifest is a thunk that returns an image value from a parsed manifest
// This allows to implement general purpose logic on images without necessarily
// referencing a specific image, for eg manifest.Deploy.Image or manifest.Destroy.Image
type ImageFromManifest func(manifest *Manifest) string

// NewManifest creates a new empty manifest
func NewManifest() *Manifest {
	return &Manifest{
		Dev:           map[string]*Dev{},
		Test:          map[string]*Test{},
		Build:         map[string]*build.Info{},
		Dependencies:  deps.ManifestSection{},
		Deploy:        &DeployInfo{},
		GlobalForward: []forward.GlobalForward{},
		External:      externalresource.Section{},
		Fs:            afero.NewOsFs(),
	}
}

// NewManifestFromStack creates a new manifest from a stack struct
func NewManifestFromStack(stack *Stack) *Manifest {
	stackPaths := ComposeInfoList{}
	for _, path := range stack.Paths {
		stackPaths = append(stackPaths, ComposeInfo{
			File: path,
		})
	}
	stackManifest := &Manifest{
		Type: StackType,
		Name: stack.Name,
		Deploy: &DeployInfo{
			ComposeSection: &ComposeSectionInfo{
				ComposesInfo: stackPaths,
				Stack:        stack,
			},
		},
		Dev:   ManifestDevs{},
		Build: build.ManifestBuild{},
		Fs:    afero.NewOsFs(),
	}
	cwd, err := os.Getwd()
	if err != nil {
		oktetoLog.Fail("Can not find cwd: %s", err)
		return nil
	}
	stackManifest, err = stackManifest.InferFromStack(cwd)
	if err != nil {
		oktetoLog.Fail("Can not convert stack to Manifestv2: %s", err)
		return nil
	}
	return stackManifest
}

// DeployInfo represents what must be deployed for the app to work
type DeployInfo struct {
	ComposeSection *ComposeSectionInfo `json:"compose,omitempty" yaml:"compose,omitempty"`
	Endpoints      EndpointSpec        `json:"endpoints,omitempty" yaml:"endpoints,omitempty"`
	Divert         *DivertDeploy       `json:"divert,omitempty" yaml:"divert,omitempty"`
	Remote         *bool               `json:"remote,omitempty" yaml:"remote,omitempty"`
	Image          string              `json:"image,omitempty" yaml:"image,omitempty"`
	Context        string              `yaml:"context,omitempty"`
	Commands       []DeployCommand     `json:"commands,omitempty" yaml:"commands,omitempty"`
}

// DestroyInfo represents what must be destroyed for the app
type DestroyInfo struct {
	Remote   *bool           `json:"remote,omitempty" yaml:"remote,omitempty"`
	Image    string          `json:"image,omitempty" yaml:"image,omitempty"`
	Context  string          `yaml:"context,omitempty"`
	Commands []DeployCommand `json:"commands,omitempty" yaml:"commands,omitempty"`
}

// DivertDeploy represents information about the deploy divert configuration
type DivertDeploy struct {
	Driver               string                 `json:"driver,omitempty" yaml:"driver,omitempty"`
	Namespace            string                 `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	DeprecatedService    string                 `json:"service,omitempty" yaml:"service,omitempty"`
	DeprecatedDeployment string                 `json:"deployment,omitempty" yaml:"deployment,omitempty"`
	Services             []DivertService        `json:"services,omitempty" yaml:"services,omitempty"`
	VirtualServices      []DivertVirtualService `json:"virtualServices,omitempty" yaml:"virtualServices,omitempty"`
	Hosts                []DivertHost           `json:"hosts,omitempty" yaml:"hosts,omitempty"`
	DeprecatedPort       int                    `json:"port,omitempty" yaml:"port,omitempty"`
}

// DivertService represents a service of a shared namespace whose traffic is diverted to the service with the same
// name in the developer namespace. It is used by the gateway-api driver
type DivertService struct {
	Name      string `json:"name,omitempty" yaml:"name,omitempty"`
	Namespace string `json:"namespace,omitempty" yaml:"namespace,omitempty"`
}

// DivertVirtualService represents a virtual service in a namespace to be diverted
type DivertVirtualService struct {
	Name      string   `json:"name,omitempty" yaml:"name,omitempty"`
	Namespace string   `json:"namespace,omitempty" yaml:"namespace,omitempty"`
	Routes    []string `json:"routes,omitempty" yaml:"routes,omitempty"`
}

// DivertHost represents a host of a shared namespace to be diverted. The host is the one of a virtual service with the
// istio driver, and the one of an HTTPRoute with the gateway-api driver
type DivertHost struct {
	VirtualService string `json:"virtualService,omitempty" yaml:"virtualService,omitempty"`
	HTTPRoute      string `json:"httpRoute,omitempty" yaml:"httpRoute,omitempty"`
	Namespace      string `json:"namespace,omitempty" yaml:"namespace,omitempty"`
}

// ComposeSectionInfo represents information about compose file
type ComposeSectionInfo struct {
	Stack        *Stack          `json:"-" yaml:"-"`
	ComposesInfo ComposeInfoList `json:"manifest,omitempty" yaml:"manifest,omitempty"`
}

type ComposeInfoList []ComposeInfo

type ComposeInfo struct {
	File             string           `json:"file,omitempty" yaml:"file,omitempty"`
	ServicesToDeploy ServicesToDeploy `json:"services,omitempty" yaml:"services,omitempty"`
}

type ServicesToDeploy []string

// DeployCommand represents a command to be executed
type DeployCommand struct {
	Name    string `json:"name,omitempty" yaml:"name,omitempty"`
	Command string `json:"command,omitempty" yaml:"command,omitempty"`
}

func getManifestFromOktetoFile(cwd string, fs afero.Fs) (*Manifest, error) {
	manifestPath, err := discovery.GetOktetoManifestPath(cwd)
	if err != nil {
		return nil, err
	}
	oktetoLog.Infof("Found okteto manifest file on path: %s", manifestPath)
	oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Found okteto manifest on %s", manifestPath)
	oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Unmarshalling manifest...")
	devManifest, err := getManifestFromFile(cwd, manifestPath, fs)
	if err != nil {
		return nil, err
	}
	oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Okteto manifest unmarshalled successfully")
	return devManifest, nil
}

func getManifestFromDevFilePath(cwd, manifestPath string, fs afero.Fs) (*Manifest, error) {
	if manifestPath != "" && !filepath.IsAbs(manifestPath) {
		manifestPath = filepath.Join(cwd, manifestPath)
	}
	if manifestPath != "" && filesystem.FileExistsAndNotDir(manifestPath, afero.NewOsFs()) {
		return getManifestFromFile(cwd, manifestPath, fs)
	}

	return nil, discovery.ErrOktetoManifestNotFound
}

func pathExistsAndDir(path string) bool {
	info, err := os.Stat(path)
	if err != nil && os.IsNotExist(err) {
		return false
	}
	return info.IsDir()
}

// GetManifestV2 gets a manifest from a path or searches for the files to generate it
func GetManifestV2(manifestPath string, fs afero.Fs) (*Manifest, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}

	manifest, err := getManifestFromDevFilePath(cwd, manifestPath, fs)
	if err != nil {
		if !errors.Is(err, discovery.ErrOktetoManifestNotFound) {
			return nil, err
		}
	}

	if manifest != nil {
		return manifest, nil
	}

	if manifestPath != "" && pathExistsAndDir(manifestPath) {
		cwd = manifestPath
	}

	manifest, err = getManifestFromOktetoFile(cwd, fs)
	if err != nil {
		if !errors.Is(err, discovery.ErrOktetoManifestNotFound) {
			return nil, err
		}
	}

	if manifest != nil {
		return manifest, nil
	}

	inferredManifest, err := GetInferredManifest(cwd, fs)
	if err != nil {
		return nil, err
	}
	if inferredManifest != nil {
		if inferredManifest.Type == StackType {
			inferredManifest, err = inferredManifest.InferFromStack(cwd)
			if err != nil {
				return nil, err
			}
			if manifest != nil && manifest.Deploy != nil && manifest.Deploy.Endpoints != nil {
				inferredManifest.Deploy.ComposeSection.Stack.Endpoints = manifest.Deploy.Endpoints
			}
			if inferredManifest.Deploy.ComposeSection.Stack.Name != "" {
				inferredManifest.Name = inferredManifest.Deploy.ComposeSection.Stack.Name
			}
		}
		if manifest != nil {
			inferredManifest.mergeWithOktetoManifest(manifest)
		}

		if len(inferredManifest.Manifest) == 0 {
			bytes, err := yaml.Marshal(inferredManifest)
			if err != nil {
				return nil, err
			}
			inferredManifest.Manifest = bytes
		}
		return inferredManifest, nil
	}

	return nil, discovery.ErrOktetoManifestNotFound
}

// getManifestFromFile retrieves the manifest from a given file, okteto manifest or docker-compose
func getManifestFromFile(cwd, manifestPath string, fs afero.Fs) (*Manifest, error) {
	devManifest, err := getOktetoManifest(manifestPath)
	if err != nil {
		oktetoLog.Info("devManifest err, fallback to stack unmarshal")
		stackManifest := &Manifest{
			Type: StackType,
			Deploy: &DeployInfo{
				ComposeSection: &ComposeSectionInfo{
					ComposesInfo: []ComposeInfo{
						{File: manifestPath},
					},
				},
			},
			Dev:   ManifestDevs{},
			Test:  ManifestTests{},
			Build: build.ManifestBuild{},
			Fs:    fs,
		}
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Unmarshalling compose...")

		var composeFiles []string
		for _, composeInfo := range stackManifest.Deploy.ComposeSection.ComposesInfo {
			composeFiles = append(composeFiles, composeInfo.File)
		}
		// We need to ensure that LoadStack has false because we don't want to expand env vars
		s, stackErr := LoadStack("", composeFiles, false, fs)
		if stackErr != nil {
			// if err is from validation, then return the stackErr
			if errors.Is(stackErr, errDependsOn) {
				return nil, stackErr
			}

			if errors.Is(stackErr, oktetoErrors.ErrServiceEmpty) {
				return nil, stackErr
			}

			// We just log the error in this case to not lose the stackErr. Before that, we are returning it
			oktetoLog.Infof("there was an error loading compose file(s): %v", stackErr)
			// if the file has a compose-like name, the compose error is more actionable
			if discovery.IsComposeFilename(manifestPath) {
				return nil, stackErr
			}
			// if not return original manifest err
			return nil, err
		}
		stackManifest.Deploy.ComposeSection.Stack = s
		if stackManifest.Deploy.ComposeSection.Stack.Name != "" {
			stackManifest.Name = stackManifest.Deploy.ComposeSection.Stack.Name
		}
		stackManifest, err = stackManifest.InferFromStack(cwd)
		if err != nil {
			return nil, err
		}
		stackManifest.Manifest = s.Manifest
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Okteto compose unmarshalled successfully")
		return stackManifest, nil
	}
	oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Okteto manifest v2 unmarshalled successfully")
	devManifest.Type = OktetoManifestType
	if devManifest.Deploy != nil && devManifest.Deploy.ComposeSection != nil && len(devManifest.Deploy.ComposeSection.ComposesInfo) > 0 {
		var stackFiles []string
		for _, composeInfo := range devManifest.Deploy.ComposeSection.ComposesInfo {
			stackFiles = append(stackFiles, composeInfo.File)
		}
		// LoadStack should perform validation of the stack read from the file on compose section
		// We need to ensure that LoadStack has false because we don't want to expand env vars
		s, err := LoadStack("", stackFiles, false, fs)
		if err != nil {
			return nil, err
		}
		devManifest.Deploy.ComposeSection.Stack = s
		devManifest, err = devManifest.InferFromStack(cwd)
		if devManifest.Deploy.Endpoints != nil {
			s.Endpoints = devManifest.Deploy.Endpoints
		}
		if err != nil {
			return nil, err
		}
	}
	return devManifest, nil
}

// GetInferredManifest infers the manifest from a directory
func GetInferredManifest(cwd string, fs afero.Fs) (*Manifest, error) {
	pipelinePath, err := discovery.GetOktetoPipelinePath(cwd)
	if err == nil {
		oktetoLog.Infof("Found pipeline on: %s", pipelinePath)
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Found okteto pipeline manifest on %s", pipelinePath)
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Unmarshalling pipeline manifest...")
		pipelineManifest, err := GetManifestV2(pipelinePath, fs)
		if err != nil {
			return nil, err
		}
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Okteto pipeline manifest unmarshalled successfully")
		pipelineManifest.Type = PipelineType
		return pipelineManifest, nil
	}

	composePath, err := discovery.GetComposePath(cwd)
	if err == nil {
		oktetoLog.Infof("Found okteto compose")
		stackPath, err := filepath.Rel(cwd, composePath)
		if err != nil {
			return nil, err
		}
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Found okteto compose manifest on %s", stackPath)
		stackManifest := &Manifest{
			Type: StackType,
			Deploy: &DeployInfo{
				ComposeSection: &ComposeSectionInfo{
					ComposesInfo: []ComposeInfo{
						{File: stackPath},
					},
				},
			},
			Dev:   ManifestDevs{},
			Test:  ManifestTests{},
			Build: build.ManifestBuild{},
			Fs:    fs,
		}
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Unmarshalling compose...")
		var stackFiles []string
		for _, composeInfo := range stackManifest.Deploy.ComposeSection.ComposesInfo {
			stackFiles = append(stackFiles, composeInfo.File)
		}
		s, err := LoadStack("", stackFiles, true, fs)
		if err != nil {
			return nil, err
		}
		stackManifest.Deploy.ComposeSection.Stack = s
		stackManifest.Manifest = s.Manifest
		oktetoLog.AddToBuffer(oktetoLog.InfoLevel, "Okteto compose unmarshalled successfully")

		return stackManifest, nil
	}

	return nil, oktetoErrors.UserError{
		E:    oktetoErrors.ErrCouldNotInferAnyManifest,
		Hint: "Check https://www.okteto.com/docs/get-started/quickstart/ to deploy your application",
	}
}

// getOktetoManifest returns an okteto object from a given file
func getOktetoManifest(devPath string) (*Manifest, error) {
	b, err := os.ReadFile(devPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, discovery.ErrOktetoManifestNotFound
		}
		return nil, err
	}

	if isEmptyManifestFile(b) {
		return nil, fmt.Errorf("%s: %w", oktetoErrors.ErrInvalidManifest, oktetoErrors.ErrEmptyManifest)
	}

	manifest, err := Read(b)
	if err != nil {
		if errors.Is(err, oktetoErrors.ErrNotManifestContentDetected) {
			return nil, err
		}
		return nil, NewManifestFriendlyError(err)
	}

	for name, external := range manifest.External {
		external.SetDefaults(name)
	}

	manifest.ManifestPath = devPath

	return manifest, nil
}

func isEmptyManifestFile(bytes []byte) bool {
	if bytes == nil || strings.TrimSpace(string(bytes)) == "" {
		return true
	}
	return false
}

// Read reads an okteto manifest
func Read(bytes []byte) (*Manifest, error) {
	manifest := NewManifest()

	if bytes != nil {
		if err := yaml.UnmarshalStrict(bytes, manifest); err != nil {
			return nil, err
		}
	}

	if err := manifest.setDefaults(); err != nil {
		return nil, err
	}

	if err := manifest.validate(); err != nil {
		return nil, err
	}

	manifest.Manifest = bytes
	manifest.Type = OktetoManifestType
	return manifest, nil
}

func (m *Manifest) validate() error {
	if err := m.Build.Validate(); err != nil {
		return err
	}
	if err := m.Dependencies.Validate(); err != nil {
		return err
	}
	return m.validateDivert()
}

func (s *Secret) validate() error {
	if s.LocalPath == "" || s.RemotePath == "" {
		return fmt.Errorf("secrets must follow the syntax 'LOCAL_PATH:REMOTE_PATH:MODE'")
	}

	if exists := filesystem.FileExistsAndNotDir(s.LocalPath, afero.NewOsFs()); !exists {
		return fmt.Errorf("secret '%s' is not a regular file", s.LocalPath)
	}

	if !strings.HasPrefix(s.RemotePath, "/") {
		return fmt.Errorf("secret remote path '%s' must be an absolute path", s.RemotePath)
	}

	return nil
}

// SanitizeSvcNames sanitizes service names in 'dev', 'build' and 'global forward' sections
func (m *Manifest) SanitizeSvcNames() error {
	sanitizedServicesNames := make(map[string]string)
	for devKey, dev := range m.Dev {
		if shouldBeSanitized(devKey) {
			sanitizedSvcName := sanitizeName(devKey)
			if _, ok := m.Dev[sanitizedSvcName]; ok {
				return fmt.Errorf("could not sanitize '%s'. Service with name '%s' already exists", devKey, sanitizedSvcName)
			}
			dev.Name = sanitizedSvcName
			m.Dev[sanitizedSvcName] = dev
			sanitizedServicesNames[devKey] = sanitizedSvcName
			delete(m.Dev, devKey)
		}
	}

	for buildKey, build := range m.Build {
		if shouldBeSanitized(buildKey) {
			sanitizedSvcName := sanitizeName(buildKey)
			if _, ok := m.Build[sanitizedSvcName]; ok {
				return fmt.Errorf("could not sanitize '%s'. Service with name '%s' already exists", buildKey, sanitizedSvcName)
			}
			m.Build[sanitizedSvcName] = build
			sanitizedServicesNames[buildKey] = sanitizedSvcName
			delete(m.Build, buildKey)
		}
	}

	for idx := range m.GlobalForward {
		gfServiceName := m.GlobalForward[idx].ServiceName
		if shouldBeSanitized(gfServiceName) {
			sanitizedSvcName := sanitizeName(gfServiceName)
			sanitizedServicesNames[gfServiceName] = sanitizedSvcName
			m.GlobalForward[idx].ServiceName = sanitizedSvcName
		}
	}

	for previousName, newName := range sanitizedServicesNames {
		oktetoLog.Warning("Service '%s' specified in okteto manifest has been sanitized into '%s'.", previousName, newName)
	}

	return nil
}

func (m *Manifest) validateDivert() error {
	if m.Deploy == nil {
		return nil
	}
	if m.Deploy.Divert == nil {
		return nil
	}

	return m.Deploy.Divert.Validate()
}

// Validate checks the divert configuration with the rules of its driver
func (d *DivertDeploy) Validate() error {
	switch d.Driver {
	case constants.OktetoDivertGatewayAPIDriver:
		return d.validateGatewayAPI()
	case constants.OktetoDivertIstioDriver:
		return d.validateIstio()
	default:
		return fmt.Errorf("the divert driver '%s' isn't supported", d.Driver)
	}
}

func (d *DivertDeploy) validateGatewayAPI() error {
	if d.Namespace != "" {
		return ErrDivertNamespaceNotSupported
	}
	if len(d.VirtualServices) > 0 {
		return fmt.Errorf("the field 'deploy.divert.virtualServices' is not supported with the gateway-api driver")
	}
	if len(d.Services) == 0 && len(d.Hosts) == 0 {
		return fmt.Errorf("the field 'deploy.divert.services' or the field 'deploy.divert.hosts' is mandatory")
	}
	for i := range d.Services {
		if d.Services[i].Name == "" {
			return fmt.Errorf("the field 'deploy.divert.services[%d].name' is mandatory", i)
		}
		if d.Services[i].Namespace == "" {
			return fmt.Errorf("the field 'deploy.divert.services[%d].namespace' is mandatory", i)
		}
	}
	for i := range d.Hosts {
		if d.Hosts[i].VirtualService != "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].virtualService' is not supported with the gateway-api driver", i)
		}
		if d.Hosts[i].HTTPRoute == "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].httpRoute' is mandatory", i)
		}
		if d.Hosts[i].Namespace == "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].namespace' is mandatory", i)
		}
	}
	return nil
}

func (d *DivertDeploy) validateIstio() error {
	if d.DeprecatedService != "" {
		return fmt.Errorf("the field 'deploy.divert.service' is not supported with the istio driver")
	}
	if d.Namespace != "" {
		return fmt.Errorf("the field 'deploy.divert.namespace' is not supported with the istio driver")
	}
	if len(d.Services) > 0 {
		return fmt.Errorf("the field 'deploy.divert.services' is not supported with the istio driver")
	}
	if len(d.VirtualServices) == 0 {
		return fmt.Errorf("the field 'deploy.divert.virtualServices' is mandatory")
	}
	for i := range d.VirtualServices {
		if d.VirtualServices[i].Name == "" {
			return fmt.Errorf("the field 'deploy.divert.virtualServices[%d].name' is mandatory", i)
		}
		if d.VirtualServices[i].Namespace == "" {
			return fmt.Errorf("the field 'deploy.divert.virtualServices[%d].namespace' is mandatory", i)
		}
	}
	for i := range d.Hosts {
		if d.Hosts[i].HTTPRoute != "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].httpRoute' is not supported with the istio driver", i)
		}
		if d.Hosts[i].VirtualService == "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].virtualService' is mandatory", i)
		}
		if d.Hosts[i].Namespace == "" {
			return fmt.Errorf("the field 'deploy.divert.hosts[%d].namespace' is mandatory", i)
		}
	}
	return nil
}

// SharedNamespaces returns the namespaces the divert configuration takes traffic from, without duplicates: the one
// of the configuration first, then the ones of its services and then the ones of its hosts, in the order they are
// declared
func (d *DivertDeploy) SharedNamespaces() []string {
	result := []string{}
	add := func(namespace string) {
		if namespace == "" || slices.Contains(result, namespace) {
			return
		}
		result = append(result, namespace)
	}
	add(d.Namespace)
	for i := range d.Services {
		add(d.Services[i].Namespace)
	}
	for i := range d.Hosts {
		add(d.Hosts[i].Namespace)
	}
	return result
}

// IsDivertedFrom returns false when everything the divert configuration diverts is in the given namespace, which
// happens when the manifest is deployed in the shared namespace itself: there is nothing to divert there. Only the
// gateway-api driver declares the namespace of what it diverts in its services and hosts
func (d *DivertDeploy) IsDivertedFrom(namespace string) bool {
	if d.Driver != constants.OktetoDivertGatewayAPIDriver && d.Driver != constants.OktetoDivertLegacyNginxDriver {
		return d.Namespace != namespace
	}
	shared := d.SharedNamespaces()
	for i := range shared {
		if shared[i] != namespace {
			return true
		}
	}
	return len(shared) == 0
}

func (m *Manifest) setDefaults() error {
	if m.Deploy != nil && m.Deploy.Divert != nil {
		var err error
		if m.Deploy.Divert.Driver == "" {
			m.Deploy.Divert.Driver = constants.OktetoDivertGatewayAPIDriver
		}
		if m.Deploy.Divert.Driver == constants.OktetoDivertLegacyNginxDriver {
			legacyNginxDriverWarningOnce.Do(func() {
				oktetoLog.Warning("The divert driver '%s' is deprecated and will be removed in a future version. Use '%s' instead", constants.OktetoDivertLegacyNginxDriver, constants.OktetoDivertGatewayAPIDriver)
			})
			m.Deploy.Divert.Driver = constants.OktetoDivertGatewayAPIDriver
		}
		m.Deploy.Divert.Namespace, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Namespace)
		if err != nil {
			return err
		}
		for i := range m.Deploy.Divert.Services {
			m.Deploy.Divert.Services[i].Name, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Services[i].Name)
			if err != nil {
				return err
			}
			m.Deploy.Divert.Services[i].Namespace, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Services[i].Namespace)
			if err != nil {
				return err
			}
		}
		for i := range m.Deploy.Divert.Hosts {
			m.Deploy.Divert.Hosts[i].VirtualService, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Hosts[i].VirtualService)
			if err != nil {
				return err
			}
			m.Deploy.Divert.Hosts[i].HTTPRoute, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Hosts[i].HTTPRoute)
			if err != nil {
				return err
			}
			m.Deploy.Divert.Hosts[i].Namespace, err = env.ExpandEnvIfNotEmpty(m.Deploy.Divert.Hosts[i].Namespace)
			if err != nil {
				return err
			}
		}
	}
	for dName, d := range m.Dev {
		if d.Name == "" {
			d.Name = dName
		}
		if err := d.expandEnvVars(); err != nil {
			return fmt.Errorf("error on dev '%s': %w", d.Name, err)
		}
		for _, s := range d.Services {
			if err := s.expandEnvVars(); err != nil {
				return fmt.Errorf("error on dev '%s': %w", d.Name, err)
			}
			if err := s.validateForExtraFields(); err != nil {
				return fmt.Errorf("error on dev '%s': %w", d.Name, err)
			}
		}

		if err := d.SetDefaults(); err != nil {
			return fmt.Errorf("error on dev '%s': %w", d.Name, err)
		}

		sort.SliceStable(d.Forward, func(i, j int) bool {
			return d.Forward[i].Less(&d.Forward[j])
		})

		sort.SliceStable(d.Reverse, func(i, j int) bool {
			return d.Reverse[i].Local < d.Reverse[j].Local
		})

		if err := d.translateDeprecatedVolumeFields(); err != nil {
			return err
		}
	}

	for _, b := range m.Build {
		if b == nil {
			continue
		}

		if !(b.Image != "" && len(b.VolumesToInclude) > 0 && b.Dockerfile == "") {
			b.SetBuildDefaults()
		}
	}

	if m.Destroy == nil {
		m.Destroy = &DestroyInfo{}
	}

	return nil
}

func (m *Manifest) mergeWithOktetoManifest(other *Manifest) {
	if len(m.Dev) == 0 && len(other.Dev) != 0 {
		m.Dev = other.Dev
	}
}

// ExpandEnvVars expands env vars to be set on the manifest
func (manifest *Manifest) ExpandEnvVars() error {
	var err error
	if manifest.Deploy != nil {
		if manifest.Deploy.Image != "" {
			manifest.Deploy.Image, err = envsubst.String(manifest.Deploy.Image)
			if err != nil {
				return errors.New("could not parse env vars for an image used for remote deploy")
			}
		}
		if manifest.Deploy.ComposeSection != nil && manifest.Deploy.ComposeSection.Stack != nil {
			var stackFiles []string
			for _, composeInfo := range manifest.Deploy.ComposeSection.ComposesInfo {
				stackFiles = append(stackFiles, composeInfo.File)
			}
			s, err := LoadStack("", stackFiles, true, manifest.Fs)
			if err != nil {
				oktetoLog.Infof("Could not reload stack manifest: %s", err)
				s = manifest.Deploy.ComposeSection.Stack
			}
			s.Namespace = manifest.Deploy.ComposeSection.Stack.Namespace
			s.Context = manifest.Deploy.ComposeSection.Stack.Context
			for svcName, svc := range s.Services {
				if _, ok := manifest.Build[svcName]; svc.Build == nil && len(svc.VolumeMounts) == 0 && !ok {
					continue
				}
				tag := fmt.Sprintf("${OKTETO_BUILD_%s_IMAGE}", strings.ToUpper(strings.ReplaceAll(svcName, "-", "_")))
				expandedTag, err := env.ExpandEnv(tag)
				if err != nil {
					return err
				}
				if expandedTag != "" {
					svc.Image = expandedTag
				}
			}
			manifest.Deploy.ComposeSection.Stack = s
			if len(manifest.Deploy.Endpoints) > 0 {
				if len(manifest.Deploy.ComposeSection.Stack.Endpoints) > 0 {
					oktetoLog.Warning("Endpoints are defined in the stack and in the manifest. The endpoints defined in the manifest will be used")
				}
				manifest.Deploy.ComposeSection.Stack.Endpoints = manifest.Deploy.Endpoints
			}
			cwd, err := os.Getwd()
			if err != nil {
				oktetoLog.Info("could not detect working directory")
			}
			manifest, err = manifest.InferFromStack(cwd)
			if err != nil {
				return err
			}
		}
	}
	if manifest.Destroy != nil {
		if manifest.Destroy.Image != "" {
			manifest.Destroy.Image, err = env.ExpandEnv(manifest.Destroy.Image)
			if err != nil {
				return err
			}
		}
	}

	for devName, devInfo := range manifest.Dev {
		manifest.InferAutocreateImageFromBuild(devName)
		if devInfo.Image != "" {
			devInfo.Image, err = env.ExpandEnvIfNotEmpty(devInfo.Image)
			if err != nil {
				return err
			}
		}
	}

	for _, mf := range manifest.Test {
		if mf.expandEnvVars() != nil {
			return err
		}
	}

	return nil
}

// InferAutocreateImageFromBuild sets the image of an 'autocreate' development container that doesn't define one
// to the image built by the 'build' entry with the same name, referenced as ${OKTETO_BUILD_<NAME>_IMAGE}
func (manifest *Manifest) InferAutocreateImageFromBuild(devName string) {
	dev, ok := manifest.Dev[devName]
	if !ok || !dev.Autocreate || dev.Image != "" {
		return
	}
	if _, ok := manifest.Build[devName]; !ok {
		return
	}
	dev.Image = fmt.Sprintf("${OKTETO_BUILD_%s_IMAGE}", strings.ToUpper(strings.ReplaceAll(devName, "-", "_")))
}

// InferFromStack infers data, mainly dev services and build information from services defined in the stackfile
func (m *Manifest) InferFromStack(cwd string) (*Manifest, error) {
	for svcName, svcInfo := range m.Deploy.ComposeSection.Stack.Services {
		d, err := svcInfo.ToDev(svcName)
		if err != nil {
			return nil, err
		}

		d.parentSyncFolder = cwd

		if _, ok := m.Dev[svcName]; !ok && len(d.Sync.Folders) > 0 {
			m.Dev[svcName] = d
		}

		if svcInfo.Build == nil && len(svcInfo.VolumeMounts) == 0 {
			continue
		}

		buildInfo := svcInfo.Build

		// Only if the build section of the service is empty, the service specifies an image and there are
		// volume mounts we should create a custom Dockerfile including the volumes and generate the proper build section
		if svcInfo.Build == nil && svcInfo.Image != "" && len(svcInfo.VolumeMounts) > 0 {
			// This check is to prevent that we modify the build section of the manifest if that service is already
			// defined there. In that case, we should just skip this and don't generate the custom Dockerfile and
			// build info
			if _, ok := m.Build[svcName]; ok {
				continue
			}

			context, err := getBuildContextForComposeWithVolumeMounts(m)
			if err != nil {
				return nil, err
			}

			for idx, volume := range svcInfo.VolumeMounts {
				localPath := volume.LocalPath
				if filepath.IsAbs(localPath) {
					localPath, err = filepath.Rel(context, volume.LocalPath)
					if err != nil {
						localPath, err = filepath.Rel(cwd, volume.LocalPath)
						if err != nil {
							oktetoLog.Infof("can not find svc[%s].build.volumes to include relative to svc[%s].build.context", svcName, svcName)
						}
					}
				}
				volume.LocalPath = localPath
				svcInfo.VolumeMounts[idx] = volume
			}

			buildInfo, err = build.CreateDockerfileWithVolumeMounts(context, svcInfo.Image, svcInfo.VolumeMounts, m.Fs)
			if err != nil {
				return nil, err
			}

			svcInfo.Build = buildInfo
		} else {
			if buildInfo == nil {
				buildInfo = &build.Info{}
			}

			if len(svcInfo.VolumeMounts) > 0 {
				buildInfo.VolumesToInclude = svcInfo.VolumeMounts
			}

			if svcInfo.Image != "" {
				buildInfo.Image = svcInfo.Image
			}

			contextAbs := buildInfo.Context
			contextIsAbs := filepath.IsAbs(contextAbs)
			dockerFileIsAbs := filepath.IsAbs(buildInfo.Dockerfile)
			switch {
			case contextIsAbs && dockerFileIsAbs:
				buildInfo.Dockerfile, err = filepath.Rel(contextAbs, buildInfo.Dockerfile)
				if err != nil {
					return nil, err
				}
			case !contextIsAbs && !dockerFileIsAbs:
				oktetoLog.Infof("context and dockerfile are relative")
			case !contextIsAbs && dockerFileIsAbs:
				oktetoLog.Infof("context is not absolute but dockerfile is absolute")
			default: // contextIsAbs && !dockerFileIsAbs
				oktetoLog.Infof("context is absolute but dockerfile is relative")
			}
		}

		if _, ok := m.Build[svcName]; !ok {
			m.Build[svcName] = buildInfo
		}
	}
	if err := m.setDefaults(); err != nil {
		oktetoLog.Infof("failed to set defaults: %s", err)
	}
	return m, nil
}

// HasDependencies returns true if the manifest has dependencies
func (m *Manifest) HasDependencies() bool {
	if m.Dependencies == nil {
		return false
	}
	return len(m.Dependencies) > 0
}

// HasDev checks if manifestDevs has a dev name as key
func (d ManifestDevs) HasDev(name string) bool {
	_, ok := d[name]
	return ok
}

// GetDevs returns a list of strings with the keys of devs defined
func (d ManifestDevs) GetDevs() []string {
	devs := []string{}
	for k := range d {
		devs = append(devs, k)
	}
	return devs
}

func (m *Manifest) GetBuildServices() map[string]bool {
	images := map[string]bool{}
	for service := range m.Build {
		images[service] = true
	}
	return images
}

func (m *Manifest) GetStack() *Stack {
	if m.Deploy == nil || m.Deploy.ComposeSection == nil {
		return nil
	}
	return m.Deploy.ComposeSection.Stack
}

func (m *Manifest) HasDependenciesSection() bool {
	if m == nil {
		return false
	}
	return len(m.Dependencies) > 0
}

func (m *Manifest) HasBuildSection() bool {
	if m == nil {
		return false
	}
	return len(m.Build) > 0
}

func (m *Manifest) HasDeploySection() bool {
	if m == nil {
		return false
	}
	return m.Deploy != nil &&
		(len(m.Deploy.Commands) > 0 ||
			(m.Deploy.ComposeSection != nil &&
				m.Deploy.ComposeSection.ComposesInfo != nil))
}

// getBuildContextForComposeWithVolumeMounts This function is very specific for the scenario of compose with
// volume mounts where an image wrapping the image specified in the compose is built. This heuristic to calculate
// the build context is:
//   - If the manifestPath property is set, we should use the directory where the manifest is located.
//     We use GetWorkdirFromManifestPath because it takes care of the case of .okteto directory
//   - If there is any compose info, we should use the directory where the first compose is located.
//     We use GetWorkdirFromManifestPath because it takes care of the case of .okteto directory
//   - If none of the other conditions is met, we just use the current directory
func getBuildContextForComposeWithVolumeMounts(m *Manifest) (string, error) {
	context, err := filepath.Abs(".")
	if err != nil {
		return "", err
	}

	hasComposeInfo := m.Deploy != nil &&
		m.Deploy.ComposeSection != nil &&
		len(m.Deploy.ComposeSection.ComposesInfo) > 0

	if m.ManifestPath != "" {
		context = filesystem.GetWorkdirFromManifestPath(m.ManifestPath)
	} else if hasComposeInfo {
		context = filesystem.GetWorkdirFromManifestPath(m.Deploy.ComposeSection.ComposesInfo[0].File)
	}

	return context, nil
}

func (di DeployInfo) IsEmpty() bool {
	if len(di.Commands) > 0 {
		return false
	}
	if di.ComposeSection != nil && di.ComposeSection.Stack != nil {
		return false
	}
	if di.Divert != nil {
		return false
	}
	if di.Endpoints != nil {
		return false
	}
	return true
}

func (di DestroyInfo) IsEmpty() bool {
	if di.Image != "" {
		return false
	}
	if len(di.Commands) > 0 {
		return false
	}
	return true
}

func (mt ManifestTests) IsEmpty() bool {
	return len(mt) == 0
}

func (m *Manifest) ValidateForCLIOnly() error {
	if m.Type == StackType {
		return oktetoErrors.UserError{
			E: fmt.Errorf("Docker Compose is only available using the Okteto Platform"),
			Hint: `Visit our docs to learn more about the Okteto Platform:
    https://www.okteto.com/docs`,
		}
	}

	invalidFields := []string{}
	if !(m.Build == nil || m.Build.IsEmpty()) {
		invalidFields = append(invalidFields, "build")
	}
	if !(m.Dependencies == nil || m.Dependencies.IsEmpty()) {
		invalidFields = append(invalidFields, "dependencies")
	}
	if !(m.Deploy == nil || m.Deploy.IsEmpty()) {
		invalidFields = append(invalidFields, "deploy")
	}
	if !(m.Destroy == nil || m.Destroy.IsEmpty()) {
		invalidFields = append(invalidFields, "destroy")
	}
	if !(m.External == nil || m.External.IsEmpty()) {
		invalidFields = append(invalidFields, "external")
	}
	if !(m.Test == nil || m.Test.IsEmpty()) {
		invalidFields = append(invalidFields, "test")
	}
	if m.Icon != "" {
		invalidFields = append(invalidFields, "icon")
	}
	if m.Name != "" {
		invalidFields = append(invalidFields, "name")
	}
	if len(invalidFields) > 0 {
		return oktetoErrors.UserError{
			E:    fmt.Errorf("the following fields are only available installing Okteto in your cluster: %s", strings.Join(invalidFields, ", ")),
			Hint: "Visit our docs to learn more about the Okteto Platform:\n    https://www.okteto.com/docs",
		}
	}
	return nil
}

// IsEmpty returns true if the divert section is empty
func (d *DivertDeploy) IsEmpty() bool {
	return d == nil ||
		d.Driver == "" &&
			d.Namespace == "" &&
			len(d.Services) == 0 &&
			len(d.VirtualServices) == 0 &&
			len(d.Hosts) == 0 &&
			d.DeprecatedService == "" &&
			d.DeprecatedDeployment == "" &&
			d.DeprecatedPort == 0
}
