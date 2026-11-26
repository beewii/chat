// SPDX-License-Identifier: Apache-2.0

package pluginsdk

import "context"

// The host injects these headers into every request it forwards to a plugin
// UI, after removing every client header that starts with HeaderPrefix, and
// with the Cookie and Authorization headers. HX-* headers pass unchanged.
const (
	HeaderPrefix    = "X-Chat-"
	HeaderTenantID  = "X-Chat-Tenant-Id"
	HeaderUserID    = "X-Chat-User-Id"
	HeaderLocale    = "X-Chat-Locale"
	HeaderBasePath  = "X-Chat-Plugin-Base-Path"
	HeaderRequestID = "X-Chat-Request-Id"
	HeaderSourceURL = "X-Chat-Source-URL"
	// HeaderBrandStylesheet carries the same-origin URL of the brand
	// stylesheet, empty when the deployment configures none. A plugin page
	// links it after the host stylesheet, as the host pages do.
	HeaderBrandStylesheet = "X-Chat-Brand-Stylesheet"
	// HeaderToken carries the UI token of Initialize. ServeWithUI refuses a
	// request without it and removes it before the handler runs.
	HeaderToken = "X-Chat-Plugin-Token"
)

// Request is what the host states about a forwarded request. BasePath is the
// public path the plugin is mounted at, such as /plugins/example/: links and
// form actions of the plugin pages are built under it.
type Request struct {
	TenantID  string
	UserID    string
	Locale    string
	BasePath  string
	RequestID string
	SourceURL string
	// BrandStylesheet is the URL of the brand stylesheet, or empty.
	BrandStylesheet string
}

type requestKey struct{}

// ContextWithRequest returns ctx carrying request. ServeWithUI sets it for
// each request; plugin tests use it directly.
func ContextWithRequest(ctx context.Context, request Request) context.Context {
	return context.WithValue(ctx, requestKey{}, request)
}

// RequestFromContext returns the request carried by ctx, or the zero value.
func RequestFromContext(ctx context.Context) Request {
	request, _ := ctx.Value(requestKey{}).(Request)
	return request
}
