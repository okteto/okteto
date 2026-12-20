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
	"context"
	"crypto/tls"
	"errors"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeTLSConn struct {
	handshakeErr error
	closed       bool
}

func (f *fakeTLSConn) Read(_ []byte) (int, error)         { return 0, nil }
func (f *fakeTLSConn) Write(b []byte) (int, error)        { return len(b), nil }
func (f *fakeTLSConn) Close() error                       { f.closed = true; return nil }
func (f *fakeTLSConn) LocalAddr() net.Addr                { return nil }
func (f *fakeTLSConn) RemoteAddr() net.Addr               { return nil }
func (f *fakeTLSConn) SetDeadline(_ time.Time) error      { return nil }
func (f *fakeTLSConn) SetReadDeadline(_ time.Time) error  { return nil }
func (f *fakeTLSConn) SetWriteDeadline(_ time.Time) error { return nil }
func (f *fakeTLSConn) Handshake() error                   { return f.handshakeErr }

func TestStrictSSLTransport_DoesNotPolluteServerNameForNonInterceptedHosts(t *testing.T) {
	type dialRecord struct {
		addr       string
		serverName string
	}
	var records []dialRecord

	transport := StrictSSLTransport(&SSLTransportOption{
		URLsToIntercept: []string{"https://app.okteto.dev"},
		ServerName:      "10.0.0.1:443",
		TLSDial: func(_ string, addr string, config *tls.Config) (TLSConn, error) {
			records = append(records, dialRecord{
				addr:       addr,
				serverName: config.ServerName,
			})
			return &fakeTLSConn{}, nil
		},
	})

	_, err := transport.DialTLSContext(context.Background(), "tcp", "app.okteto.dev:443")
	require.NoError(t, err)

	_, err = transport.DialTLSContext(context.Background(), "tcp", "api.example.com:443")
	require.NoError(t, err)

	require.Equal(t, []dialRecord{
		{addr: "10.0.0.1:443", serverName: "app.okteto.dev"},
		{addr: "api.example.com:443", serverName: ""},
	}, records)
	require.Empty(t, transport.TLSClientConfig.ServerName)
}

func TestStrictSSLTransport_ConcurrentDialsNoRace(t *testing.T) {
	var (
		mu          sync.Mutex
		serverNames = map[string]int{}
	)

	transport := StrictSSLTransport(&SSLTransportOption{
		URLsToIntercept: []string{"https://app-a.okteto.dev", "https://app-b.okteto.dev"},
		ServerName:      "10.0.0.1:443",
		TLSDial: func(_ string, _ string, config *tls.Config) (TLSConn, error) {
			mu.Lock()
			serverNames[config.ServerName]++
			mu.Unlock()
			return &fakeTLSConn{}, nil
		},
	})

	addrs := []string{
		"app-a.okteto.dev:443",
		"app-b.okteto.dev:443",
		"other.example.com:443",
	}

	const dialCount = 30
	errs := make([]error, dialCount)

	var wg sync.WaitGroup
	for i := 0; i < dialCount; i++ {
		addr := addrs[i%len(addrs)]
		wg.Add(1)
		go func(idx int, target string) {
			defer wg.Done()
			_, errs[idx] = transport.DialTLSContext(context.Background(), "tcp", target)
		}(i, addr)
	}
	wg.Wait()

	for _, err := range errs {
		require.NoError(t, err)
	}

	require.Equal(t, map[string]int{
		"app-a.okteto.dev": 10,
		"app-b.okteto.dev": 10,
		"":                 10,
	}, serverNames)
}

func TestStrictSSLTransport_ClosesConnOnHandshakeFailure(t *testing.T) {
	conn := &fakeTLSConn{handshakeErr: errors.New("handshake failed")}

	transport := StrictSSLTransport(&SSLTransportOption{
		TLSDial: func(_ string, _ string, _ *tls.Config) (TLSConn, error) {
			return conn, nil
		},
	})

	got, err := transport.DialTLSContext(context.Background(), "tcp", "api.example.com:443")
	require.Error(t, err)
	require.Nil(t, got)
	require.True(t, conn.closed)
}
