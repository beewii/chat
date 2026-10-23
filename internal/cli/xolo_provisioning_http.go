package cli

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// xoloProvisioningTimeout bounds each step of a request to Xolo's
// provisioning API; the adapter bounds a whole read.
const xoloProvisioningTimeout = 5 * time.Second

// xoloProvisioningConns bounds the requests in flight to Xolo's provisioning
// API, which rate-limits each client; the others wait for a connection
// within their own deadline.
const xoloProvisioningConns = 4

// newXoloProvisioningHTTPClient reaches Xolo's provisioning listener over
// mutual TLS 1.3 with the chat's client certificate, trusting the given CA
// only. It refuses redirects and ignores ambient proxies.
func newXoloProvisioningHTTPClient(certFile, keyFile, caFile string) (*http.Client, error) {
	certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load Xolo provisioning client certificate: %w", err)
	}
	caData, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("read Xolo provisioning CA: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caData) {
		return nil, errors.New("the Xolo provisioning CA contains no certificates")
	}
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: xoloProvisioningTimeout}).DialContext,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{certificate}, RootCAs: roots},
		TLSHandshakeTimeout:    xoloProvisioningTimeout,
		ResponseHeaderTimeout:  xoloProvisioningTimeout,
		MaxResponseHeaderBytes: 16384,
		MaxConnsPerHost:        xoloProvisioningConns,
		MaxIdleConns:           xoloProvisioningConns,
		IdleConnTimeout:        time.Minute,
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirect from the Xolo provisioning API refused")
	}}, nil
}
