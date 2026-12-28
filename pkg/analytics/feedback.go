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

package analytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/okteto/okteto/pkg/okteto"
)

const (
	// MaxFeedbackBytes is the longest feedback message. Mixpanel stores up to 8KB in a list property.
	MaxFeedbackBytes = 4000

	// maxStringPropertyBytes is where Mixpanel truncates a string property.
	maxStringPropertyBytes = 255

	feedbackEndpoint = mixpanelURL + "/track?ip=0&verbose=1"
)

// ErrAnalyticsDisabled is returned when the user, or the Admin of the instance, disabled the analytics.
var ErrAnalyticsDisabled = errors.New("analytics are disabled")

// feedbackSender sends the feedback to Mixpanel. Unlike the events, it's sent
// before the command ends and it reports the errors: the user has to know if
// it arrived. It's a POST because the Mixpanel client puts the event in the URL,
// and the URLs end in the logs of the proxies.
type feedbackSender struct {
	client   *http.Client
	endpoint string
}

func newFeedbackSender() *feedbackSender {
	return &feedbackSender{
		client:   newMixpanelHTTPClient(),
		endpoint: feedbackEndpoint,
	}
}

// SendFeedback sends what a user, or a coding agent with their approval, tells to Okteto.
// It adds the common product properties, and returns an error if the message didn't arrive.
func (a *Tracker) SendFeedback(ctx context.Context, message string) error {
	if !analyticsEnabled() {
		return ErrAnalyticsDisabled
	}
	props := commonProductEventProperties()
	props["message"] = splitByBytes(message, maxStringPropertyBytes)
	props["token"] = mixpanelToken
	props["distinct_id"] = okteto.GetContext().UserID
	return a.feedback.send(ctx, props)
}

func (s *feedbackSender) send(ctx context.Context, props map[string]any) error {
	data, err := json.Marshal([]map[string]any{{"event": productFeedbackEvent, "properties": props}})
	if err != nil {
		return err
	}
	form := url.Values{"data": {string(data)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	var result struct {
		Error  string `json:"error"`
		Status int    `json:"status"`
	}
	if err := json.Unmarshal(body, &result); err != nil || resp.StatusCode != http.StatusOK || result.Status != 1 {
		return fmt.Errorf("unexpected response from the server: status %d %s", resp.StatusCode, result.Error)
	}
	return nil
}

// splitByBytes splits s in parts of size bytes at most, without breaking a character.
// Joining the parts gives s again.
func splitByBytes(s string, size int) []string {
	var parts []string
	for len(s) > size {
		end := size
		for end > size-utf8.UTFMax && !utf8.RuneStart(s[end]) {
			end--
		}
		parts = append(parts, s[:end])
		s = s[end:]
	}
	return append(parts, s)
}
