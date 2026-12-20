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

package ignore

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

const RootSection = "__DEFAULT__"

type OktetoIgnorer struct {
	sections     map[string]string
	sectionOrder []string
	mu           sync.RWMutex
}

func (i *OktetoIgnorer) Get(section string) (data string) {
	i.mu.RLock()
	data = i.sections[section]
	i.mu.RUnlock()
	return
}

// Ignore matches all the sections of the okteto file against the given file path
func (i *OktetoIgnorer) Ignore(filePath string) (bool, error) {
	i.mu.RLock()
	var allSections []string
	if len(i.sectionOrder) > 0 {
		allSections = make([]string, len(i.sectionOrder))
		copy(allSections, i.sectionOrder)
	} else {
		allSections = make([]string, 0, len(i.sections))
		for section := range i.sections {
			allSections = append(allSections, section)
		}
		sort.Slice(allSections, func(a, b int) bool {
			if allSections[a] == RootSection {
				return true
			}
			if allSections[b] == RootSection {
				return false
			}
			return allSections[a] < allSections[b]
		})
	}
	i.mu.RUnlock()
	rules, err := i.Rules(allSections...)
	if err != nil {
		return false, err
	}
	return patternmatcher.Matches(filePath, rules)
}

func (i *OktetoIgnorer) Rules(sections ...string) ([]string, error) {
	var rules []string
	for _, section := range sections {
		data := i.Get(section)
		r := strings.NewReader(data)
		slice, err := ignorefile.ReadAll(r)
		if err != nil {
			return nil, err
		}
		rules = append(rules, slice...)
	}
	return rules, nil
}

// NewOktetoIgnorer creates a new OktetoIgnorer from the given file. If the file
// does not exist or if there's an error reading the file the ignorer will be
// empty, meaning that no files will be ignored.
func NewOktetoIgnorer(ignorefile string) *OktetoIgnorer {
	f, err := os.Open(ignorefile)
	if err != nil {
		return &OktetoIgnorer{sections: map[string]string{}}
	}
	defer f.Close()
	return newOktetoIgnorerFromReader(f)
}

func newOktetoIgnorerFromReader(r io.Reader) *OktetoIgnorer {
	sections, sectionOrder := sectionsFromReader(r)
	return &OktetoIgnorer{
		sections:     sections,
		sectionOrder: sectionOrder,
	}
}

func sectionsFromReader(r io.Reader) (map[string]string, []string) {
	sections := make(map[string]string)
	var sectionOrder []string

	current := RootSection
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		ok, key := isSectionHeader(line)
		if ok {
			current = key
		} else {
			if _, exists := sections[current]; !exists {
				sectionOrder = append(sectionOrder, current)
			}
			sections[current] += fmt.Sprintln(line)
		}
	}
	return sections, sectionOrder
}

var sectionHeaderRegex = regexp.MustCompile(`^\[(?P<key>.*)\]$`)

const matchThreshold = 2

func isSectionHeader(line string) (bool, string) {
	matches := sectionHeaderRegex.FindStringSubmatch(line)
	if len(matches) < matchThreshold {
		return false, ""
	}
	return true, matches[1]
}
