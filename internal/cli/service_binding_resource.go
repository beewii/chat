package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	provisioningadapter "github.com/beewii/chat/internal/adapter/driving/provisioning"
	chatdomain "github.com/beewii/chat/internal/core/chat/domain"
	tenantdomain "github.com/beewii/chat/internal/core/tenancy/domain"
)

// serviceBindingBody is the App Covenant service binding representation
// written by the control plane. Every field is required; it never carries a
// credential.
type serviceBindingBody struct {
	Endpoint string `json:"endpoint"`
	Audience string `json:"audience"`
	Status   string `json:"status"`
}

type serviceBindingStore interface {
	Ensure(ctx context.Context, actor tenantdomain.ProvisioningActor, item chatdomain.ServiceBinding, condition *tenantdomain.WriteCondition) (chatdomain.ServiceBinding, error)
	Read(ctx context.Context, tenantID, serviceID string) (chatdomain.ServiceBinding, error)
	List(ctx context.Context, tenantID string, page tenantdomain.ReadPage) ([]chatdomain.ServiceBinding, error)
}

// errInvalidServiceBindingPath hides a malformed tenant or service ID as a
// missing resource.
var errInvalidServiceBindingPath = errors.New("invalid service binding path")

// newServiceBindingResource registers
// /v1/tenants/{tenantID}/service-bindings/{serviceID}, the App Covenant
// service binding extension: where the tenant's chat reaches the provider
// application serviceID. ownership is control_plane in managed mode; a local
// binding is only readable, since nothing local writes it. httpsOnly refuses
// a plain http endpoint.
func newServiceBindingResource(store serviceBindingStore, ownership string, httpsOnly bool) (provisioningadapter.Resource, error) {
	keyOf := func(r *http.Request) (string, string, error) {
		tenantID, err := tenantdomain.NormalizeID("tenant_id", r.PathValue("tenantID"))
		if err != nil || !chatdomain.IsValidServiceID(r.PathValue("serviceID")) {
			return "", "", errInvalidServiceBindingPath
		}
		return tenantID, r.PathValue("serviceID"), nil
	}
	return provisioningadapter.NewResource(provisioningadapter.ResourceDescriptor{
		Type:           "service_binding",
		UnitPath:       "/v1/tenants/{tenantID}/service-bindings/{serviceID}",
		CollectionPath: "/v1/tenants/{tenantID}/service-bindings",
		Keys:           []string{"tenant_id", "service_id"},
		Ownership:      ownership,
		EventTypes:     []string{"service_binding.updated.v1"},
	}, provisioningadapter.ResourceOperations[serviceBindingBody, chatdomain.ServiceBinding]{
		Ensure: func(r *http.Request, actor provisioningadapter.Actor, body serviceBindingBody, condition *provisioningadapter.WriteCondition) (chatdomain.ServiceBinding, error) {
			tenantID, serviceID, err := keyOf(r)
			if err != nil {
				return chatdomain.ServiceBinding{}, err
			}
			item, err := chatdomain.NormalizeServiceBinding(chatdomain.ServiceBinding{TenantID: tenantID, ServiceID: serviceID,
				Endpoint: body.Endpoint, Audience: body.Audience, Status: body.Status}, httpsOnly)
			if err != nil {
				return chatdomain.ServiceBinding{}, err
			}
			return store.Ensure(r.Context(), tenantdomain.ProvisioningActor{URI: actor.URI, RequestID: actor.RequestID}, item, condition)
		},
		Read: func(r *http.Request) (chatdomain.ServiceBinding, error) {
			tenantID, serviceID, err := keyOf(r)
			if err != nil {
				return chatdomain.ServiceBinding{}, err
			}
			return store.Read(r.Context(), tenantID, serviceID)
		},
		List: func(r *http.Request, page provisioningadapter.ReadPage) ([]chatdomain.ServiceBinding, error) {
			tenantID, err := tenantdomain.NormalizeID("tenant_id", r.PathValue("tenantID"))
			if err != nil {
				return nil, errInvalidServiceBindingPath
			}
			return store.List(r.Context(), tenantID, page)
		},
		Represent: func(item chatdomain.ServiceBinding) (provisioningadapter.ResourceItem, string) {
			return provisioningadapter.ResourceItem{
				Key:            map[string]string{"tenant_id": item.TenantID, "service_id": item.ServiceID},
				Representation: serviceBindingBody{Endpoint: item.Endpoint, Audience: item.Audience, Status: item.Status},
				ETag:           fmt.Sprintf(`W/"u-%d"`, item.UpdatedAt.UnixMicro()),
			}, item.ServiceID
		},
		MapError: func(err error) error {
			var invalid *chatdomain.InvalidServiceBindingError
			switch {
			case errors.As(err, &invalid):
				return provisioningadapter.ErrInvalidRepresentation
			case errors.Is(err, errInvalidServiceBindingPath), errors.Is(err, chatdomain.ErrGatewayNotConfigured):
				return provisioningadapter.ErrNotFound
			case errors.Is(err, tenantdomain.ErrNotFound):
				return provisioningadapter.ErrParentNotFound
			default:
				return err
			}
		},
	})
}
