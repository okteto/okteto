// Copyright 2025 The Okteto Authors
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
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/okteto/okteto/pkg/config"
	"github.com/okteto/okteto/pkg/constants"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/registry"
)

const (
	tmpFilePrefix = "buildkit-"
)

var mountFlag = []byte("--mount=")

type opener interface {
	Open(file string) (io.ReadWriteCloser, error)
}

type fileOpener struct{}

func (fileOpener) Open(file string) (io.ReadWriteCloser, error) {
	return os.OpenFile(file, os.O_RDWR, 0644)
}

type tmpFileCreator interface {
	Create(dir string) (string, error)
}
type osTmpFileCreator struct{}

func (osTmpFileCreator) Create(dir string) (string, error) {
	file, err := os.CreateTemp(dir, tmpFilePrefix)
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	return file.Name(), nil
}

type DockerfileTranslator struct {
	opener         opener
	tmpFileCreator tmpFileCreator
	tmpFolder      string
	tmpFileName    string
	// fileTranslators rewrite the whole Dockerfile, after the line translators run
	fileTranslators []fileTranslator
	translators     []translator
}

func newDockerfileTranslator(okCtx OktetoContextInterface, repoURL, dockerfilePath, target string, buildArgs []string) (*DockerfileTranslator, error) {
	dockerfileTmpFolder := filepath.Join(config.GetOktetoHome(), ".dockerfile")
	if err := os.MkdirAll(dockerfileTmpFolder, 0700); err != nil {
		return nil, fmt.Errorf("failed to create %s: %w", dockerfileTmpFolder, err)
	}

	return &DockerfileTranslator{
		opener:         fileOpener{},
		tmpFileCreator: osTmpFileCreator{},
		tmpFolder:      dockerfileTmpFolder,
		fileTranslators: []fileTranslator{
			newCacheMountTranslator(repoURL, dockerfilePath, target, buildArgs),
			registryRefTranslator{registries: newOktetoRegistries(okCtx)},
		},
		translators: []translator{
			newRegistryTranslator(okCtx),
		},
	}, nil
}

func (dt *DockerfileTranslator) translate(filename string) error {
	readerFile, err := dt.opener.Open(filename)
	if err != nil {
		return err
	}
	defer readerFile.Close()

	// The line translators run first: the registry one replaces the first "okteto.dev" of a line,
	// which could be inside a registry that a file translator already wrote
	var dockerfile bytes.Buffer
	scanner := bufio.NewScanner(readerFile)
	for scanner.Scan() {
		line := scanner.Text()
		for _, translator := range dt.translators {
			line = translator.translate(line)
		}
		fmt.Fprintln(&dockerfile, line)
	}
	if err := scanner.Err(); err != nil {
		return err
	}

	result := dockerfile.Bytes()
	for _, ft := range dt.fileTranslators {
		result = ft.translate(result)
	}

	dt.tmpFileName, err = dt.tmpFileCreator.Create(dt.tmpFolder)
	if err != nil {
		return err
	}

	writerFile, err := dt.opener.Open(dt.tmpFileName)
	if err != nil {
		return err
	}
	defer writerFile.Close()

	if _, err := writerFile.Write(result); err != nil {
		return fmt.Errorf("failed to write dockerfile: %w", err)
	}
	return nil
}

type fileTranslator interface {
	translate(dockerfile []byte) []byte
}

type translator interface {
	translate(line string) string
}

type registryTranslator struct {
	replacer        registry.Replacer
	userNs          string
	globalNamespace string
}

func newRegistryTranslator(okCtx OktetoContextInterface) registryTranslator {
	globalNamespace := constants.DefaultGlobalNamespace
	ctxGlobalNamespace := okCtx.GetGlobalNamespace()
	if ctxGlobalNamespace != "" {
		globalNamespace = ctxGlobalNamespace
	}

	return registryTranslator{
		replacer:        registry.NewRegistryReplacer(GetRegistryConfigFromOktetoConfig(okCtx)),
		userNs:          okCtx.GetNamespace(),
		globalNamespace: globalNamespace,
	}
}

func (rt registryTranslator) translate(line string) string {
	if strings.Contains(line, constants.DevRegistry) {
		result := rt.replacer.Replace(line, constants.DevRegistry, rt.userNs)
		return result
	}

	if strings.Contains(line, constants.GlobalRegistry) {
		result := rt.replacer.Replace(line, constants.GlobalRegistry, rt.globalNamespace)
		return result
	}
	return line
}

