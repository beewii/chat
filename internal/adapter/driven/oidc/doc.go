// Package oidc is the driven adapter used for Google and generic OpenID
// Connect providers. It implements the auth driven.IdentityProvider port.
//
// Everything protocol-specific stays here: discovery, the authorization
// request with PKCE and a nonce, the bounded code exchange, strict ID token
// signature, audience and authorized-party verification, and the RP-initiated
// logout URL. An ID token may also name trusted peers of this client among its
// audiences; it then needs this client as its authorized party (azp). The core receives a
// domain.Claims value that has already been verified, so pointing the
// application at another discovery-based provider is a configuration change.
//
// The adapter is discovery-based. Any provider that publishes
// /.well-known/openid-configuration and issues ID tokens works as is; a plain
// OAuth 2.0 service without a discovery document needs its own adapter behind
// the same port.
//
// The raw ID token never leaves this package. The access token reaches the
// core as Claims.GatewayToken, which the auth core keeps with the session only
// in the chat's delegated mode. AudienceCredentials implements the chat
// GatewayCredentials port: it relays that access token to a gateway whose
// audience the token carries, read without verifying the signature, which the
// gateway does. With Dex, the chat gets that audience through the
// audience:server:client_id:<audience> scope in CHAT_AUTH_OIDC_SCOPES and the
// gateway client's trustedPeers.
// Back-channel verification also requires a logout event, no nonce, a subject,
// jti and bounded iat/exp. The five-minute lifetime and age, one-minute future
// skew and sole audience are the local profile. sid does not narrow the
// principal-wide scope. Raw logout tokens never leave verification as data.
package oidc
