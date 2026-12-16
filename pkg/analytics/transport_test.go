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
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var errDialNotStopped = errors.New("dial was not stopped")

// fakeRoundTripper returns err, or a 200 response when err is nil, and counts its calls.
type fakeRoundTripper struct {
	err   error
	calls int
}

func (f *fakeRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
}

// closeRecorder is a request body that records whether it was closed.
type closeRecorder struct {
	io.Reader
	closed bool
}

func (c *closeRecorder) Close() error {
	c.closed = true
	return nil
}

// proxyConnectTimeout is the error the transport returns when connecting to the proxy times out.
func proxyConnectTimeout() error {
	return &net.OpError{Op: "proxyconnect", Net: "tcp", Err: &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}}
}

// newTestTransport returns an analyticsTransport that sends through next, with a clock that reads *now.
func newTestTransport(next http.RoundTripper, now *time.Time) *analyticsTransport {
	t := newAnalyticsTransport(time.Second, time.Minute)
	t.next = next
	t.now = func() time.Time { return *now }
	return t
}

func newRequest(t *testing.T, ctx context.Context) *http.Request {
	t.Helper()
	return newRequestTo(t, ctx, "https://analytics.okteto.com/track")
}

func newRequestTo(t *testing.T, ctx context.Context, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	require.NoError(t, err)
	return req
}

// roundTrip sends req through rt and closes the response body, if any.
func roundTrip(rt http.RoundTripper, req *http.Request) error {
	resp, err := rt.RoundTrip(req)
	if resp != nil {
		resp.Body.Close()
	}
	return err
}

// send sends req through client and closes the response body, if any.
func send(client *http.Client, req *http.Request) error {
	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	return err
}

// stalledProxy returns the URL of a proxy that accepts connections and never answers.
func stalledProxy(t *testing.T) *url.URL {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(io.Discard, conn)
			}()
		}
	}()
	return &url.URL{Scheme: "http", Host: l.Addr().String()}
}

// countingDialer returns a dialer that counts its calls and fails with err.
func countingDialer(calls *int, err error) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(context.Context, string, string) (net.Conn, error) {
		*calls++
		return nil, err
	}
}

// blockingDialer returns a dialer that closes started and then blocks until its
// context is done, or fails with errDialNotStopped after 10s.
func blockingDialer(started chan struct{}) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Second):
			return nil, errDialNotStopped
		}
	}
}

func TestAnalyticsTransport_SkipsRequestsAfterAConnectTimeout(t *testing.T) {
	now := time.Now()
	next := &fakeRoundTripper{err: proxyConnectTimeout()}
	tr := newTestTransport(next, &now)

	err := roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, context.DeadlineExceeded)

	err = roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, errSkippedAfterTimeout)
	require.Equal(t, 1, next.calls)
}

func TestAnalyticsTransport_SkipsRequestsAfterTheClientTimeout(t *testing.T) {
	now := time.Now()
	next := &fakeRoundTripper{err: errors.New("net/http: request canceled while waiting for connection")}
	tr := newTestTransport(next, &now)
	ctx, cancel := context.WithDeadline(context.Background(), now.Add(-time.Second))
	t.Cleanup(cancel)

	err := roundTrip(tr, newRequest(t, ctx))
	require.Error(t, err)

	err = roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, errSkippedAfterTimeout)
	require.Equal(t, 1, next.calls)
}

// The http.Client timeout reaches a custom transport either as an expired context
// or as a closed req.Cancel, whichever of its two timers fires first, so this goes
// through the analytics client, with a shorter timeout, and a proxy that never
// answers the CONNECT.
func TestNewMixpanelHTTPClient_SkipsRequestsAfterAProxyThatDoesNotAnswer(t *testing.T) {
	client := newMixpanelHTTPClient()
	client.Timeout = 50 * time.Millisecond
	tr, ok := client.Transport.(*analyticsTransport)
	require.True(t, ok)
	next, ok := tr.next.(*http.Transport)
	require.True(t, ok)
	next.Proxy = http.ProxyURL(stalledProxy(t))

	err := send(client, newRequest(t, context.Background()))
	require.Error(t, err)
	require.NotErrorIs(t, err, errSkippedAfterTimeout)

	err = send(client, newRequest(t, context.Background()))
	require.ErrorIs(t, err, errSkippedAfterTimeout)
}

