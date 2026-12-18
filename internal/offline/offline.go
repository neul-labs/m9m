// Package offline implements NEUL_OFFLINE=1 (decision #11 in
// api-neullabs-com contracts/decisions-2026-12-18.md):
//
//   - no calls to *.neullabs.com;
//   - no telemetry export unless the endpoint is explicitly loopback or
//     private;
//   - no runtime model downloads (m9m downloads none).
//
// "Private" means a loopback or RFC 1918 / RFC 4193 / link-local IP, or a
// cluster-internal host name: a single-label name ("lmstore"), or one ending
// in .svc, .cluster.local, .local or .internal. Public names, even ones that
// happen to resolve to private addresses, are treated as public, because the
// decision is made without DNS.
package offline

import (
	"net"
	"net/url"
	"os"
	"strings"
)

// Enabled reports whether NEUL_OFFLINE is set to a true value.
func Enabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("NEUL_OFFLINE"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// Host returns the host of a URL or host:port endpoint, without brackets.
func Host(endpoint string) string {
	host := strings.TrimSpace(endpoint)
	if strings.Contains(host, "://") {
		u, err := url.Parse(host)
		if err != nil {
			return ""
		}
		host = u.Hostname()
	} else if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// IsNeulHosted reports whether endpoint is neullabs.com or a subdomain.
func IsNeulHosted(endpoint string) bool {
	h := Host(endpoint)
	return h == "neullabs.com" || strings.HasSuffix(h, ".neullabs.com")
}

// IsLoopback reports whether endpoint points at the local machine.
func IsLoopback(endpoint string) bool {
	h := Host(endpoint)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// IsLoopbackOrPrivate reports whether endpoint is loopback or private (see
// the package comment).
func IsLoopbackOrPrivate(endpoint string) bool {
	if IsLoopback(endpoint) {
		return true
	}
	h := Host(endpoint)
	if h == "" {
		return false
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsPrivate() || ip.IsLinkLocalUnicast()
	}
	if !strings.Contains(h, ".") {
		return true
	}
	for _, suffix := range []string{".svc", ".cluster.local", ".local", ".internal"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

// BlocksCall reports whether NEUL_OFFLINE forbids an outbound call to
// endpoint (any call to *.neullabs.com).
func BlocksCall(endpoint string) bool {
	return Enabled() && IsNeulHosted(endpoint)
}

// BlocksTelemetry reports whether NEUL_OFFLINE forbids exporting telemetry
// to endpoint (anything that is not loopback or private).
func BlocksTelemetry(endpoint string) bool {
	return Enabled() && !IsLoopbackOrPrivate(endpoint)
}
