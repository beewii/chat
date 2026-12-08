package domain

import (
	"net/url"
	"strings"
	"time"
)

// MaxImageOrigins bounds the origins of one tenant, which every page that
// renders replies lists in its Content Security Policy.
const MaxImageOrigins = 20

// ImageOrigin is an HTTPS origin the replies of a tenant may load images
// from. The member's browser fetches them, so the origin sees the member's
// address and any data the model wrote into the image URL.
type ImageOrigin struct {
	CreatedAt time.Time
	TenantID  string
	Origin    string
	CreatedBy string
}

// NormalizeImageOrigin accepts an HTTPS origin on a public DNS name, without
// credentials, port, path, query or fragment, and returns it as
// https://hostname. Anything wider, such as a wildcard or an IP address, is
// refused.
func NormalizeImageOrigin(value string) (string, error) {
	invalid := &ValidationError{Field: "origin", Message: "must be an HTTPS origin such as https://media.example.com"}
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 261 {
		return "", invalid
	}
	parsed, err := url.Parse(value)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Opaque != "" || parsed.User != nil ||
		parsed.Port() != "" || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.ForceQuery ||
		parsed.Fragment != "" || strings.Contains(value, "#") {
		return "", invalid
	}
	hostname, err := NormalizeHostname(parsed.Hostname())
	if err != nil || !strings.Contains(hostname, ".") || HostEndsInNumber(hostname) {
		return "", invalid
	}
	return "https://" + hostname, nil
}

// HostEndsInNumber reports whether a browser parses host as an IPv4 address,
// short and hexadecimal forms such as 127.1 or 0x7f.0.0.1 included, which
// net.ParseIP does not recognize: its last label is decimal digits, or 0x
// followed by hexadecimal digits (the URL Standard's ends-in-a-number check).
func HostEndsInNumber(host string) bool {
	last := host[strings.LastIndex(host, ".")+1:]
	digits, base := last, "0123456789"
	if strings.HasPrefix(last, "0x") || strings.HasPrefix(last, "0X") {
		digits, base = last[2:], "0123456789abcdefABCDEF"
	} else if last == "" {
		return false
	}
	return strings.Trim(digits, base) == ""
}
