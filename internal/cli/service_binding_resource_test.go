package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	provisioningadapter "github.com/beewii/chat/internal/adapter/driving/provisioning"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

const (
	bindingTenant = "90000000-0000-0000-0000-000000000061"
	bindingActor  = "spiffe://control.example/provisioner"
)

// fakeServiceBindingStore keeps the bindings of bindingTenant, as the store
// does.
type fakeServiceBindingStore struct {
	items map[string]chatdomain.ServiceBinding
	actor tenantdomain.ProvisioningActor
}

func (s *fakeServiceBindingStore) Ensure(_ context.Context, actor tenantdomain.ProvisioningActor, item chatdomain.ServiceBinding, _ *tenantdomain.WriteCondition) (chatdomain.ServiceBinding, error) {
	if item.TenantID != bindingTenant {
		return chatdomain.ServiceBinding{}, tenantdomain.ErrNotFound
	}
	if s.items == nil {
		s.items = map[string]chatdomain.ServiceBinding{}
	}
	s.actor = actor
	item.UpdatedAt = time.UnixMicro(1_700_000_000_000_000)
	s.items[item.ServiceID] = item
	return item, nil
}

func (s *fakeServiceBindingStore) Read(_ context.Context, tenantID, serviceID string) (chatdomain.ServiceBinding, error) {
	if tenantID != bindingTenant {
		return chatdomain.ServiceBinding{}, tenantdomain.ErrNotFound
	}
	item, ok := s.items[serviceID]
	if !ok {
		return chatdomain.ServiceBinding{}, chatdomain.ErrGatewayNotConfigured
	}
	return item, nil
}

func (s *fakeServiceBindingStore) List(_ context.Context, tenantID string, page tenantdomain.ReadPage) ([]chatdomain.ServiceBinding, error) {
	if tenantID != bindingTenant {
		return nil, tenantdomain.ErrNotFound
	}
	var items []chatdomain.ServiceBinding
	for _, id := range slices.Sorted(maps.Keys(s.items)) {
		if id > page.After {
			items = append(items, s.items[id])
		}
	}
	return items, nil
}

func serviceBindingHandler(t *testing.T, store *fakeServiceBindingStore, ownership string, httpsOnly bool) func(method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	resource, err := newServiceBindingResource(store, ownership, httpsOnly)
	if err != nil {
		t.Fatal(err)
	}
	handler := provisioningadapter.NewHandler(provisioningadapter.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Resources: []provisioningadapter.Resource{resource}, AllowedClientURIs: []string{bindingActor}, CursorKey: make([]byte, 32)})
	return func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		uri, _ := url.Parse(bindingActor)
		r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{uri}}}}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response
	}
}

