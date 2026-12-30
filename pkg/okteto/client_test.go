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

package okteto

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/okteto/okteto/pkg/config"
	"github.com/okteto/okteto/pkg/constants"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type fakeGraphQLClient struct {
	err            error
	queryResult    interface{}
	mutationResult interface{}
}

func (fc fakeGraphQLClient) Query(ctx context.Context, q interface{}, _ map[string]interface{}) error {
	if fc.queryResult != nil {
		entityType := reflect.TypeOf(q).Elem()
		for i := 0; i < entityType.NumField(); i++ {
			value := entityType.Field(i)
			oldField := reflect.ValueOf(q).Elem().Field(i)
			newField := reflect.ValueOf(fc.queryResult).Elem().FieldByName(value.Name)
			oldField.Set(newField)
		}
	}
	return fc.err
}
func (fc fakeGraphQLClient) Mutate(ctx context.Context, m interface{}, _ map[string]interface{}) error {
	if fc.mutationResult != nil {
		if isAnInterface(m) {
			m = reflect.ValueOf(m).Elem().Interface()
		}
		entityType := reflect.TypeOf(m).Elem()
		for i := 0; i < entityType.NumField(); i++ {
			value := entityType.Field(i)
			oldField := reflect.ValueOf(m).Elem().Field(i)
			newField := reflect.ValueOf(fc.mutationResult).Elem().FieldByName(value.Name)
			oldField.Set(newField)
		}
	}
	return fc.err
}

func isAnInterface(m interface{}) bool {
	return reflect.TypeOf(m).Kind() == reflect.Pointer && reflect.TypeOf(m).Elem().Kind() == reflect.Interface
}

type fakeGraphQLMultipleCallsClient struct {
	errs           []error
	queryResults   []interface{}
	mutationResult []interface{}
}

func (fc *fakeGraphQLMultipleCallsClient) Query(ctx context.Context, q interface{}, vars map[string]interface{}) error {
	var (
		err   error
		query interface{}
	)
	if len(fc.errs) != 0 {
		err = fc.errs[0]
		newErrs := fc.errs[1:]
		fc.errs = newErrs
	}
	if len(fc.queryResults) != 0 {
		query = fc.queryResults[0]
		fc.queryResults = fc.queryResults[1:]
	}
	return fakeGraphQLClient{
		err:         err,
		queryResult: query,
	}.Query(ctx, q, vars)
}
func (fc *fakeGraphQLMultipleCallsClient) Mutate(ctx context.Context, m interface{}, vars map[string]interface{}) error {
	var (
		err      error
		mutation interface{}
	)
	if len(fc.errs) != 0 {
		err = fc.errs[0]
		fc.errs = fc.errs[1:]
	}
	if len(fc.mutationResult) != 0 {
		mutation = fc.mutationResult[0]
		fc.mutationResult = fc.mutationResult[1:]
	}
	return fakeGraphQLClient{
		err:            err,
		mutationResult: mutation,
	}.Mutate(ctx, m, vars)
}

func TestInDevContainer(t *testing.T) {
	v := os.Getenv(constants.OktetoNameEnvVar)
	t.Setenv(constants.OktetoNameEnvVar, "")
	defer func() {
		t.Setenv(constants.OktetoNameEnvVar, v)
	}()

	in := InDevContainer()
	if in {
		t.Errorf("in dev container when there was no marker env var")
	}

	t.Setenv(constants.OktetoNameEnvVar, "")
	in = InDevContainer()
	if in {
		t.Errorf("in dev container when there was an empty marker env var")
	}

	t.Setenv(constants.OktetoNameEnvVar, "1")
	in = InDevContainer()
	if !in {
		t.Errorf("not in dev container when there was a marker env var")
	}
}

