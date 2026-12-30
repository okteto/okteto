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
	"crypto/x509"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStrictSSLTransportDoesNotKeepTheServerNameOfAConnection(t *testing.T) {
	serverNames := []string{}
	transport := StrictSSLTransport(&SSLTransportOption{
		ServerName:      "1.2.3.4:443",
		URLsToIntercept: []string{"https://okteto.example.com"},
		TLSDial: func(_, _ string, config *tls.Config) (TLSConn, error) {
			serverNames = append(serverNames, config.ServerName)
			return nil, context.Canceled
		},
	})

	_, err := transport.DialTLSContext(context.Background(), "tcp", "okteto.example.com:443")
	require.ErrorIs(t, err, context.Canceled)
	_, err = transport.DialTLSContext(context.Background(), "tcp", "other.example.com:443")
	require.ErrorIs(t, err, context.Canceled)

	require.Equal(t, []string{"okteto.example.com", ""}, serverNames)
	require.Empty(t, transport.TLSClientConfig.ServerName)
}

func TestStrictSSLTransportUsesTheServerNameOfEachHostAtTheSameTime(t *testing.T) {
	server := startTestServer(t)
	var bothDialing sync.WaitGroup
	bothDialing.Add(2)
	client := StrictSSLHTTPClient(&SSLTransportOption{
		Certs:           []*x509.Certificate{server.Certificate()},
		ServerName:      server.Listener.Addr().String(),
		URLsToIntercept: []string{"https://a.example.com", "https://b.example.com"},
		NoProxy:         true,
		TLSDial: func(network, addr string, config *tls.Config) (TLSConn, error) {
			bothDialing.Done()
			bothDialing.Wait()
			return DefaultTLSDial(network, addr, config)
		},
	})
	client.Timeout = 10 * time.Second

	a := getAsync(client, "https://a.example.com")
	b := getAsync(client, "https://b.example.com")

	require.Equal(t, response{serverName: "a.example.com"}, <-a)
	require.Equal(t, response{serverName: "b.example.com"}, <-b)
}

func TestStrictSSLTransportUsesTheProxyEnvVars(t *testing.T) {
	transport := StrictSSLTransport(&SSLTransportOption{})

	require.NotNil(t, transport.Proxy)
}

func TestStrictSSLTransportWithNoProxyIgnoresTheProxyEnvVars(t *testing.T) {
	transport := StrictSSLTransport(&SSLTransportOption{NoProxy: true})

	require.Nil(t, transport.Proxy)
}
