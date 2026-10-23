package cli

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type testPKI struct {
	ca                *x509.Certificate
	caKey             *ecdsa.PrivateKey
	caFile            string
	directory         string
	certFile, keyFile string
	server            tls.Certificate
}

func newTestPKI(t *testing.T) testPKI {
	t.Helper()
	directory := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Xolo test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pki := testPKI{ca: ca, caKey: caKey, directory: directory, caFile: filepath.Join(directory, "ca.pem")}
	writePEM(t, pki.caFile, "CERTIFICATE", der)
	serverDER, serverKey := pki.issue(t, &x509.Certificate{SerialNumber: big.NewInt(2), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	pki.server = tls.Certificate{Certificate: [][]byte{serverDER}, PrivateKey: serverKey}
	clientDER, clientKey := pki.issue(t, &x509.Certificate{SerialNumber: big.NewInt(3), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}})
	keyDER, err := x509.MarshalECPrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	pki.certFile, pki.keyFile = filepath.Join(directory, "chat.pem"), filepath.Join(directory, "chat.key")
	writePEM(t, pki.certFile, "CERTIFICATE", clientDER)
	writePEM(t, pki.keyFile, "EC PRIVATE KEY", keyDER)
	return pki
}

func (p testPKI) issue(t *testing.T, template *x509.Certificate) ([]byte, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template.NotBefore, template.NotAfter, template.KeyUsage = time.Now().Add(-time.Hour), time.Now().Add(time.Hour), x509.KeyUsageDigitalSignature
	der, err := x509.CreateCertificate(rand.Reader, template, p.ca, &key.PublicKey, p.caKey)
	if err != nil {
		t.Fatal(err)
	}
	return der, key
}

func writePEM(t *testing.T, path, blockType string, der []byte) {
	t.Helper()
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestXoloProvisioningHTTPClientPresentsItsCertificate(t *testing.T) {
	pki := newTestPKI(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || r.TLS.Version != tls.VersionTLS13 {
			t.Errorf("request without a TLS 1.3 client certificate: %+v", r.TLS)
		}
	})
	mux.HandleFunc("GET /redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/ok", http.StatusFound)
	})
	server := httptest.NewUnstartedServer(mux)
	clients := x509.NewCertPool()
	clients.AddCert(pki.ca)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pki.server}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	server.StartTLS()
	t.Cleanup(server.Close)

	client, err := newXoloProvisioningHTTPClient(pki.certFile, pki.keyFile, pki.caFile)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Get(server.URL + "/ok")
	if err != nil {
		t.Fatalf("GET over mutual TLS: %v", err)
	}
	_ = response.Body.Close()
	if response, err := client.Get(server.URL + "/redirect"); err == nil {
		_ = response.Body.Close()
		t.Fatal("redirect was followed")
	}
	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil || transport.TLSClientConfig.MinVersion != tls.VersionTLS13 {
		t.Fatal("Xolo provisioning client uses an ambient proxy or accepts TLS older than 1.3")
	}
	if transport.MaxConnsPerHost != xoloProvisioningConns {
		t.Errorf("Xolo provisioning client allows %d connections, want %d", transport.MaxConnsPerHost, xoloProvisioningConns)
	}
}

func TestXoloProvisioningHTTPClientRefusesBadMaterial(t *testing.T) {
	pki := newTestPKI(t)
	invalidCA := filepath.Join(pki.directory, "invalid.pem")
	if err := os.WriteFile(invalidCA, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string][3]string{
		"missing certificate": {filepath.Join(pki.directory, "missing.pem"), pki.keyFile, pki.caFile},
		"missing CA":          {pki.certFile, pki.keyFile, filepath.Join(pki.directory, "missing.pem")},
		"invalid CA":          {pki.certFile, pki.keyFile, invalidCA},
	} {
		if _, err := newXoloProvisioningHTTPClient(files[0], files[1], files[2]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
