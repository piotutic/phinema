package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// guard protects an unauthenticated local service from being driven by other
// websites open in the user's browser.
//
// Two checks:
//   - Host allowlist. DNS rebinding makes a browser send requests to a LAN
//     address under an attacker's domain name, so the Host header carries that
//     public name. Only IP literals, local-only names, and names the operator
//     listed are accepted.
//   - Same-origin writes. A state-changing request that carries an Origin
//     header must come from this server's own origin.
type guard struct {
	// allowedHosts returns the extra accepted Host names, comma separated. A
	// "*" entry accepts any host. It is read on every request, so a change
	// applies at once.
	allowedHosts func() string
}

// localSuffixes are name endings that cannot be registered on the public DNS.
var localSuffixes = []string{".local", ".lan", ".home.arpa", ".internal", ".localhost"}

func (g *guard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hostAllowed(r.Host) {
			writeError(w, http.StatusForbidden,
				"host not allowed; add it to Allowed hosts in Settings (open Phinema by IP address to get there) or to PHINEMA_ALLOWED_HOSTS")
			return
		}
		if !safeMethod(r.Method) && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "cross-origin request refused")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (g *guard) hostAllowed(hostport string) bool {
	host := strings.ToLower(hostname(hostport))
	for _, h := range strings.Split(g.allowedHosts(), ",") {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "*" || (h != "" && h == host) {
			return true
		}
	}
	if host == "" {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "localhost" || !strings.Contains(host, ".") {
		return true
	}
	for _, suffix := range localSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// sameOrigin reports whether a request's Origin header, if any, names this
// server. Requests without an Origin header come from non-browser clients.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// hostname strips the port from a Host header value, including bracketed
// IPv6 literals.
func hostname(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return strings.Trim(hostport, "[]")
}
