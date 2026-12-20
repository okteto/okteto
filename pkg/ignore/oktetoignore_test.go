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
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOktetoIgnore(t *testing.T) {
	type exp struct {
		str   string
		files []string
	}
	tt := []struct {
		expected map[string]exp
		name     string
		input    string
	}{
		{
			name: "basic",
			input: `
		.git
		[deploy]
		integration
		[destroy]
		frontend/*
		backend
		[test]
		chart
		[test.frontend]
		backend
		`,
			expected: map[string]exp{
				RootSection:     {str: "\n.git\n", files: []string{".git"}},
				"deploy":        {str: "integration\n", files: []string{"integration"}},
				"destroy":       {str: "frontend/*\nbackend\n", files: []string{"frontend/*", "backend"}},
				"test":          {str: "chart\n", files: []string{"chart"}},
				"test.frontend": {str: "backend\n\n", files: []string{"backend"}},
			},
		},
		{
			name: "leading_trailing_whitespace",
			input: `
		      .git
		      [deploy]
		      integration
		      [destroy]
		      frontend/*
		      backend
		      [test]
		      chart
		      [test.frontend]
		      backend
		`,
			expected: map[string]exp{
				RootSection:     {str: "\n.git\n", files: []string{".git"}},
				"deploy":        {str: "integration\n", files: []string{"integration"}},
				"destroy":       {str: "frontend/*\nbackend\n", files: []string{"frontend/*", "backend"}},
				"test":          {str: "chart\n", files: []string{"chart"}},
				"test.frontend": {str: "backend\n\n", files: []string{"backend"}},
			},
		},
		{
			name: "extra_newlines",
			input: `

      .git

      [deploy]

      integration


      [destroy]


      frontend/*


      backend


      [test]

      chart


      [test.frontend]

      backend



`,
			expected: map[string]exp{
				RootSection:     {str: "\n\n.git\n\n", files: []string{".git"}},
				"deploy":        {str: "\nintegration\n\n\n", files: []string{"integration"}},
				"destroy":       {str: "\n\nfrontend/*\n\n\nbackend\n\n\n", files: []string{"frontend/*", "backend"}},
				"test":          {str: "\nchart\n\n\n", files: []string{"chart"}},
				"test.frontend": {str: "\nbackend\n\n\n\n", files: []string{"backend"}},
			},
		},
		{
			name:     "empty",
			input:    ``,
			expected: map[string]exp{},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {

			ig := newOktetoIgnorerFromReader(strings.NewReader(tc.input))
			require.Len(t, ig.sections, len(tc.expected))
			for expectedKey, expectedVal := range tc.expected {
				assert.Equal(t, expectedVal.str, ig.Get(expectedKey))
				f, err := ig.Rules(expectedKey)
				assert.NoError(t, err)
				assert.ElementsMatch(t, f, expectedVal.files)
			}
		})
	}
}

func TestOktetoIgnoreMultiRules(t *testing.T) {
	input := `
.git
[deploy]
integration
[destroy]
frontend/*
backend
[test]
chart
[test.frontend]
backend
`
	ig := newOktetoIgnorerFromReader(strings.NewReader(input))
	f, err := ig.Rules(RootSection, "test", "test.frontend")
	assert.NoError(t, err)
	assert.ElementsMatch(t, f, []string{".git", "chart", "backend"})

}

func TestOktetoIgnoreRules(t *testing.T) {
	tt := []struct {
		name        string
		input       string
		section     []string
		expected    []string
		expectedErr bool
	}{
		{
			name: "single_section",
			input: `
			.git
			`,
			section:  []string{RootSection},
			expected: []string{".git"},
		},
		{
			name: "multiple_sections",
			input: `
			.git
			[deploy]
			integration
			[destroy]
			frontend/*
			backend
			[test]
			chart
			[test.frontend]
			backend
			`,
			section:  []string{"deploy", "destroy", "test"},
			expected: []string{"integration", "frontend/*", "backend", "chart"},
		},
		{
			name: "nonexistent_section",
			input: `
			.git
			[deploy]
			integration
			[destroy]
			frontend/*
			backend
			[test]
			chart
			[test.frontend]
			backend
			`,
			section:  []string{"nonexistent"},
			expected: nil,
		},
		{
			name: "literal_root_section_header",
			input: `
			.git
			[deploy]
			integration
			[__DEFAULT__]
			node_modules
			`,
			section:  []string{RootSection, "deploy"},
			expected: []string{".git", "node_modules", "integration"},
		},
		{
			name:     "empty_section",
			input:    ``,
			section:  []string{RootSection},
			expected: nil,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			ig := newOktetoIgnorerFromReader(strings.NewReader(tc.input))
			f, err := ig.Rules(tc.section...)
			require.NoError(t, err)
			assert.ElementsMatch(t, f, tc.expected)
		})
	}
}

func TestOktetoIgnorer_IgnorePreservesSectionOrder(t *testing.T) {
	tt := []struct {
		name     string
		input    string
		filePath string
		expected bool
	}{
		{
			name:     "negation_in_later_section_unignores_root_wildcard",
			input:    "*\n[deploy]\n!keep.txt\n",
			filePath: "keep.txt",
			expected: false,
		},
		{
			name:     "root_wildcard_still_ignores_non_negated_file",
			input:    "*\n[deploy]\n!keep.txt\n",
			filePath: "other.txt",
			expected: true,
		},
		{
			name:     "wildcard_in_later_section_overrides_earlier_negation",
			input:    "!keep.txt\n[deploy]\n*\n",
			filePath: "keep.txt",
			expected: true,
		},
		{
			name:     "third_section_reignores_negated_file",
			input:    "*.log\n[deploy]\n!app.log\n[test]\napp.log\n",
			filePath: "app.log",
			expected: true,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			ig := newOktetoIgnorerFromReader(strings.NewReader(tc.input))
			for i := 0; i < 50; i++ {
				ignored, err := ig.Ignore(tc.filePath)
				require.NoError(t, err)
				require.Equal(t, tc.expected, ignored)
			}
		})
	}
}

func TestOktetoIgnorer_IgnoreFallbackOrderWithoutSectionOrder(t *testing.T) {
	ig := &OktetoIgnorer{
		sections: map[string]string{
			RootSection: "*\n",
			"deploy":    "!keep.txt\n",
		},
	}

	for i := 0; i < 50; i++ {
		ignored, err := ig.Ignore("keep.txt")
		require.NoError(t, err)
		require.False(t, ignored)
	}
}

func TestOktetoIgnorer_IgnoreSynchronizesMapAccess(t *testing.T) {
	ig := newOktetoIgnorerFromReader(strings.NewReader("*\n[deploy]\n!keep.txt\n"))

	const (
		readers    = 8
		iterations = 50
	)
	errs := make([]error, readers*iterations)

	var wg sync.WaitGroup
	wg.Add(readers + 1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			ig.mu.Lock()
			ig.sections["extra"] = "tmp\n"
			delete(ig.sections, "extra")
			ig.mu.Unlock()
		}
	}()

	for r := 0; r < readers; r++ {
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				_, errs[idx*iterations+i] = ig.Ignore("keep.txt")
			}
		}(r)
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}
}
