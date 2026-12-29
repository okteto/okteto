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
	"bytes"
	"encoding/csv"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/command"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
	"github.com/okteto/okteto/pkg/constants"
	oktetoLog "github.com/okteto/okteto/pkg/log"
)

// oktetoRegistry is okteto.dev or okteto.global, and the registry and namespace it stands for
type oktetoRegistry struct {
	name     string
	expanded string
}

type oktetoRegistries []oktetoRegistry

func newOktetoRegistries(okCtx OktetoContextInterface) oktetoRegistries {
	globalNamespace := constants.DefaultGlobalNamespace
	if ns := okCtx.GetGlobalNamespace(); ns != "" {
		globalNamespace = ns
	}
	return oktetoRegistries{
		{name: constants.DevRegistry, expanded: fmt.Sprintf("%s/%s", okCtx.GetRegistryURL(), okCtx.GetNamespace())},
		{name: constants.GlobalRegistry, expanded: fmt.Sprintf("%s/%s", okCtx.GetRegistryURL(), globalNamespace)},
	}
}

// find returns the registry image starts with: image is its name alone, or its name and a "/"
func (rs oktetoRegistries) find(image string) (oktetoRegistry, bool) {
	for _, r := range rs {
		if image == r.name || strings.HasPrefix(image, fmt.Sprintf("%s/", r.name)) {
			return r, true
		}
	}
	return oktetoRegistry{}, false
}

// expandBuildArgs expands the registry at the start of each build arg value, as in ARG defaults
func (rs oktetoRegistries) expandBuildArgs(buildArgs []string) []string {
	expanded := slices.Clone(buildArgs)
	for i, arg := range expanded {
		key, value, _ := strings.Cut(arg, "=")
		if r, ok := rs.find(value); ok {
			expanded[i] = fmt.Sprintf("%s=%s%s", key, r.expanded, strings.TrimPrefix(value, r.name))
		}
	}
	return expanded
}

// registryRefTranslator expands okteto.dev and okteto.global in the image references the line
// translator misses, because no space comes before them: COPY --from=, the from= of a RUN
// --mount, ARG defaults, and a FROM with quotes or a default value. BuildKit's parser finds
// them, and only the registry name is replaced in the original text, so the rest of the
// Dockerfile stays as written.
type registryRefTranslator struct {
	registries oktetoRegistries
}

// imageRef is an image reference that starts with an Okteto registry
type imageRef struct {
	// key matches the text right before the reference, such as "--from=" or "BASE="
	key      string
	registry oktetoRegistry
}

func (rt registryRefTranslator) translate(dockerfile []byte) []byte {
	parsed, err := parser.Parse(bytes.NewReader(dockerfile))
	if err != nil {
		oktetoLog.Infof("image references keep their registry: failed to parse the Dockerfile: %s", err)
		return dockerfile
	}

	lines := bytes.SplitAfter(dockerfile, []byte("\n"))
	finder := imageRefFinder{
		registries: rt.registries,
		lex:        shell.NewLex(parsed.EscapeToken),
	}
	for _, node := range parsed.AST.Children {
		refs, err := finder.find(node)
		if err != nil {
			oktetoLog.Infof("image references in line %d keep their registry: %s", node.StartLine, err)
			continue
		}
		if len(refs) == 0 {
			continue
		}
		if !replaceImageRefs(lines[node.StartLine-1:node.EndLine], refs) {
			oktetoLog.Infof("image references in line %d keep their registry: they are not where the parser found them", node.StartLine)
		}
	}
	return bytes.Join(lines, nil)
}

type imageRefFinder struct {
	registries oktetoRegistries
	lex        *shell.Lex
}

// find returns the image references of the instruction in node that start with an Okteto
// registry, in the order they are written. It reads the words and flags the parser has already
// split, so a flag this BuildKit version doesn't know, from a newer "# syntax=" frontend,
// doesn't hide the references next to it.
func (f imageRefFinder) find(node *parser.Node) ([]imageRef, error) {
	var refs []imageRef
	add := func(key, image string) {
		if r, ok := f.registries.find(image); ok {
			refs = append(refs, imageRef{key: key, registry: r})
		}
	}
	switch strings.ToLower(node.Value) {
	case command.From:
		if node.Next != nil {
			add(`(?:^|\s)`, f.expand(node.Next.Value))
		}
	case command.Copy:
		for _, flag := range node.Flags {
			if image, ok := strings.CutPrefix(flag, "--from="); ok {
				add("--from=", image)
			}
		}
	case command.Run:
		for _, flag := range node.Flags {
			options, ok := strings.CutPrefix(flag, "--mount=")
			if !ok {
				continue
			}
			fields, err := csv.NewReader(strings.NewReader(options)).Read()
			if err != nil {
				return nil, err
			}
			for _, field := range fields {
				if key, image, _ := strings.Cut(field, "="); strings.EqualFold(key, "from") {
					add("(?i:from)=", image)
				}
			}
		}
	case command.Arg:
		for word := node.Next; word != nil; word = word.Next {
			key, value, _ := strings.Cut(word.Value, "=")
			add(regexp.QuoteMeta(fmt.Sprintf("%s=", key)), f.expand(value))
		}
	case command.Onbuild:
		// The trigger runs in another build, which doesn't expand okteto.dev in it
		if node.Next != nil && len(node.Next.Children) > 0 {
			return f.find(node.Next.Children[0])
		}
	}
	return refs, nil
}

// expand unquotes word and resolves its default values, such as ${BASE:-okteto.dev/base:1}. It
// returns "" for a word BuildKit can't read. The error is not logged because it has the word's
// text, which can be sensitive in an ARG, and BuildKit reports it in the build.
func (f imageRefFinder) expand(word string) string {
	value, _, err := f.lex.ProcessWord(word, envVars{})
	if err != nil {
		return ""
	}
	return value
}

// replaceImageRefs replaces the registry name of each reference in the instruction's lines. Each
// reference is found after the previous one, as its key, any quotes or "${VAR:-" and the registry name.
// Flags and ARG pairs come before the command and its heredocs, so the first matches are the
// references the parser found. Comment lines inside the instruction are skipped, as the parser
// does. It changes nothing and returns false if it doesn't find every reference.
func replaceImageRefs(lines [][]byte, refs []imageRef) bool {
	type span struct{ line, start, end int }
	spans := make([]span, 0, len(refs))
	line, col := 0, 0
	for _, ref := range refs {
		// The registry name is the first group, and the text after it can't be part of a host name
		pattern := regexp.MustCompile(fmt.Sprintf(`%s(?:["']|\$\{\w+:?-)*(%s)(?:[^\w.:-]|$)`, ref.key, regexp.QuoteMeta(ref.registry.name)))
		found := false
		for ; line < len(lines); line, col = line+1, 0 {
			if line > 0 && isCommentLine(lines[line]) {
				continue
			}
			if m := pattern.FindSubmatchIndex(lines[line][col:]); m != nil {
				spans = append(spans, span{line: line, start: col + m[2], end: col + m[3]})
				col += m[3]
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}

	// From the last reference back, so the positions of earlier ones on the same line stay valid
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		l := lines[s.line]
		lines[s.line] = slices.Concat(l[:s.start], []byte(refs[i].registry.expanded), l[s.end:])
	}
	return true
}
