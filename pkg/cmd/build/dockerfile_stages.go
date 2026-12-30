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
	"encoding/csv"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/moby/buildkit/frontend/dockerfile/command"
	"github.com/moby/buildkit/frontend/dockerfile/instructions"
	"github.com/moby/buildkit/frontend/dockerfile/linter"
	"github.com/moby/buildkit/frontend/dockerfile/parser"
	"github.com/moby/buildkit/frontend/dockerfile/shell"
)

const scratchImage = "scratch"

// stageResolver follows a Dockerfile instruction by instruction, the way BuildKit does,
// to know the ARG and ENV values and the WORKDIR each RUN sees. What comes from a base
// image, such as its ENV or WORKDIR, is unknown to the CLI.
type stageResolver struct {
	lex *shell.Lex
	// lint is never used to report anything, but BuildKit needs one to read "# check=" comments
	lint      *linter.Linter
	buildArgs map[string]string
	metaArgs  envVars
	stages    map[string]*stageState
	// stage is the current stage, nil before the first FROM
	stage *stageState
}

type stageState struct {
	env envVars
	// workdir is the absolute WORKDIR, or "" when it depends on a base image
	workdir string
}

// envVars holds the variables the CLI knows. It is the shell.EnvGetter used to expand words.
type envVars map[string]string

func (e envVars) Get(key string) (string, bool) {
	v, ok := e[key]
	return v, ok
}

func (e envVars) Keys() []string {
	return slices.Collect(maps.Keys(e))
}

func newStageResolver(buildArgs map[string]string, escapeToken rune) *stageResolver {
	lex := shell.NewLex(escapeToken)
	// Variables the CLI doesn't know keep their text instead of expanding to ""
	lex.SkipUnsetEnv = true
	return &stageResolver{
		lex:       lex,
		lint:      linter.New(&linter.Config{}),
		buildArgs: buildArgs,
		metaArgs:  envVars{},
		stages:    map[string]*stageState{},
	}
}

// mounts updates the state with the instruction in node and returns the --mount flags of a RUN
// or an ONBUILD RUN, in order, with the target of each cache mount resolved as far as the CLI can.
func (r *stageResolver) mounts(node *parser.Node) ([]*instructions.Mount, error) {
	if strings.EqualFold(node.Value, command.Run) {
		// The flags are enough to find the mounts. A RUN with a flag this BuildKit version doesn't
		// know, from a newer "# syntax=" frontend, still gets its ids.
		return r.runMounts(node.Flags, r.stage)
	}
	inst, err := instructions.ParseInstructionWithLinter(node, r.lint)
	if err != nil {
		if strings.EqualFold(node.Value, command.From) {
			// A FROM the CLI can't read, such as one with a flag of the labs frontend, still
			// starts a stage: its cache mounts keep getting ids, with the targets as written.
			r.stage = &stageState{env: envVars{}}
		}
		return nil, err
	}
	switch c := inst.(type) {
	case *instructions.Stage:
		r.from(c)
	case *instructions.ArgCommand:
		r.arg(c)
	case *instructions.EnvCommand:
		r.env(c)
	case *instructions.WorkdirCommand:
		r.workdir(c)
	case *instructions.OnbuildCommand:
		return r.onbuildMounts(node)
	}
	return nil, nil
}

// expand replaces the variables in word that env knows. ok is false when some are unknown.
func (r *stageResolver) expand(word string, env envVars) (string, bool) {
	result, err := r.lex.ProcessWordWithMatches(word, env)
	if err != nil {
		return word, false
	}
	return result.Result, len(result.Unmatched) == 0
}

// set stores the expanded word in env, or forgets key when the word has unknown variables
func (r *stageResolver) set(env envVars, key, word string) {
	if value, ok := r.expand(word, env); ok {
		env[key] = value
		return
	}
	delete(env, key)
}

