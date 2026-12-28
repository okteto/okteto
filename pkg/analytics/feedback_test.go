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
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/okteto/okteto/pkg/okteto"
	"github.com/stretchr/testify/require"
)

type feedbackRequest struct {
	method string
	query  string
	data   string
}

// newFeedbackServer returns a Tracker that sends the feedback to a local server,
// which answers with status and body, and the requests that the server received.
func newFeedbackServer(t *testing.T, status int, body string) (*Tracker, *[]feedbackRequest) {
	t.Helper()
	requests := &[]feedbackRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests = append(*requests, feedbackRequest{method: r.Method, query: r.URL.RawQuery, data: r.PostFormValue("data")})
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return &Tracker{feedback: &feedbackSender{client: server.Client(), endpoint: server.URL + "/track?verbose=1"}}, requests
}

func TestSendFeedback(t *testing.T) {
	setupAnalyticsContext(t, true)
	at, requests := newFeedbackServer(t, http.StatusOK, `{"error":null,"status":1}`)
	message := strings.Repeat("The añadir step of `okteto test` + 100% & failed. ", 20)

	err := at.SendFeedback(context.Background(), message)
	require.NoError(t, err)

	require.Len(t, *requests, 1)
	request := (*requests)[0]
	require.Equal(t, http.MethodPost, request.method)
	require.Equal(t, "verbose=1", request.query)

	var events []struct {
		Event      string `json:"event"`
		Properties struct {
			Token        string   `json:"token"`
			DistinctID   string   `json:"distinct_id"`
			CustomerName string   `json:"customerName"`
			Message      []string `json:"message"`
		} `json:"properties"`
	}
	require.NoError(t, json.Unmarshal([]byte(request.data), &events))
	require.Len(t, events, 1)
	require.Equal(t, "feedback", events[0].Event)
	require.Equal(t, mixpanelToken, events[0].Properties.Token)
	require.Equal(t, "user-123", events[0].Properties.DistinctID)
	require.Equal(t, "ACME Corp", events[0].Properties.CustomerName)
	require.Equal(t, message, strings.Join(events[0].Properties.Message, ""))
}

func TestSendFeedback_ReportsErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{name: "rejected", status: http.StatusOK, body: `{"error":"token, missing or empty","status":0}`},
		{name: "server error", status: http.StatusBadGateway, body: `{"status":1}`},
		{name: "answer of a proxy", status: http.StatusOK, body: `<html>blocked</html>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupAnalyticsContext(t, true)
			at, _ := newFeedbackServer(t, tt.status, tt.body)
			require.Error(t, at.SendFeedback(context.Background(), "hello"))
		})
	}
}

func TestSendFeedback_AnalyticsDisabledByUser(t *testing.T) {
	setupAnalyticsContext(t, false)
	at, requests := newFeedbackServer(t, http.StatusOK, `{"status":1}`)

	err := at.SendFeedback(context.Background(), "hello")
	require.ErrorIs(t, err, ErrAnalyticsDisabled)
	require.Empty(t, *requests)
}

func TestSendFeedback_AnalyticsDisabledByAdmin(t *testing.T) {
	setupAnalyticsContext(t, true)
	okteto.GetContext().Analytics = false
	at, requests := newFeedbackServer(t, http.StatusOK, `{"status":1}`)

	err := at.SendFeedback(context.Background(), "hello")
	require.ErrorIs(t, err, ErrAnalyticsDisabled)
	require.Empty(t, *requests)
}

func TestSplitByBytes(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		expected []string
	}{
		{name: "short", text: "abc", expected: []string{"abc"}},
		{name: "exact", text: "abcd", expected: []string{"abcd"}},
		{name: "long", text: "abcdefghi", expected: []string{"abcd", "efgh", "i"}},
		{name: "character in the limit", text: "abcñdef", expected: []string{"abc", "ñde", "f"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, splitByBytes(tt.text, 4))
		})
	}
}

func TestSplitByBytes_InvalidUTF8(t *testing.T) {
	message := strings.Repeat("\x80", 300)

	require.Equal(t, message, strings.Join(splitByBytes(message, 255), ""))
}
