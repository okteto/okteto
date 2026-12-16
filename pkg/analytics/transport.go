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
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	oktetoLog "github.com/okteto/okteto/pkg/log"
)

// errSkippedAfterTimeout is returned for the analytics requests skipped after one timed out.
var errSkippedAfterTimeout = errors.New("skipped: an analytics request timed out recently")

// analyticsTransport sends the analytics requests. Once one times out, the
// requests of the next skipWindow fail at once and the connections still being
// opened give up, so an endpoint or proxy that doesn't answer costs a command one
// timeout instead of one per event. Long commands, such as okteto up, try again
// for the events they send after the window.
type analyticsTransport struct {
	next       http.RoundTripper
	dialer     func(ctx context.Context, network, addr string) (net.Conn, error)
	now        func() time.Time
	skipWindow time.Duration

	mu        sync.Mutex
	skipUntil time.Time
	// dials is canceled when a request times out, which stops the dials in flight.
	dials       context.Context
	cancelDials context.CancelFunc
}

// newAnalyticsTransport returns an analyticsTransport that honors HTTPS_PROXY / NO_PROXY
// and gives up opening a connection, to the endpoint or to its proxy, after connectTimeout.
func newAnalyticsTransport(connectTimeout, skipWindow time.Duration) *analyticsTransport {
	t := &analyticsTransport{
		dialer:     (&net.Dialer{Timeout: connectTimeout}).DialContext,
		now:        time.Now,
		skipWindow: skipWindow,
	}
	t.dials, t.cancelDials = context.WithCancel(context.Background())
	t.next = &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         t.dial,
		TLSHandshakeTimeout: 5 * time.Second,
	}
	return t
}

// RoundTrip sends req, or fails at once while requests are skipped.
func (t *analyticsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.skipping() {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, errSkippedAfterTimeout
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil && timedOut(req, err) {
		t.skip()
	}
	return resp, err
}

// dial opens a connection for the wrapped transport. It fails at once while
// requests are skipped, and gives up when a request times out.
func (t *analyticsTransport) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	if t.skipping() {
		return nil, errSkippedAfterTimeout
	}
	t.mu.Lock()
	dials := t.dials
	t.mu.Unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(dials, cancel)
	defer stop()
	return t.dialer(ctx, network, addr)
}

func (t *analyticsTransport) skipping() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.now().Before(t.skipUntil)
}

// skip skips the requests of the next skipWindow and stops the dials in flight.
// A timeout while requests are already skipped doesn't extend the window.
func (t *analyticsTransport) skip() {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if now.Before(t.skipUntil) {
		return
	}
	t.skipUntil = now.Add(t.skipWindow)
	t.cancelDials()
	t.dials, t.cancelDials = context.WithCancel(context.Background())
	oktetoLog.Infof("analytics: a request timed out, skipping analytics for %s", t.skipWindow)
}

// timedOut reports whether a request failed on a timeout. A connect timeout is a
// net.Error. The http.Client timeout can reach a custom transport as a cancellation
// before the request's context reports its deadline, so the deadline itself is checked.
func timedOut(req *http.Request, err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	deadline, ok := req.Context().Deadline()
	return ok && !time.Now().Before(deadline)
}