func (r *stageResolver) from(stage *instructions.Stage) {
	base, _ := r.expand(stage.BaseName, r.metaArgs)
	state := &stageState{env: envVars{}}
	if parent, ok := r.stages[strings.ToLower(base)]; ok {
		state = &stageState{env: maps.Clone(parent.env), workdir: parent.workdir}
	} else if base == scratchImage {
		state.workdir = "/"
	}
	if stage.Name != "" {
		r.stages[stage.Name] = state
	}
	r.stage = state
}

// arg follows BuildKit's precedence: the build arg, then the default, then the global ARG
func (r *stageResolver) arg(c *instructions.ArgCommand) {
	env := r.metaArgs
	if r.stage != nil {
		env = r.stage.env
	}
	for _, arg := range c.Args {
		if value, ok := r.buildArgs[arg.Key]; ok {
			env[arg.Key] = value
			continue
		}
		if arg.Value != nil {
			r.set(env, arg.Key, *arg.Value)
			continue
		}
		if value, ok := r.metaArgs[arg.Key]; ok && r.stage != nil {
			env[arg.Key] = value
		}
	}
}

func (r *stageResolver) env(c *instructions.EnvCommand) {
	if r.stage == nil {
		return
	}
	// Every value is expanded with the variables from before this ENV, as BuildKit does
	before := maps.Clone(r.stage.env)
	for _, kv := range c.Env {
		if value, ok := r.expand(kv.Value, before); ok {
			r.stage.env[kv.Key] = value
			continue
		}
		delete(r.stage.env, kv.Key)
	}
}

func (r *stageResolver) workdir(c *instructions.WorkdirCommand) {
	if r.stage == nil {
		return
	}
	dir, ok := r.expand(c.Path, r.stage.env)
	switch {
	case !ok:
		r.stage.workdir = ""
	case path.IsAbs(dir):
		r.stage.workdir = path.Clean(dir)
	case r.stage.workdir != "":
		r.stage.workdir = path.Join(r.stage.workdir, dir)
	}
}

// runMounts reads the --mount flags of a RUN, in order. It reads only the options the cache id
// and sharing need, as BuildKit reads them: one the CLI can't resolve, such as a uid from the
// base image's ENV, must not cost the mount its id.
func (r *stageResolver) runMounts(flags []string, state *stageState) ([]*instructions.Mount, error) {
	if state == nil {
		return nil, nil
	}
	var mounts []*instructions.Mount
	for _, flag := range flags {
		options, ok := strings.CutPrefix(flag, "--mount=")
		if !ok {
			continue
		}
		fields, err := csv.NewReader(strings.NewReader(options)).Read()
		if err != nil {
			return nil, err
		}
		m := &instructions.Mount{Type: instructions.MountTypeBind}
		for _, field := range fields {
			key, value, _ := strings.Cut(field, "=")
			value, _ = r.expand(value, state.env)
			switch strings.ToLower(key) {
			case "type":
				m.Type = instructions.MountType(strings.ToLower(value))
			case "id":
				m.CacheID = value
			case "sharing":
				m.CacheSharing = instructions.ShareMode(value)
			case "target", "dst", "destination":
				m.Target = value
			}
		}
		if m.Type == instructions.MountTypeCache {
			m.Target = state.folder(m.Target)
		}
		mounts = append(mounts, m)
	}
	return mounts, nil
}

// onbuildMounts reads the mounts of an ONBUILD RUN. The trigger runs in another build, whose
// variables and WORKDIR the CLI doesn't know, so its targets keep their text.
func (r *stageResolver) onbuildMounts(node *parser.Node) ([]*instructions.Mount, error) {
	if node.Next == nil || len(node.Next.Children) == 0 {
		return nil, nil
	}
	trigger := node.Next.Children[0]
	if !strings.EqualFold(trigger.Value, command.Run) {
		return nil, nil
	}
	return r.runMounts(trigger.Flags, &stageState{env: envVars{}})
}

// folder resolves a relative cache target against the stage's WORKDIR. A target with a
// variable the CLI can't resolve keeps its text: the variable may hold an absolute path.
func (s *stageState) folder(target string) string {
	if target == "" || path.IsAbs(target) || s.workdir == "" || strings.Contains(target, "$") {
		return target
	}
	return path.Join(s.workdir, target)
}