func TestServiceBindingResource(t *testing.T) {
	store := &fakeServiceBindingStore{}
	request := serviceBindingHandler(t, store, "control_plane", true)
	path := "/v1/tenants/" + bindingTenant + "/service-bindings/xolo"
	const body = `{"endpoint":"https://acme.xolo.example/api/v1","audience":"xolo","status":"active"}`

	put := request(http.MethodPut, path, body)
	if put.Code != http.StatusOK || put.Header().Get("ETag") != `W/"u-1700000000000000"` || put.Body.String() != body+"\n" || store.actor.URI != bindingActor {
		t.Fatalf("PUT = %d %s %s, actor %+v", put.Code, put.Header().Get("ETag"), put.Body, store.actor)
	}
	if read := request(http.MethodGet, path, ""); read.Code != http.StatusOK || read.Body.String() != put.Body.String() {
		t.Fatalf("GET = %d %s", read.Code, read.Body)
	}
	// A tenant may be bound to several providers.
	if other := request(http.MethodPut, "/v1/tenants/"+bindingTenant+"/service-bindings/search", strings.Replace(body, `"xolo","status"`, `"search","status"`, 1)); other.Code != http.StatusOK {
		t.Fatalf("second binding PUT = %d %s", other.Code, other.Body)
	}
	list := request(http.MethodGet, "/v1/tenants/"+bindingTenant+"/service-bindings", "")
	var page struct {
		Items []struct {
			Key map[string]string `json:"key"`
		} `json:"items"`
	}
	if list.Code != http.StatusOK || json.Unmarshal(list.Body.Bytes(), &page) != nil || len(page.Items) != 2 || page.Items[0].Key["service_id"] != "search" || page.Items[1].Key["service_id"] != "xolo" {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	manifest := request(http.MethodGet, "/v1/manifest?profile="+provisioningadapter.ManifestProfile, "")
	if !strings.Contains(manifest.Body.String(), `"type":"service_binding"`) || !strings.Contains(manifest.Body.String(), `"service_binding.updated.v1"`) || !strings.Contains(manifest.Body.String(), `"ownership":"control_plane"`) {
		t.Fatalf("manifest = %s", manifest.Body)
	}

	for name, tt := range map[string]struct {
		method, path, body string
		status             int
		code               string
	}{
		"http endpoint":      {http.MethodPut, path, strings.Replace(body, "https:", "http:", 1), http.StatusBadRequest, "invalid_representation"},
		"endpoint query":     {http.MethodPut, path, strings.Replace(body, "/api/v1", "/api/v1?token=x", 1), http.StatusBadRequest, "invalid_representation"},
		"empty audience":     {http.MethodPut, path, strings.Replace(body, `"audience":"xolo"`, `"audience":""`, 1), http.StatusBadRequest, "invalid_representation"},
		"bad status":         {http.MethodPut, path, strings.Replace(body, `"active"`, `"deleted"`, 1), http.StatusBadRequest, "invalid_representation"},
		"missing field":      {http.MethodPut, path, `{"endpoint":"https://acme.xolo.example/api/v1","status":"active"}`, http.StatusBadRequest, "invalid_representation"},
		"credential field":   {http.MethodPut, path, strings.Replace(body, `{`, `{"token":"secret",`, 1), http.StatusBadRequest, "invalid_json"},
		"bad service ID":     {http.MethodPut, "/v1/tenants/" + bindingTenant + "/service-bindings/Xolo", body, http.StatusNotFound, "not_found"},
		"missing tenant":     {http.MethodPut, "/v1/tenants/90000000-0000-0000-0000-000000000062/service-bindings/xolo", body, http.StatusNotFound, "parent_not_found"},
		"invalid tenant ID":  {http.MethodGet, "/v1/tenants/not-a-uuid/service-bindings/xolo", "", http.StatusNotFound, "not_found"},
		"unknown service ID": {http.MethodGet, "/v1/tenants/" + bindingTenant + "/service-bindings/other", "", http.StatusNotFound, "not_found"},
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
	if store.items["xolo"].Endpoint != "https://acme.xolo.example/api/v1" || store.items["xolo"].Status != chatdomain.ServiceBindingActive {
		t.Fatalf("a refused write changed the binding: %+v", store.items["xolo"])
	}
}

func TestServiceBindingResourceAcceptsHTTPOutsideProduction(t *testing.T) {
	store := &fakeServiceBindingStore{}
	response := serviceBindingHandler(t, store, "control_plane", false)(http.MethodPut, "/v1/tenants/"+bindingTenant+"/service-bindings/xolo",
		`{"endpoint":"http://acme.xolo.localhost:13002/api/v1","audience":"xolo","status":"suspended"}`)
	if response.Code != http.StatusOK || store.items["xolo"].Status != chatdomain.ServiceBindingSuspended {
		t.Fatalf("PUT = %d %s", response.Code, response.Body)
	}
}

func TestLocalServiceBindingResourceIsReadOnly(t *testing.T) {
	store := &fakeServiceBindingStore{}
	response := serviceBindingHandler(t, store, "local", false)(http.MethodPut, "/v1/tenants/"+bindingTenant+"/service-bindings/xolo",
		`{"endpoint":"https://acme.xolo.example","audience":"xolo","status":"active"}`)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "resource_owned_locally") || store.items != nil {
		t.Fatalf("PUT = %d %s", response.Code, response.Body)
	}
}
