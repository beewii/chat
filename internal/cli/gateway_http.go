package cli

import (
	"crypto/tls"
	"errors"
	"net/http"
	"time"
)

// maxModelListTimeout keeps a stalled model list well under the public
// server's 30-second write deadline: the chat pages list models before they
// render, and must still explain the outage.
const maxModelListTimeout = 10 * time.Second

// newGatewayHTTPClient bounds the wait for the response headers only: a
// streamed reply may last minutes, bounded by the chat core.
func newGatewayHTTPClient(responseHeaderTimeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if transport.TLSClientConfig == nil {
		transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	} else {
		transport.TLSClientConfig = transport.TLSClientConfig.Clone()
		transport.TLSClientConfig.MinVersion = tls.VersionTLS12
	}
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("chat gateway redirect refused")
		},
	}
}
