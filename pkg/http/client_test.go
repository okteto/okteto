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

package http

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// testServer is an HTTP/2 server that answers with the TLS server name of the request and counts its connections.
// Its certificate is valid for 127.0.0.1 and *.example.com
type testServer struct {
	*httptest.Server
	connections atomic.Int32
}

func startTestServer(t *testing.T) *testServer {
	t.Helper()
	s := &testServer{}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.TLS.ServerName)
	}))
	s.EnableHTTP2 = true
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			s.connections.Add(1)
		}
	}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

type response struct {
	err        error
	serverName string
}

func get(client *http.Client, url string) response {
	resp, err := client.Get(url)
	if err != nil {
		return response{err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return response{serverName: string(body), err: err}
}

func getAsync(client *http.Client, url string) <-chan response {
	result := make(chan response, 1)
	go func() {
		result <- get(client, url)
	}()
	return result
}

// resetSharedTransports removes the transports that other tests share, and at the end the ones of this test
func resetSharedTransports(t *testing.T) {
	t.Helper()
	reset := func() {
		sharedTransportsMu.Lock()
		defer sharedTransportsMu.Unlock()
		clear(sharedTransports)
	}
	reset()
	t.Cleanup(reset)
}

func TestStrictSSLHTTPClientReusesTheConnectionOfAnotherClient(t *testing.T) {
	resetSharedTransports(t)
	server := startTestServer(t)
	certs := []*x509.Certificate{server.Certificate()}

	first := get(StrictSSLHTTPClient(&SSLTransportOption{Certs: certs}), server.URL)
	second := get(StrictSSLHTTPClient(&SSLTransportOption{Certs: certs}), server.URL)

	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.Equal(t, int32(1), server.connections.Load())
}

func TestStrictSSLHTTPClientDoesNotReuseTheConnectionOfAClientWithAnotherCertificate(t *testing.T) {
	resetSharedTransports(t)
	server := startTestServer(t)

	trusted := get(StrictSSLHTTPClient(&SSLTransportOption{Certs: []*x509.Certificate{server.Certificate()}}), server.URL)
	untrusted := get(StrictSSLHTTPClient(&SSLTransportOption{}), server.URL)

	require.NoError(t, trusted.err)
	var verificationErr *tls.CertificateVerificationError
	require.ErrorAs(t, untrusted.err, &verificationErr)
}

func TestStrictSSLHTTPClientSharesTheTransportOnlyForTheSameOptions(t *testing.T) {
	resetSharedTransports(t)
	cert := &x509.Certificate{Raw: []byte("cert")}
	newOptions := func() *SSLTransportOption {
		return &SSLTransportOption{
			ServerName:      "1.2.3.4:443",
			Certs:           []*x509.Certificate{cert},
			URLsToIntercept: []string{"https://okteto.example.com"},
		}
	}
	tests := []struct {
		change func(opts *SSLTransportOption)
		name   string
		shared bool
	}{
		{name: "same options", change: func(*SSLTransportOption) {}, shared: true},
		{name: "nil certificate", change: func(o *SSLTransportOption) { o.Certs = append(o.Certs, nil) }, shared: true},
		{name: "no certificate", change: func(o *SSLTransportOption) { o.Certs = nil }},
		{name: "another certificate", change: func(o *SSLTransportOption) { o.Certs[0] = &x509.Certificate{Raw: []byte("other")} }},
		{name: "another server name", change: func(o *SSLTransportOption) { o.ServerName = "5.6.7.8:443" }},
		{name: "another URL", change: func(o *SSLTransportOption) { o.URLsToIntercept = []string{"https://other.example.com"} }},
		{name: "no proxy", change: func(o *SSLTransportOption) { o.NoProxy = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := newOptions()
			tt.change(opts)

			client := StrictSSLHTTPClient(newOptions())
			other := StrictSSLHTTPClient(opts)

			require.Equal(t, tt.shared, client.Transport == other.Transport)
		})
	}
}

func TestStrictSSLHTTPClientDoesNotShareTheTransportWithACustomTLSDial(t *testing.T) {
	opts := &SSLTransportOption{
		TLSDial: func(string, string, *tls.Config) (TLSConn, error) { return nil, io.EOF },
	}

	require.NotSame(t, StrictSSLHTTPClient(opts).Transport, StrictSSLHTTPClient(opts).Transport)
}

func TestStrictSSLHTTPClientWithoutOptionsUsesTheDefaultOnes(t *testing.T) {
	resetSharedTransports(t)
	require.Same(t, StrictSSLHTTPClient(&SSLTransportOption{}).Transport, StrictSSLHTTPClient(nil).Transport)
}

func TestStrictSSLHTTPClientIsNotAffectedByLaterChangesInTheOptions(t *testing.T) {
	server := startTestServer(t)
	opts := &SSLTransportOption{
		Certs:           []*x509.Certificate{server.Certificate()},
		ServerName:      server.Listener.Addr().String(),
		URLsToIntercept: []string{"https://later.example.com"},
		NoProxy:         true,
	}
	client := StrictSSLHTTPClient(opts)

	opts.ServerName = "127.0.0.1:1"

	require.Equal(t, response{serverName: "later.example.com"}, get(client, "https://later.example.com"))
}

func TestStrictSSLHTTPClientSharesTheTransportWhenCreatedAtTheSameTime(t *testing.T) {
	resetSharedTransports(t)
	clients := make(chan *http.Client, 2)
	create := func() {
		clients <- StrictSSLHTTPClient(&SSLTransportOption{ServerName: "at-the-same-time:443"})
	}

	go create()
	go create()

	require.Same(t, (<-clients).Transport, (<-clients).Transport)
}

func TestStrictSSLHTTPClientStopsSharingTheTransport(t *testing.T) {
	resetSharedTransports(t)

	// synctest uses a fake clock, so the test doesn't really wait
	synctest.Test(t, func(t *testing.T) {
		first := StrictSSLHTTPClient(&SSLTransportOption{})
		time.Sleep(shareFor)
		inTime := StrictSSLHTTPClient(&SSLTransportOption{})
		time.Sleep(time.Nanosecond)
		late := StrictSSLHTTPClient(&SSLTransportOption{})
		later := StrictSSLHTTPClient(&SSLTransportOption{})

		require.Same(t, first.Transport, inTime.Transport)
		require.NotSame(t, first.Transport, late.Transport)
		require.NotSame(t, late.Transport, later.Transport)
	})
}
