// Copyright 2024 The Okteto Authors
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
	"bufio"
	"context"
	"encoding/csv"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	dockerConfig "github.com/docker/cli/cli/config"
	"github.com/moby/buildkit/client"
	buildctl "github.com/moby/buildkit/cmd/buildctl/build"
	"github.com/moby/buildkit/session"
	"github.com/moby/buildkit/session/auth/authprovider"
	"github.com/moby/buildkit/session/secrets"
	"github.com/moby/buildkit/session/sshforward/sshprovider"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/okteto/okteto/pkg/env"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/log/io"
	"github.com/okteto/okteto/pkg/registry"
	"github.com/okteto/okteto/pkg/types"
	"github.com/spf13/afero"
	"github.com/tonistiigi/fsutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
)

const (
	// PermissionsOwnerOnly is the permission for the secret temp folder
	PermissionsOwnerOnly = 0700

	// OciMediaTypesEnvVar controls whether BuildKit uses OCI media types for image exports.
	// Defaults to true (OCI media types). Set to false for legacy Docker media types.
	OciMediaTypesEnvVar = "OKTETO_BUILD_OCI_MEDIATYPES"

	// BuildCompressionEnvVar sets the compression type of the exported image layers
	// (gzip, estargz, zstd, uncompressed). Unset means BuildKit's default.
	BuildCompressionEnvVar = "OKTETO_BUILD_COMPRESSION"

	// BuildCompressionLevelEnvVar sets the compression level of the exported image layers
	// (0-22 for zstd, 0-9 for gzip). Unset means BuildKit's default.
	BuildCompressionLevelEnvVar = "OKTETO_BUILD_COMPRESSION_LEVEL"

	// BuildForceCompressionEnvVar forces recompression of already compressed layers.
	// Unset means BuildKit's default.
	BuildForceCompressionEnvVar = "OKTETO_BUILD_FORCE_COMPRESSION"

	// AlphaBuildCompressionEnvVar is the legacy name of BuildCompressionEnvVar.
	//
	// Deprecated: use BuildCompressionEnvVar instead.
	AlphaBuildCompressionEnvVar = "OKTETO_ALPHA_BUILD_COMPRESSION"

	// AlphaBuildCompressionLevelEnvVar is the legacy name of BuildCompressionLevelEnvVar.
	//
	// Deprecated: use BuildCompressionLevelEnvVar instead.
	AlphaBuildCompressionLevelEnvVar = "OKTETO_ALPHA_BUILD_COMPRESSION_LEVEL"

	// AlphaBuildForceCompressionEnvVar is the legacy name of BuildForceCompressionEnvVar.
	//
	// Deprecated: use BuildForceCompressionEnvVar instead.
	AlphaBuildForceCompressionEnvVar = "OKTETO_ALPHA_BUILD_FORCE_COMPRESSION"
)

// compressionEnvVar maps a BuildKit image exporter attribute to the env var that sets it
// and its deprecated alias
type compressionEnvVar struct {
	name           string
	deprecatedName string
	attr           string
}

var compressionEnvVars = []compressionEnvVar{
	{name: BuildCompressionEnvVar, deprecatedName: AlphaBuildCompressionEnvVar, attr: "compression"},
	{name: BuildCompressionLevelEnvVar, deprecatedName: AlphaBuildCompressionLevelEnvVar, attr: "compression-level"},
	{name: BuildForceCompressionEnvVar, deprecatedName: AlphaBuildForceCompressionEnvVar, attr: "force-compression"},
}

// SolveOptBuilder is a builder for SolveOpt
type SolveOptBuilder struct {
	logger        *io.Controller
	imageCtrl     registry.ImageCtrl
	reg           IsInOktetoRegistryChecker
	okCtx         OktetoContextInterface
	clientFactory clientFactory
	fs            afero.Fs
	secretMgr     secretBuildManager
	buildContext  buildContextStrategy
}