func Test_parseOktetoURL(t *testing.T) {
	tests := []struct {
		name    string
		u       string
		want    string
		wantErr bool
	}{
		{
			name: "basic",
			u:    "https://okteto.example.com",
			want: "https://okteto.example.com/graphql",
		},
		{
			name: "no-scheme",
			u:    "okteto.example.com",
			want: "https://okteto.example.com/graphql",
		},
		{
			name:    "empty",
			u:       "",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseOktetoURL(tt.u)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseOktetoURL() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("parseOktetoURL() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestBackgroundContextWithHttpClient(t *testing.T) {
	tests := []struct {
		httpClient *http.Client
		name       string
		expected   bool
	}{
		{
			name:       "default",
			httpClient: &http.Client{},
			expected:   false,
		},
		{
			name: "insecure",
			httpClient: &http.Client{
				Transport: &http.Transport{
					TLSClientConfig: &tls.Config{ // skipcq: GO-S1020
						InsecureSkipVerify: true, // skipcq: GSC-G402
					},
				},
			},
			expected: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ok bool

			ctx := contextWithOauth2HttpClient(context.Background(), tt.httpClient)

			client := ctx.Value(oauth2.HTTPClient)

			var httpClient *http.Client

			if httpClient, ok = client.(*http.Client); !ok {
				t.Errorf("got %T, want %T", client, httpClient)
				return
			}

			if !tt.expected && httpClient.Transport == nil {
				return
			}

			var transport *http.Transport

			if transport, ok = httpClient.Transport.(*http.Transport); !ok {
				t.Errorf("got %T, want %T", httpClient.Transport, transport)
				return
			}

			insecureSkipVerify := transport.TLSClientConfig.InsecureSkipVerify

			if insecureSkipVerify != tt.expected {
				t.Errorf("got %t, want %t", insecureSkipVerify, tt.expected)
			}
		})
	}
}

// newTestOktetoHttpClientTransport returns the transport under the oauth2 and
// version layers of a client built for a context without a certificate
func newTestOktetoHttpClientTransport(t *testing.T, noProxy bool) *http.Transport {
	t.Helper()
	t.Setenv(constants.OktetoFolderEnvVar, t.TempDir())
	httpClient, _, err := newOktetoHttpClient("https://okteto.example", "token", "graphql", noProxy)
	require.NoError(t, err)
	versioned, ok := httpClient.Transport.(*VersionedTransport)
	require.True(t, ok)
	oauth2Transport, ok := versioned.RoundTripper.(*oauth2.Transport)
	require.True(t, ok)
	transport, ok := oauth2Transport.Base.(*http.Transport)
	require.True(t, ok)
	return transport
}

func TestNewOktetoHttpClientUsesTheProxyEnvVars(t *testing.T) {
	transport := newTestOktetoHttpClientTransport(t, false)

	require.NotNil(t, transport.Proxy)
}

func TestNewOktetoHttpClientWithoutProxyIgnoresTheProxyEnvVars(t *testing.T) {
	transport := newTestOktetoHttpClientTransport(t, true)

	require.Nil(t, transport.Proxy)
}

func TestNewOktetoHttpClientWithoutProxyKeepsTheProxyOfTheOtherClients(t *testing.T) {
	transport := newTestOktetoHttpClientTransport(t, false)

	withoutProxy := newTestOktetoHttpClientTransport(t, true)

	require.Nil(t, withoutProxy.Proxy)
	require.NotNil(t, transport.Proxy)
}

func TestNewOktetoHttpClientWithoutProxyIgnoresTheProxyEnvVarsInInsecureMode(t *testing.T) {
	original := insecureSkipTLSVerify
	insecureSkipTLSVerify = true
	t.Cleanup(func() { insecureSkipTLSVerify = original })

	transport := newTestOktetoHttpClientTransport(t, true)

	require.True(t, transport.TLSClientConfig.InsecureSkipVerify)
	require.Nil(t, transport.Proxy)
}

// testAPI is an Okteto API with its own self-signed certificate, which counts its connections
type testAPI struct {
	*httptest.Server
	connections atomic.Int32
}

func startTestAPI(t *testing.T) *testAPI {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)

	api := &testAPI{}
	api.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	api.EnableHTTP2 = true
	api.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}} // skipcq: GSC-G402
	api.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			api.connections.Add(1)
		}
	}
	api.StartTLS()
	t.Cleanup(api.Close)
	return api
}

// useTestAPIContexts creates a context for each API, with its certificate
func useTestAPIContexts(t *testing.T, apis ...*testAPI) {
	t.Helper()
	t.Setenv(constants.OktetoFolderEnvVar, t.TempDir())
	require.NoError(t, os.MkdirAll(filepath.Dir(config.GetOktetoContextsStorePath()), 0700))
	require.NoError(t, os.WriteFile(config.GetOktetoContextsStorePath(), []byte("{}"), 0600))
	original := CurrentStore
	t.Cleanup(func() { CurrentStore = original })
	CurrentStore = &ContextStore{Contexts: map[string]*Context{}}
	for _, api := range apis {
		cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: api.Certificate().Raw})
		CurrentStore.Contexts[api.URL] = &Context{Name: api.URL, Certificate: base64.StdEncoding.EncodeToString(cert)}
	}
}

// requestTestAPI sends a request to the API with a new client for the current context
func requestTestAPI(t *testing.T, api *testAPI) error {
	t.Helper()
	httpClient, u, err := newOktetoHttpClient(api.URL, "token", "graphql", false)
	require.NoError(t, err)
	resp, err := httpClient.Get(u)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func TestNewOktetoHttpClientReusesTheConnectionWithTheContextCertificate(t *testing.T) {
	api := startTestAPI(t)
	useTestAPIContexts(t, api)
	CurrentStore.CurrentContext = api.URL

	require.NoError(t, requestTestAPI(t, api))
	require.NoError(t, requestTestAPI(t, api))

	require.Equal(t, int32(1), api.connections.Load())
}

func TestNewOktetoHttpClientUsesTheCertificateOfTheNewContext(t *testing.T) {
	first := startTestAPI(t)
	second := startTestAPI(t)
	useTestAPIContexts(t, first, second)

	CurrentStore.CurrentContext = first.URL
	require.NoError(t, requestTestAPI(t, first))
	CurrentStore.CurrentContext = second.URL
	require.NoError(t, requestTestAPI(t, second))

	// the first API isn't trusted with the certificate of the second one, even with a connection already open
	var verificationErr *tls.CertificateVerificationError
	require.ErrorAs(t, requestTestAPI(t, first), &verificationErr)
}

func TestWithoutProxy(t *testing.T) {
	cfg := &ClientCfg{}

	WithoutProxy()(cfg)

	require.True(t, cfg.NoProxy)
}

func TestSameHostRedirect(t *testing.T) {
	tests := []struct {
		expected error
		name     string
		next     string
	}{
		{name: "same host", next: "https://okteto.example.com/graphql", expected: nil},
		{name: "same host in other case", next: "https://Okteto.Example.com/graphql", expected: nil},
		{name: "same host with the default port", next: "https://okteto.example.com:443/graphql", expected: nil},
		{name: "another host", next: "https://login.example.org/", expected: http.ErrUseLastResponse},
		{name: "from https to http", next: "http://okteto.example.com/graphql", expected: http.ErrUseLastResponse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, err := http.NewRequest(http.MethodPost, "https://okteto.example.com/graphql", nil)
			require.NoError(t, err)
			next, err := http.NewRequest(http.MethodPost, tt.next, nil)
			require.NoError(t, err)

			require.Equal(t, tt.expected, sameHostRedirect(next, []*http.Request{first}))
		})
	}
}
