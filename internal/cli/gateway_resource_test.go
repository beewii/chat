package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	provisioningadapter "github.com/beewii/chat/internal/adapter/driving/provisioning"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

const (
	gatewayTenant = "90000000-0000-0000-0000-000000000061"
	gatewayActor  = "spiffe://control.example/provisioner"
)

// fakeGatewayStore keeps one gateway for gatewayTenant, as the store does.
type fakeGatewayStore struct {
	item  *chatdomain.GatewayConfiguration
	actor tenantdomain.ProvisioningActor
}

func (s *fakeGatewayStore) Ensure(_ context.Context, actor tenantdomain.ProvisioningActor, item chatdomain.GatewayConfiguration, _ *tenantdomain.WriteCondition) (chatdomain.GatewayConfiguration, error) {
	switch {
	case item.TenantID != gatewayTenant:
		return chatdomain.GatewayConfiguration{}, tenantdomain.ErrNotFound
	case s.item != nil && s.item.GatewayID != item.GatewayID:
		return chatdomain.GatewayConfiguration{}, chatdomain.ErrGatewayConflict
	}
	s.actor = actor
	item.UpdatedAt = time.UnixMicro(1_700_000_000_000_000)
	s.item = &item
	return item, nil
}

func (s *fakeGatewayStore) Read(_ context.Context, tenantID, gatewayID string) (chatdomain.GatewayConfiguration, error) {
	if tenantID != gatewayTenant {
		return chatdomain.GatewayConfiguration{}, tenantdomain.ErrNotFound
	}
	if s.item == nil || s.item.GatewayID != gatewayID {
		return chatdomain.GatewayConfiguration{}, chatdomain.ErrGatewayNotConfigured
	}
	return *s.item, nil
}

func (s *fakeGatewayStore) List(_ context.Context, tenantID string, page tenantdomain.ReadPage) ([]chatdomain.GatewayConfiguration, error) {
	if tenantID != gatewayTenant {
		return nil, tenantdomain.ErrNotFound
	}
	if s.item == nil || s.item.GatewayID <= page.After {
		return nil, nil
	}
	return []chatdomain.GatewayConfiguration{*s.item}, nil
}