func TestAnalyticsTransport_SendsRequestsAgainAfterTheSkipWindow(t *testing.T) {
	now := time.Now()
	next := &fakeRoundTripper{err: proxyConnectTimeout()}
	tr := newTestTransport(next, &now)
	err := roundTrip(tr, newRequest(t, context.Background()))
	require.Error(t, err)

	now = now.Add(time.Minute + time.Second)
	next.err = nil

	err = roundTrip(tr, newRequest(t, context.Background()))
	require.NoError(t, err)
	require.Equal(t, 2, next.calls)
}

func TestAnalyticsTransport_DoesNotExtendTheSkipWindowOnALaterTimeout(t *testing.T) {
	now := time.Now()
	next := &fakeRoundTripper{err: proxyConnectTimeout()}
	tr := newTestTransport(next, &now)
	err := roundTrip(tr, newRequest(t, context.Background()))
	require.Error(t, err)

	now = now.Add(30 * time.Second)
	tr.skip() // a request that was already in flight times out
	now = now.Add(31 * time.Second)
	next.err = nil

	err = roundTrip(tr, newRequest(t, context.Background()))
	require.NoError(t, err)
}

func TestAnalyticsTransport_KeepsSendingAfterAnErrorThatIsNotATimeout(t *testing.T) {
	now := time.Now()
	next := &fakeRoundTripper{err: &net.OpError{Op: "proxyconnect", Net: "tcp", Err: syscall.ECONNREFUSED}}
	tr := newTestTransport(next, &now)

	err := roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, syscall.ECONNREFUSED)

	err = roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, syscall.ECONNREFUSED)
	require.Equal(t, 2, next.calls)
}

func TestAnalyticsTransport_ClosesTheBodyOfASkippedRequest(t *testing.T) {
	now := time.Now()
	tr := newTestTransport(&fakeRoundTripper{err: proxyConnectTimeout()}, &now)
	err := roundTrip(tr, newRequest(t, context.Background()))
	require.Error(t, err)
	body := &closeRecorder{Reader: strings.NewReader("event")}
	req := newRequest(t, context.Background())
	req.Body = body

	err = roundTrip(tr, req)
	require.ErrorIs(t, err, errSkippedAfterTimeout)
	require.True(t, body.closed)
}

func TestAnalyticsTransport_FailsDialsAtOnceWhileSkipping(t *testing.T) {
	now := time.Now()
	tr := newTestTransport(&fakeRoundTripper{err: proxyConnectTimeout()}, &now)
	dials := 0
	tr.dialer = countingDialer(&dials, nil)
	err := roundTrip(tr, newRequest(t, context.Background()))
	require.Error(t, err)

	_, err = tr.dial(context.Background(), "tcp", "10.255.255.1:9")
	require.ErrorIs(t, err, errSkippedAfterTimeout)
	require.Equal(t, 0, dials)
}

func TestAnalyticsTransport_StopsTheDialsInFlightWhenARequestTimesOut(t *testing.T) {
	now := time.Now()
	tr := newTestTransport(&fakeRoundTripper{err: proxyConnectTimeout()}, &now)
	started := make(chan struct{})
	tr.dialer = blockingDialer(started)
	dialErr := make(chan error, 1)
	go func() {
		_, err := tr.dial(context.Background(), "tcp", "10.255.255.1:9")
		dialErr <- err
	}()
	<-started

	err := roundTrip(tr, newRequest(t, context.Background()))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorIs(t, <-dialErr, context.Canceled)
}

// A negative connect timeout makes the dial fail at once with a timeout, without
// touching the network (a loopback address skips DNS and the proxy), so this checks
// the timeout comes from the transport's dialer.
func TestNewAnalyticsTransport_SkipsRequestsAfterItsConnectTimeout(t *testing.T) {
	tr := newAnalyticsTransport(-time.Second, time.Minute)

	err := roundTrip(tr, newRequestTo(t, context.Background(), "http://127.0.0.1:9/track"))
	var netErr net.Error
	require.ErrorAs(t, err, &netErr)
	require.True(t, netErr.Timeout())

	err = roundTrip(tr, newRequestTo(t, context.Background(), "http://127.0.0.1:9/track"))
	require.ErrorIs(t, err, errSkippedAfterTimeout)
}