// OktetoContextInterface is an interface to interact with the okteto context
type OktetoContextInterface interface {
	GetCurrentName() string
	GetNamespace() string
	GetGlobalNamespace() string
	GetCurrentBuilder() string
	GetCurrentCertStr() string
	GetCurrentCfg() *clientcmdapi.Config
	GetCurrentToken() string
	GetCurrentUser() string
	IsOktetoCluster() bool
	IsInsecure() bool
	UseContextByBuilder()
	GetTokenByContextName(name string) (string, error)
	GetRegistryURL() string
}

type clientFactory interface {
	GetBuildkitClient(ctx context.Context) (*client.Client, error)
}

// IsInOktetoRegistryChecker is a checker for if an image is in the okteto registry
type IsInOktetoRegistryChecker interface {
	IsOktetoRegistry(image string) bool
	IsGlobalRegistry(image string) bool
}

// NewSolveOptBuilder creates a new SolveOptBuilder
func NewSolveOptBuilder(cf clientFactory, reg IsInOktetoRegistryChecker, okCtx OktetoContextInterface, fs afero.Fs, logger *io.Controller, secretMgr secretBuildManager) (*SolveOptBuilder, error) {
	return &SolveOptBuilder{
		logger:        logger,
		imageCtrl:     registry.NewImageCtrl(okCtx),
		reg:           reg,
		fs:            fs,
		secretMgr:     secretMgr,
		clientFactory: cf,
		okCtx:         okCtx,
		buildContext:  newBuildContextStrategy(fs, logger),
	}, nil
}

