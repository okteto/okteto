// Copyright 2023 The Okteto Authors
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
	"net/http"
	"strings"
	"sync"
	"time"
)

// shareFor is how long a transport is shared after creating it. It's enough for the requests at the start of a
// command, which are sent one after another. After that each new client opens its own connection: one can be lost
// without being closed, and it would block all the retries of a long running command
const shareFor = 10 * time.Second

var (
	sharedTransportsMu sync.Mutex
	sharedTransports   = map[transportKey]sharedTransport{}
)

type sharedTransport struct {
	createdAt time.Time
	transport *http.Transport
}

// transportKey has every option that changes the transport, except TLSDial, which can't be compared
type transportKey struct {
	serverName      string
	certs           string
	urlsToIntercept string
	noProxy         bool
}

func newTransportKey(opts *SSLTransportOption) transportKey {
	var certs strings.Builder
	for _, cert := range opts.Certs {
		if cert != nil {
			certs.Write(cert.Raw)
		}
	}
	return transportKey{
		serverName:      opts.ServerName,
		certs:           certs.String(),
		urlsToIntercept: strings.Join(opts.URLsToIntercept, "\n"),
		noProxy:         opts.NoProxy,
	}
}

// getTransport returns the same transport for the same options while it's shared, so its open connection is reused
func getTransport(opts *SSLTransportOption) *http.Transport {
	key := newTransportKey(opts)

	sharedTransportsMu.Lock()
	defer sharedTransportsMu.Unlock()

	shared, ok := sharedTransports[key]
	if !ok {
		// the transport reads the options when it connects, and the caller can change them after this call
		ownOpts := *opts
		// Round removes the monotonic clock, which can stop while the computer is suspended
		shared = sharedTransport{createdAt: time.Now().Round(0), transport: StrictSSLTransport(&ownOpts)}
		sharedTransports[key] = shared
	}
	if time.Since(shared.createdAt) > shareFor {
		return StrictSSLTransport(opts)
	}
	return shared.transport
}

// StrictSSLHTTPClient receives an *SSLTransportOption and returns an *http.Client with a StrictSSLTransport.
// Clients with the same options can share the transport, so it must not be modified. A custom TLSDial is never shared
func StrictSSLHTTPClient(opts *SSLTransportOption) *http.Client {
	if opts == nil {
		opts = &SSLTransportOption{}
	}
	if opts.TLSDial != nil {
		return &http.Client{Transport: StrictSSLTransport(opts)}
	}
	return &http.Client{Transport: getTransport(opts)}
}

// InsecureHTTPClient returns an *http.Client with an InsecureTransport
func InsecureHTTPClient() *http.Client {
	transport := InsecureTransport()

	return &http.Client{
		Transport: transport,
	}
}