func TestGatewayResource(t *testing.T) {
	store := &fakeGatewayStore{}
	resource, err := newGatewayResource(store, "control_plane", true)
	if err != nil {
		t.Fatal(err)
	}
	handler := provisioningadapter.NewHandler(provisioningadapter.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Resources: []provisioningadapter.Resource{resource}, AllowedClientURIs: []string{gatewayActor}, CursorKey: make([]byte, 32)})
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		uri, _ := url.Parse(gatewayActor)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{uri}}}}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response
	}
	path := "/v1/tenants/" + gatewayTenant + "/gateways/xolo"
	const body = `{"base_url":"https://xolo.example/api/v1","tenant_host":"acme.xolo.example","auth":"id_token","status":"active"}`

	put := request(http.MethodPut, path, body)
	if put.Code != http.StatusOK || put.Header().Get("ETag") != `W/"u-1700000000000000"` || put.Body.String() != body+"\n" || store.actor.URI != gatewayActor {
		t.Fatalf("PUT = %d %s %s, actor %+v", put.Code, put.Header().Get("ETag"), put.Body, store.actor)
	}
	if read := request(http.MethodGet, path, ""); read.Code != http.StatusOK || read.Body.String() != put.Body.String() {
		t.Fatalf("GET = %d %s", read.Code, read.Body)
	}
	list := request(http.MethodGet, "/v1/tenants/"+gatewayTenant+"/gateways", "")
	var page struct {
		Items []struct {
			Key map[string]string `json:"key"`
		} `json:"items"`
	}
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Items[0].Key["gateway_id"] != "xolo" {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	manifest := request(http.MethodGet, "/v1/manifest?profile="+provisioningadapter.ManifestProfile, "")
	if !strings.Contains(manifest.Body.String(), `"type":"gateway"`) || !strings.Contains(manifest.Body.String(), `"gateway.updated.v1"`) || !strings.Contains(manifest.Body.String(), `"ownership":"control_plane"`) {
		t.Fatalf("manifest = %s", manifest.Body)
	}

	for name, tt := range map[string]struct {
		method, path, body string
		status             int
		code               string
	}{
		"api token auth":     {http.MethodPut, path, strings.Replace(body, "id_token", "api_token", 1), http.StatusBadRequest, "invalid_representation"},
		"http base URL":      {http.MethodPut, path, strings.Replace(body, "https:", "http:", 1), http.StatusBadRequest, "invalid_representation"},
		"bad tenant host":    {http.MethodPut, path, strings.Replace(body, "acme.xolo.example", "localhost", 1), http.StatusBadRequest, "invalid_representation"},
		"bad status":         {http.MethodPut, path, strings.Replace(body, `"active"`, `"deleted"`, 1), http.StatusBadRequest, "invalid_representation"},
		"bad gateway ID":     {http.MethodPut, "/v1/tenants/" + gatewayTenant + "/gateways/Xolo", body, http.StatusBadRequest, "invalid_representation"},
		"credential field":   {http.MethodPut, path, strings.Replace(body, `{`, `{"token":"secret",`, 1), http.StatusBadRequest, "invalid_json"},
		"second gateway":     {http.MethodPut, "/v1/tenants/" + gatewayTenant + "/gateways/other", body, http.StatusConflict, "conflict"},
		"missing tenant":     {http.MethodPut, "/v1/tenants/90000000-0000-0000-0000-000000000062/gateways/xolo", body, http.StatusNotFound, "parent_not_found"},
		"invalid tenant ID":  {http.MethodGet, "/v1/tenants/not-a-uuid/gateways/xolo", "", http.StatusNotFound, "not_found"},
		"unknown gateway ID": {http.MethodGet, "/v1/tenants/" + gatewayTenant + "/gateways/other", "", http.StatusNotFound, "not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			response := request(tt.method, tt.path, tt.body)
			var problem struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			_ = json.Unmarshal(response.Body.Bytes(), &problem)
			if response.Code != tt.status || problem.Error.Code != tt.code {
				t.Fatalf("%s %s = %d %s, want %d %s", tt.method, tt.path, response.Code, response.Body, tt.status, tt.code)
			}
		})
	}
	if store.item.BaseURL != "https://xolo.example/api/v1" {
		t.Fatalf("a refused write changed the gateway: %+v", store.item)
	}
}

func TestGatewayResourceAcceptsHTTPOutsideProduction(t *testing.T) {
	store := &fakeGatewayStore{}
	resource, err := newGatewayResource(store, "control_plane", false)
	if err != nil {
		t.Fatal(err)
	}
	handler := provisioningadapter.NewHandler(provisioningadapter.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Resources: []provisioningadapter.Resource{resource}, AllowedClientURIs: []string{gatewayActor}, CursorKey: make([]byte, 32)})
	r := httptest.NewRequest(http.MethodPut, "/v1/tenants/"+gatewayTenant+"/gateways/xolo", strings.NewReader(`{"base_url":"http://localhost:3002/api/v1","tenant_host":"acme.localhost","auth":"id_token","status":"suspended"}`))
	r.Header.Set("Content-Type", "application/json")
	uri, _ := url.Parse(gatewayActor)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{uri}}}}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, r)
	if response.Code != http.StatusOK || store.item.Status != chatdomain.GatewaySuspended {
		t.Fatalf("PUT = %d %s", response.Code, response.Body)
	}
}

func TestLocalGatewayResourceIsReadOnly(t *testing.T) {
	store := &fakeGatewayStore{}
	resource, err := newGatewayResource(store, "local", false)
	if err != nil {
		t.Fatal(err)
	}
	handler := provisioningadapter.NewHandler(provisioningadapter.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Resources: []provisioningadapter.Resource{resource}, AllowedClientURIs: []string{gatewayActor}, CursorKey: make([]byte, 32)})
	r := httptest.NewRequest(http.MethodPut, "/v1/tenants/"+gatewayTenant+"/gateways/xolo", strings.NewReader(`{"base_url":"https://xolo.example","tenant_host":"acme.xolo.example","auth":"id_token","status":"active"}`))
	r.Header.Set("Content-Type", "application/json")
	uri, _ := url.Parse(gatewayActor)
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{uri}}}}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, r)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "resource_owned_locally") || store.item != nil {
		t.Fatalf("PUT = %d %s", response.Code, response.Body)
	}
}