// Build creates a new SolveOpt
func (b *SolveOptBuilder) Build(ctx context.Context, buildOptions *types.BuildOptions) (*client.SolveOpt, error) {
	// check that the images are in the right format
	if err := b.validateTags(buildOptions.Tag); err != nil {
		return nil, err
	}

	// extend okteto.dev images into the extended syntax
	buildOptions.Tag = b.extendRegistries(buildOptions.Tag)
	for i := range buildOptions.CacheFrom {
		buildOptions.CacheFrom[i] = b.extendRegistries(buildOptions.CacheFrom[i])
	}
	for i := range buildOptions.ExportCache {
		buildOptions.ExportCache[i] = b.extendRegistries(buildOptions.ExportCache[i])
	}

	// inject secrets to buildkit from temp folder
	if err := b.replaceSecretsSourceEnvWithTempFile(buildOptions); err != nil {
		return nil, fmt.Errorf("failed to process build secrets: %w", err)
	}

	var localDirs map[string]string
	var frontendAttrs map[string]string

	if uri, err := url.ParseRequestURI(buildOptions.Path); err != nil || (uri != nil && (uri.Scheme == "" || uri.Host == "")) {

		if buildOptions.File == "" {
			buildOptions.File = filepath.Join(buildOptions.Path, "Dockerfile")
		}
		if _, err := b.fs.Stat(buildOptions.File); os.IsNotExist(err) {
			return nil, fmt.Errorf("file '%s' not found: %w", buildOptions.File, err)
		}
		localDirs = map[string]string{
			"context":    buildOptions.Path,
			"dockerfile": filepath.Dir(buildOptions.File),
		}
		frontendAttrs = map[string]string{
			"filename": filepath.Base(buildOptions.File),
		}
	} else {
		frontendAttrs = map[string]string{
			"context": buildOptions.Path,
		}
	}

	if buildOptions.Platform != "" {
		frontendAttrs["platform"] = buildOptions.Platform
	}
	if buildOptions.Target != "" {
		frontendAttrs["target"] = buildOptions.Target
	}
	if buildOptions.NoCache {
		frontendAttrs["no-cache"] = ""
	}

	buildkitClient, err := b.clientFactory.GetBuildkitClient(ctx)
	if err != nil {
		return nil, err
	}

	frontendRetriever, err := NewFrontendRetriever(ctx, buildkitClient, b.logger)
	if err != nil {
		return nil, err
	}
	frontend := frontendRetriever.GetFrontend(buildOptions)
	if frontend.Image != "" {
		frontendAttrs["source"] = frontend.Image
	}

	if len(buildOptions.ExtraHosts) > 0 {
		hosts := ""
		for _, eh := range buildOptions.ExtraHosts {
			hosts += fmt.Sprintf("%s=%s,", eh.Hostname, eh.IP)
		}
		frontendAttrs["add-hosts"] = strings.TrimSuffix(hosts, ",")
	}

	maxArgFormatParts := 2
	for _, buildArg := range buildOptions.BuildArgs {
		kv := strings.SplitN(buildArg, "=", maxArgFormatParts)
		if len(kv) != maxArgFormatParts {
			return nil, fmt.Errorf("invalid build-arg value %s", buildArg)
		}
		frontendAttrs["build-arg:"+kv[0]] = kv[1]
	}
	attachable := []session.Attachable{}
	if b.okCtx.IsOktetoCluster() {
		apCtx := &authProviderContext{
			isOkteto: b.okCtx.IsOktetoCluster(),
			context:  b.okCtx.GetCurrentName(),
			token:    b.okCtx.GetCurrentToken(),
			cert:     b.okCtx.GetCurrentCertStr(),
		}

		ap := newDockerAndOktetoAuthProvider(b.okCtx.GetRegistryURL(), b.okCtx.GetCurrentUser(), b.okCtx.GetCurrentToken(), apCtx, os.Stderr)
		attachable = append(attachable, ap)
	} else {
		dockerCfg := dockerConfig.LoadDefaultConfigFile(os.Stderr)
		authProviderConfig := authprovider.DockerAuthProviderConfig{
			AuthConfigProvider: authprovider.LoadAuthConfig(dockerCfg),
			TLSConfigs:         map[string]*authprovider.AuthTLSConfig{},
		}
		attachable = append(attachable, authprovider.NewDockerAuthProvider(authProviderConfig))
	}

	for _, sess := range buildOptions.SshSessions {
		oktetoLog.Debugf("mounting ssh agent to build from %s with key %s", sess.Target, sess.Id)
		ssh, err := sshprovider.NewSSHAgentProvider([]sshprovider.AgentConfig{{
			ID:    sess.Id,
			Paths: []string{sess.Target},
		}})

		if err != nil {
			return nil, fmt.Errorf("failed to mount ssh agent for %s: %w", sess.Id, err)
		}
		attachable = append(attachable, ssh)
	}

	secretProviders, err := newSecretProviders(buildOptions)
	if err != nil {
		return nil, err
	}
	attachable = append(attachable, secretProviders...)
	localMounts := make(map[string]fsutil.FS, len(localDirs))
	for name, dir := range localDirs {
		mount, err := fsutil.NewFS(dir)
		if err != nil {
			return nil, fmt.Errorf("failed to create local mount for %q: %w", name, err)
		}
		localMounts[name] = mount
	}

	opt := &client.SolveOpt{
		LocalMounts:   localMounts,
		Frontend:      string(frontend.Frontend),
		FrontendAttrs: frontendAttrs,
		Session:       attachable,
		CacheImports:  []client.CacheOptionsEntry{},
		CacheExports:  []client.CacheOptionsEntry{},
		// Setting the internal flag marks the build as internal which prevents the
		// build from appearing in build history and improves performance.
		// NOTE: if at some point we want to expose build history through buildkit's
		// API, we should remove this flag.
		Internal: env.LoadBoolean("OKTETO_BUILDKIT_INTERNAL_MODE"),
	}
	b.buildContext.configure(opt, buildOptions)

	if buildOptions.Tag != "" {
		opt.Exports = []client.ExportEntry{
			{
				Type:  "image",
				Attrs: b.imageExportAttrs(buildOptions.Tag),
			},
		}
	}

	if buildOptions.LocalOutputPath != "" {
		opt.Exports = append(opt.Exports, client.ExportEntry{
			Type:      "local",
			OutputDir: buildOptions.LocalOutputPath,
		})
	}

	for _, cacheFromImage := range buildOptions.CacheFrom {
		opt.CacheImports = append(
			opt.CacheImports,
			client.CacheOptionsEntry{
				Type:  "registry",
				Attrs: map[string]string{"ref": cacheFromImage},
			},
		)
	}

	for _, exportCacheTo := range buildOptions.ExportCache {
		exportType := "inline"
		if exportCacheTo != buildOptions.Tag {
			exportType = "registry"
		}
		opt.CacheExports = append(
			opt.CacheExports,
			client.CacheOptionsEntry{
				Type: exportType,
				Attrs: map[string]string{
					"ref":  exportCacheTo,
					"mode": "max",
				},
			},
		)
	}

	return opt, nil
}

