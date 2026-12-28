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

package cmd

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/analytics"
	"github.com/stretchr/testify/require"
)

type fakeFeedbackSender struct {
	err  error
	sent []string
}

func (f *fakeFeedbackSender) SendFeedback(_ context.Context, message string) error {
	f.sent = append(f.sent, message)
	return f.err
}

func TestValidateFeedback(t *testing.T) {
	require.NoError(t, validateFeedback(strings.Repeat("a", analytics.MaxFeedbackBytes)))
	require.ErrorContains(t, validateFeedback(strings.Repeat("a", analytics.MaxFeedbackBytes+1)), "the feedback is too long")
	require.ErrorContains(t, validateFeedback(""), "the feedback is empty")
	require.ErrorContains(t, validateFeedback("it fails \x80"), "the feedback isn't valid text")
}

func TestFeedback_InvalidMessage(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		expected string
	}{
		{name: "without message", args: []string{}, expected: "accepts 1 arg(s), but received 0"},
		{name: "message without quotes", args: []string{"it", "fails"}, expected: "accepts 1 arg(s), but received 2"},
		{name: "blank message", args: []string{"  \n"}, expected: "the feedback is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sender := &fakeFeedbackSender{}
			cmd := Feedback(sender)
			cmd.SetArgs(tt.args)
			require.ErrorContains(t, cmd.Execute(), tt.expected)
			require.Empty(t, sender.sent)
		})
	}
}

func TestSendFeedback(t *testing.T) {
	sender := &fakeFeedbackSender{}

	require.NoError(t, sendFeedback(context.Background(), sender, "hello", "my-token"))
	require.Equal(t, []string{"hello"}, sender.sent)
}

func TestSendFeedback_WithTheToken(t *testing.T) {
	sender := &fakeFeedbackSender{}

	err := sendFeedback(context.Background(), sender, "it fails with my-token", "my-token")
	require.ErrorContains(t, err, "it has your Okteto token")
	require.Empty(t, sender.sent)
}

func TestSendFeedback_Errors(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		expected string
	}{
		{name: "analytics disabled", err: analytics.ErrAnalyticsDisabled, expected: "the analytics are disabled"},
		{name: "network", err: errors.New("connection refused"), expected: "the feedback wasn't sent: connection refused"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := sendFeedback(context.Background(), &fakeFeedbackSender{err: tt.err}, "hello", "")
			require.ErrorContains(t, err, tt.expected)
		})
	}
}
