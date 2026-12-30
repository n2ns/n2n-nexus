package api

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var bracketedHost = regexp.MustCompile(`^\[([^\]]+)\](?::(\d+))?$`)
var portSuffix = regexp.MustCompile(`:\d+$`)

// parseIPv6Literal parses a bracketed IPv6 host literal (without brackets),
// allowing an RFC 6874 "%25<zone>" or raw "%<zone>" scope identifier.
func parseIPv6Literal(raw string) bool {
	s := raw
	if i := strings.Index(s, "%25"); i >= 0 {
		s = s[:i] + "%" + s[i+3:]
	}
	if i := strings.IndexByte(s, '%'); i >= 0 {
		zone := s[i+1:]
		if zone == "" || strings.ContainsAny(zone, "/@ \t\r\n") {
			return false
		}
	}
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Is6()
}

// hostName is the Host header without its port and IPv6 brackets.
func hostName(header string) string {
	if m := bracketedHost.FindStringSubmatch(header); m != nil {
		return strings.ToLower(m[1])
	}
	return strings.ToLower(portSuffix.ReplaceAllString(header, ""))
}

// guard keeps web pages from calling the host. It has no authentication, so a
// page the user has open must not reach it: browsers attach Origin /
// Sec-Fetch-Site to cross-site requests and send JSON bodies only after a CORS
// preflight the host never grants; a DNS-rebinding page arrives under its own
// host name, so the Host header must be an IP literal or an allowed name.
func (s *Server) guard(r *http.Request) *httpError {
	if r.Host == "" {
		return &httpError{status: 400, message: "Host header is required"}
	}
	if !validTarget(r) {
		return &httpError{status: 400, message: "Invalid request URL or Host header"}
	}
	name := hostName(r.Host)
	if net.ParseIP(name) == nil && !parseIPv6Literal(name) && !s.allowed[name] {
		return &httpError{status: 403, message: "Host '" + name + "' is not allowed; use an IP address or add it to allowedHosts in settings.json"}
	}
	if r.URL.Path == linkPath && s.fromExtension(r) {
		return nil
	}
	if _, ok := r.Header["Origin"]; ok {
		return &httpError{status: 403, message: "Requests from browser origins are not allowed"}
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "none" && site != "same-origin" {
		return &httpError{status: 403, message: "Cross-site browser requests are not allowed"}
	}
	if r.Method == http.MethodPost {
		ct := strings.ToLower(strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0]))
		want := "application/json"
		if r.URL.Path == uploadPath {
			want = "application/octet-stream"
		}
		if ct != want {
			return &httpError{status: 415, message: "Content-Type must be " + want}
		}
	}
	return nil
}

// fromExtension: the request comes from the Chrome extension for web chats. A web
// page cannot send this origin; the extension's ID is fixed by its manifest key.
func (s *Server) fromExtension(r *http.Request) bool {
	origins := r.Header["Origin"]
	return len(origins) == 1 && origins[0] == "chrome-extension://"+s.opts.Contract.Hook.WebExtensionID
}

// validTarget reports whether the request target and the Host header form a valid URL with a port in range.
func validTarget(r *http.Request) bool {
	// "//x" is a scheme-relative target naming another authority, not a path.
	if _, err := url.ParseRequestURI(r.RequestURI); err != nil || strings.HasPrefix(r.RequestURI, "//") {
		return false
	}
	if strings.HasPrefix(r.Host, "[") {
		m := bracketedHost.FindStringSubmatch(r.Host)
		if m == nil || !parseIPv6Literal(m[1]) {
			return false
		}
		if m[2] != "" {
			n, err := strconv.Atoi(m[2])
			if err != nil || n < 1 || n > 65535 {
				return false
			}
		}
		return true
	}
	u, err := url.Parse("http://" + r.Host + "/")
	if err != nil || u.Host != r.Host {
		return false
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return false
		}
	}
	return true
}