// imageExportAttrs returns the attributes of the BuildKit image exporter to push the given tag
func (b *SolveOptBuilder) imageExportAttrs(tag string) map[string]string {
	exportAttrs := map[string]string{
		"name": tag,
		"push": "true",
	}

	// Values are passed as-is: BuildKit validates them
	for _, v := range compressionEnvVars {
		if value := b.getCompressionEnv(v); value != "" {
			exportAttrs[v.attr] = value
		}
	}

	exportAttrs["oci-mediatypes"] = fmt.Sprintf("%t", env.LoadBooleanOrDefault(OciMediaTypesEnvVar, true))
	return exportAttrs
}

// getCompressionEnv returns the value of the env var, falling back to its deprecated alias
func (b *SolveOptBuilder) getCompressionEnv(v compressionEnvVar) string {
	if value := os.Getenv(v.name); value != "" {
		return value
	}
	value := os.Getenv(v.deprecatedName)
	if value != "" {
		// Logged at debug level: older Okteto platforms only send the deprecated name
		b.logger.Logger().Debugf("%s is deprecated, please use %s instead", v.deprecatedName, v.name)
	}
	return value
}

// validateTags validates the image tags
func (b *SolveOptBuilder) validateTags(imageTag string) error {
	if imageTag == "" {
		return nil
	}
	if strings.HasPrefix(imageTag, b.okCtx.GetCurrentBuilder()) && strings.Count(imageTag, "/") == 2 {
		return nil
	}

	numberOfSlashToBeCorrect := 2
	tags := strings.Split(imageTag, ",")
	for _, tag := range tags {
		if b.reg.IsOktetoRegistry(tag) {
			prefix := constants.DevRegistry
			if b.reg.IsGlobalRegistry(tag) {
				tag = b.imageCtrl.ExpandOktetoGlobalRegistry(tag)
				prefix = constants.GlobalRegistry
			} else {
				tag = b.imageCtrl.ExpandOktetoDevRegistry(tag)
			}
			if strings.Count(tag, "/") != numberOfSlashToBeCorrect {
				return oktetoErrors.UserError{
					E:    fmt.Errorf("'%s' isn't a valid image tag", tag),
					Hint: fmt.Sprintf("The Okteto Registry syntax is: '%s/image_name'", prefix),
				}
			}
		}
	}
	return nil
}

// extendRegistries extends the registries
func (b *SolveOptBuilder) extendRegistries(image string) string {
	if b.okCtx.IsOktetoCluster() {
		image = b.imageCtrl.ExpandOktetoDevRegistry(image)
		image = b.imageCtrl.ExpandOktetoGlobalRegistry(image)
	}
	return image
}

