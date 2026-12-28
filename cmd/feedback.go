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
	"fmt"
	"strings"
	"unicode/utf8"

	contextCMD "github.com/okteto/okteto/cmd/context"
	"github.com/okteto/okteto/cmd/utils"
	"github.com/okteto/okteto/pkg/analytics"
	oktetoErrors "github.com/okteto/okteto/pkg/errors"
	oktetoLog "github.com/okteto/okteto/pkg/log"
	"github.com/okteto/okteto/pkg/okteto"
	"github.com/spf13/cobra"
)

const feedbackIssuesURL = "https://github.com/okteto/okteto/issues"

type feedbackSender interface {
	SendFeedback(ctx context.Context, message string) error
}

// Feedback sends feedback about Okteto
func Feedback(sender feedbackSender) *cobra.Command {
	return &cobra.Command{
		Use:   "feedback <message>",
		Short: "Send feedback about Okteto",
		Long: `Send feedback about Okteto.

Don't include tokens, secrets, or customer data.

This is not a support channel. To get help, contact the support of Okteto.
`,
		Example: `  okteto feedback "okteto test doesn't say which test failed"`,
		Args:    utils.ExactArgsAccepted(1, "https://okteto.com/docs/reference/okteto-cli/#feedback"),
		RunE: func(cmd *cobra.Command, args []string) error {
			message := strings.TrimSpace(args[0])
			if err := validateFeedback(message); err != nil {
				return err
			}

			ctx := context.Background()
			if err := contextCMD.NewContextCommand().Run(ctx, &contextCMD.Options{}); err != nil {
				return err
			}
			if !okteto.IsOkteto() {
				return oktetoErrors.ErrContextIsNotOktetoCluster
			}

			return sendFeedback(ctx, sender, message, okteto.GetContext().Token)
		},
	}
}

func validateFeedback(message string) error {
	if message == "" {
		return errors.New("the feedback is empty")
	}
	if !utf8.ValidString(message) {
		return errors.New("the feedback isn't valid text: it must be UTF-8")
	}
	if len(message) > analytics.MaxFeedbackBytes {
		return oktetoErrors.UserError{
			E:    fmt.Errorf("the feedback is too long: %d bytes, and the maximum is %d", len(message), analytics.MaxFeedbackBytes),
			Hint: "Make it shorter: what you did, what happened, and what you expected",
		}
	}
	return nil
}

func sendFeedback(ctx context.Context, sender feedbackSender, message, token string) error {
	if token != "" && strings.Contains(message, token) {
		return oktetoErrors.UserError{
			E:    errors.New("the feedback wasn't sent: it has your Okteto token"),
			Hint: "Remove the token, and send it again",
		}
	}

	err := sender.SendFeedback(ctx, message)
	if errors.Is(err, analytics.ErrAnalyticsDisabled) {
		return oktetoErrors.UserError{
			E:    errors.New("the feedback wasn't sent: the analytics are disabled, by you or by the Admin of your Okteto instance"),
			Hint: fmt.Sprintf("You can open an issue instead. It's public, so don't include private data: %s", feedbackIssuesURL),
		}
	}
	if err != nil {
		return fmt.Errorf("the feedback wasn't sent: %w", err)
	}
	oktetoLog.Success("Feedback sent to Okteto. Thank you!")
	return nil
}