type cacheMountTranslator struct {
	repo           string
	dockerfilePath string
	buildTarget    string
	buildArgs      map[string]string
	hash           func(repositoryURL, dockerfilePath, buildTarget, cacheTarget string) string
}

func newCacheMountTranslator(repo, dockerfilePath, target string, buildArgs []string) cacheMountTranslator {
	args := map[string]string{}
	for _, arg := range buildArgs {
		if key, value, ok := strings.Cut(arg, "="); ok {
			args[key] = value
		}
	}

	return cacheMountTranslator{
		repo:           repo,
		dockerfilePath: dockerfilePath,
		buildTarget:    target,
		buildArgs:      args,
		hash:           generateProjectHash,
	}
}

func generateProjectHash(repositoryURL, dockerfilePath, buildTarget, cacheTarget string) string {
	// Create input string for hashing
	input := fmt.Sprintf("build-%s-%s-%s-%s", repositoryURL, dockerfilePath, buildTarget, cacheTarget)

	// Generate SHA256 hash
	hasher := sha256.New()
	hasher.Write([]byte(input))
	hash := hasher.Sum(nil)

	// Return first 12 characters of hex hash for readability
	return hex.EncodeToString(hash)[:12]
}

// translate adds an id to every cache mount without one, and sharing=private to every cache
// mount that sets no sharing, so steps that run at the same time don't write to the same cache
// at once. BuildKit's parser finds the mounts, and the options are inserted in the original
// text, so the rest of the Dockerfile stays as written.
func (cmt cacheMountTranslator) translate(dockerfile []byte) []byte {
	parsed, err := parser.Parse(bytes.NewReader(dockerfile))
	if err != nil {
		oktetoLog.Infof("cache mounts stay as written: failed to parse the Dockerfile: %s", err)
		return dockerfile
	}

	lines := bytes.SplitAfter(dockerfile, []byte("\n"))
	stages := newStageResolver(cmt.buildArgs, parsed.EscapeToken)
	for _, node := range parsed.AST.Children {
		mounts, err := stages.mounts(node)
		if err != nil {
			oktetoLog.Infof("cache mounts in line %d stay as written: %s", node.StartLine, err)
			continue
		}

		options := make([]string, len(mounts))
		for i, m := range mounts {
			if m.Type != instructions.MountTypeCache {
				continue
			}
			if m.CacheID == "" {
				options[i] = fmt.Sprintf("id=%s,", cmt.hash(cmt.repo, cmt.dockerfilePath, cmt.buildTarget, m.Target))
			}
			if m.CacheSharing == "" {
				options[i] = fmt.Sprintf("%ssharing=%s,", options[i], instructions.MountSharingPrivate)
			}
		}
		if !slices.ContainsFunc(options, func(o string) bool { return o != "" }) {
			continue
		}
		if !insertMountOptions(lines[node.StartLine-1:node.EndLine], options) {
			oktetoLog.Infof("cache mounts in line %d stay as written: their --mount flags are not where the parser found them", node.StartLine)
		}
	}
	return bytes.Join(lines, nil)
}

// insertMountOptions inserts options[i] after the i-th "--mount=" of the instruction's lines,
// for every non-empty options[i]. Flags come before the command and its heredocs, so the first
// "--mount=" found are the flags. Comment lines inside the instruction are skipped, as the
// parser does. It changes nothing and returns false if it finds fewer flags than options.
func insertMountOptions(lines [][]byte, options []string) bool {
	type position struct{ line, col int }
	flags := make([]position, 0, len(options))
	for i := 0; i < len(lines) && len(flags) < len(options); i++ {
		if i > 0 && isCommentLine(lines[i]) {
			continue
		}
		col := 0
		for len(flags) < len(options) {
			found := bytes.Index(lines[i][col:], mountFlag)
			if found < 0 {
				break
			}
			col += found + len(mountFlag)
			flags = append(flags, position{line: i, col: col})
		}
	}
	if len(flags) < len(options) {
		return false
	}

	// From the last flag back, so the positions of earlier flags on the same line stay valid
	for i := len(options) - 1; i >= 0; i-- {
		if options[i] == "" {
			continue
		}
		p := flags[i]
		line := lines[p.line]
		lines[p.line] = slices.Concat(line[:p.col], []byte(options[i]), line[p.col:])
	}
	return true
}

func isCommentLine(line []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeftFunc(line, unicode.IsSpace), []byte("#"))
}