// newSecretProviders returns the provider of the build secrets, if there are any. BuildKit reads the file of a secret
// when a RUN mounts it: the expanded copy for Secrets, and the file itself for RawSecrets
func newSecretProviders(buildOptions *types.BuildOptions) ([]session.Attachable, error) {
	inMemory := &inMemorySecretProvider{values: buildOptions.InMemorySecrets}
	buildSecrets := append(slices.Clone(buildOptions.Secrets), buildOptions.RawSecrets...)
	if len(buildSecrets) > 0 {
		provider, err := buildctl.ParseSecret(buildSecrets)
		if err != nil {
			return nil, err
		}
		if len(inMemory.values) == 0 {
			return []session.Attachable{provider}, nil
		}
		// BuildKit takes a single secrets provider per session, so the in-memory one answers for the rest
		next, ok := provider.(secrets.SecretsServer)
		if !ok {
			return nil, fmt.Errorf("unexpected build secrets provider %T", provider)
		}
		inMemory.next = next
	}
	if len(inMemory.values) == 0 {
		return nil, nil
	}
	return []session.Attachable{inMemory}, nil
}

// inMemorySecretProvider serves the secrets kept in memory, and passes any other secret on to next
type inMemorySecretProvider struct {
	values map[string][]byte
	next   secrets.SecretsServer
}

func (p *inMemorySecretProvider) Register(server *grpc.Server) {
	secrets.RegisterSecretsServer(server, p)
}

func (p *inMemorySecretProvider) GetSecret(ctx context.Context, req *secrets.GetSecretRequest) (*secrets.GetSecretResponse, error) {
	if value, ok := p.values[req.ID]; ok {
		return &secrets.GetSecretResponse{Data: value}, nil
	}
	if p.next == nil {
		return nil, status.Errorf(codes.NotFound, "secret %s not found", req.ID)
	}
	return p.next.GetSecret(ctx, req)
}

// replaceSecretsSourceEnvWithTempFile reads the content of the src of a secret and replaces the envs to mount into dockerfile
func (b *SolveOptBuilder) replaceSecretsSourceEnvWithTempFile(buildOptions *types.BuildOptions) error {
	// for each secret at buildOptions extract the src
	// read the content of the file
	// create a new file under secretTempFolder with the expanded content
	// replace the src of the secret with the tempSrc
	for indx, s := range buildOptions.Secrets {
		csvReader := csv.NewReader(strings.NewReader(s))
		fields, err := csvReader.Read()
		if err != nil {
			return fmt.Errorf("error reading the csv secret, %w", err)
		}

		newFields := make([]string, len(fields))
		for indx, field := range fields {
			key, value, found := strings.Cut(field, "=")
			if !found {
				return fmt.Errorf("secret format error")
			}

			if key == "src" || key == "source" {
				tempFileName, err := b.createTempFileWithExpandedEnvsAtSource(value)
				if err != nil {
					return fmt.Errorf("error creating the temp file with expanded values: %w", err)
				}
				value = tempFileName
			}
			newFields[indx] = fmt.Sprintf("%s=%s", key, value)
		}
		buildOptions.Secrets[indx] = strings.Join(newFields, ",")
	}
	return nil
}

// createTempFileWithExpandedEnvsAtSource creates a temp file with the expanded values of envs in local secrets
func (b *SolveOptBuilder) createTempFileWithExpandedEnvsAtSource(sourceFile string) (string, error) {
	srcFile, err := b.fs.Open(sourceFile)
	if err != nil {
		return "", err
	}

	// create temp file
	tmpfile, err := afero.TempFile(b.fs, b.secretMgr.GetSecretTempFolder(), "secret-")
	if err != nil {
		return "", err
	}

	writer := bufio.NewWriter(tmpfile)

	sc := bufio.NewScanner(srcFile)
	for sc.Scan() {
		// expand content
		srcContent, err := env.ExpandEnv(sc.Text())
		if err != nil {
			return "", err
		}

		// save expanded to temp file
		if _, err = writer.Write([]byte(fmt.Sprintf("%s\n", srcContent))); err != nil {
			return "", fmt.Errorf("unable to write to temp file: %w", err)
		}
		writer.Flush()
	}
	if err := tmpfile.Close(); err != nil {
		return "", err
	}
	if err := srcFile.Close(); err != nil {
		return "", err
	}
	return tmpfile.Name(), sc.Err()
}
