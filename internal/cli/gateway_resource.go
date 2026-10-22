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

// gatewayBody is the gateway resource representation written by the control
// plane. Every field is required; it never carries a credential.
type gatewayBody struct {
	BaseURL    string `json:"base_url"`
	TenantHost string `json:"tenant_host"`
	Auth       string `json:"auth"`
	Status     string `json:"status"`
}

type gatewayStore interface {
	Ensure(ctx context.Context, actor tenantdomain.ProvisioningActor, item chatdomain.GatewayConfiguration, condition *tenantdomain.WriteCondition) (chatdomain.GatewayConfiguration, error)
	Read(ctx context.Context, tenantID, gatewayID string) (chatdomain.GatewayConfiguration, error)
	List(ctx context.Context, tenantID string, page tenantdomain.ReadPage) ([]chatdomain.GatewayConfiguration, error)
}

// errInvalidGatewayPath hides a malformed tenant ID as a missing resource.
var errInvalidGatewayPath = errors.New("invalid gateway path")

// newGatewayResource registers /v1/tenants/{tenantID}/gateways/{gatewayID}:
// the gateway that the tenant's chat calls with the signed-in member's ID
// token. ownership is control_plane in managed mode; a local gateway is only
// readable, since nothing local writes it. httpsOnly refuses a plain http
// base URL.
func newGatewayResource(store gatewayStore, ownership string, httpsOnly bool) (provisioningadapter.Resource, error) {
	tenantOf := func(r *http.Request) (string, error) {
		tenantID, err := tenantdomain.NormalizeID("tenant_id", r.PathValue("tenantID"))
		if err != nil {
			return "", errInvalidGatewayPath
		}
		return tenantID, nil
	}
	return provisioningadapter.NewResource(provisioningadapter.ResourceDescriptor{
		Type:           "gateway",
		UnitPath:       "/v1/tenants/{tenantID}/gateways/{gatewayID}",
		CollectionPath: "/v1/tenants/{tenantID}/gateways",
		Keys:           []string{"tenant_id", "gateway_id"},
		Ownership:      ownership,
		EventTypes:     []string{"gateway.updated.v1"},
	}, provisioningadapter.ResourceOperations[gatewayBody, chatdomain.GatewayConfiguration]{
		Ensure: func(r *http.Request, actor provisioningadapter.Actor, body gatewayBody, condition *provisioningadapter.WriteCondition) (chatdomain.GatewayConfiguration, error) {
			tenantID, err := tenantOf(r)
			if err != nil {
				return chatdomain.GatewayConfiguration{}, err
			}
			item, err := chatdomain.NormalizeGatewayConfiguration(chatdomain.GatewayConfiguration{TenantID: tenantID, GatewayID: r.PathValue("gatewayID"),
				BaseURL: body.BaseURL, TenantHost: body.TenantHost, Auth: body.Auth, Status: body.Status}, httpsOnly)
			if err != nil {
				return chatdomain.GatewayConfiguration{}, err
			}
			return store.Ensure(r.Context(), tenantdomain.ProvisioningActor{URI: actor.URI, RequestID: actor.RequestID}, item, condition)
		},
		Read: func(r *http.Request) (chatdomain.GatewayConfiguration, error) {
			tenantID, err := tenantOf(r)
			if err != nil {
				return chatdomain.GatewayConfiguration{}, err
			}
			return store.Read(r.Context(), tenantID, r.PathValue("gatewayID"))
		},
		List: func(r *http.Request, page provisioningadapter.ReadPage) ([]chatdomain.GatewayConfiguration, error) {
			tenantID, err := tenantOf(r)
			if err != nil {
				return nil, err
			}
			return store.List(r.Context(), tenantID, page)
		},
		Represent: func(item chatdomain.GatewayConfiguration) (provisioningadapter.ResourceItem, string) {
			return provisioningadapter.ResourceItem{
				Key:            map[string]string{"tenant_id": item.TenantID, "gateway_id": item.GatewayID},
				Representation: gatewayBody{BaseURL: item.BaseURL, TenantHost: item.TenantHost, Auth: item.Auth, Status: item.Status},
				ETag:           fmt.Sprintf(`W/"u-%d"`, item.UpdatedAt.UnixMicro()),
			}, item.GatewayID
		},
		MapError: func(err error) error {
			var invalid *chatdomain.InvalidGatewayError
			switch {
			case errors.As(err, &invalid):
				return provisioningadapter.ErrInvalidRepresentation
			case errors.Is(err, errInvalidGatewayPath), errors.Is(err, chatdomain.ErrGatewayNotConfigured):
				return provisioningadapter.ErrNotFound
			case errors.Is(err, chatdomain.ErrGatewayConflict):
				return provisioningadapter.ErrConflict
			case errors.Is(err, tenantdomain.ErrNotFound):
				return provisioningadapter.ErrParentNotFound
			default:
				return err
			}
		},
	})
}
