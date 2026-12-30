package admin

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"nexus/relay/internal/store"
)

// connections stands in for the relay.
type connections struct {
	online map[int64]bool
	looked int
}

func (c *connections) Online() map[int64]bool { return c.online }
func (c *connections) EndRevoked()            { c.looked++ }

type page struct {
	t      *testing.T
	store  *store.Store
	relay  *connections
	server *httptest.Server
}

func newPage(t *testing.T) *page {
	s, err := store.Open(filepath.Join(t.TempDir(), "relay.db"))
	if err != nil {
		t.Fatal(err)
	}
	relay := &connections{online: map[int64]bool{}}
	server := httptest.NewServer(New(s, relay, slog.New(slog.DiscardHandler), "test"))
	t.Cleanup(func() {
		server.Close()
		s.Close()
	})
	return &page{t, s, relay, server}
}

type reply struct {
	status int
	header http.Header
	body   map[string]any
}

func (p *page) ask(method, path, cookie, body string, header map[string]string) reply {
	p.t.Helper()
	r, _ := http.NewRequest(method, p.server.URL+path, strings.NewReader(body))
	if cookie != "" {
		r.Header.Set("Cookie", cookieName+"="+cookie)
	}
	for name, value := range header {
		r.Header.Set(name, value)
	}
	answer, err := http.DefaultClient.Do(r)
	if err != nil {
		p.t.Fatal(err)
	}
	defer answer.Body.Close()
	got := reply{status: answer.StatusCode, header: answer.Header}
	_ = json.NewDecoder(answer.Body).Decode(&got.body)
	return got
}

func (p *page) get(path, cookie string) reply { return p.ask("GET", path, cookie, "", nil) }

// post sends what the page itself sends.
func (p *page) post(path, cookie, body string) reply {
	return p.ask("POST", path, cookie, body, map[string]string{"Origin": p.server.URL})
}

func (p *page) want(got reply, status int) reply {
	p.t.Helper()
	if got.status != status {
		p.t.Fatalf("status %d, want %d: %v", got.status, status, got.body["error"])
	}
	return got
}

func (p *page) password() string {
	p.t.Helper()
	password, err := p.store.NewPassword()
	if err != nil {
		p.t.Fatal(err)
	}
	return password
}

func (p *page) logIn(password string) string {
	p.t.Helper()
	got := p.want(p.post("/admin/api/login", "", `{"password":"`+password+`"}`), 200)
	cookie, err := http.ParseSetCookie(got.header.Get("Set-Cookie"))
	if err != nil {
		p.t.Fatal(err)
	}
	if !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" {
		p.t.Error("the cookie is not as safe as it can be")
	}
	return cookie.Value
}

func TestThereIsNoPageWithoutAPassword(t *testing.T) {
	p := newPage(t)
	paths := []string{"/admin", "/admin/", "/admin/app.js", "/admin/style.css"}
	for _, path := range append(paths, "/admin/api/state") {
		p.want(p.get(path, ""), 404)
	}
	p.password()
	for _, path := range paths {
		got := p.want(p.get(path, ""), 200)
		if !strings.Contains(got.header.Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%s has no policy", path)
		}
	}
	p.want(p.get("/admin/other", ""), 404)
	if err := p.store.CloseAdmin(); err != nil {
		t.Fatal(err)
	}
	p.want(p.get("/admin", ""), 404)
}

func TestEverythingButTheLoginNeedsASession(t *testing.T) {
	p := newPage(t)
	device, _, err := p.store.AddDevice("PC", store.Host)
	if err != nil {
		t.Fatal(err)
	}
	password := p.password()
	for _, cookie := range []string{"", "wrong"} {
		p.want(p.get("/admin/api/state", cookie), 401)
		for _, path := range []string{"devices", "devices/1/revoke", "logout"} {
			p.want(p.post("/admin/api/"+path, cookie, `{"name":"x","kind":"phone"}`), 401)
		}
	}
	p.want(p.post("/admin/api/login", "", `{"password":"wrong"}`), 401)
	p.want(p.post("/admin/api/login", "", `{"password":""}`), 401)

	// However it is typed.
	first := p.logIn(" " + strings.ToUpper(strings.ReplaceAll(password, "-", " ")))
	second := p.logIn(password)
	p.relay.online[device.ID] = true
	state := p.want(p.get("/admin/api/state", first), 200).body
	devices := state["devices"].([]any)
	if len(devices) != 1 || state["version"] != "test" {
		t.Fatalf("state %v", state)
	}
	if d := devices[0].(map[string]any); d["name"] != "PC" || d["kind"] != "host" || d["online"] != true {
		t.Errorf("device %v", d)
	}
	p.want(p.post("/admin/api/logout", first, `{}`), 200)
	p.want(p.get("/admin/api/state", first), 401)
	p.want(p.get("/admin/api/state", second), 200)
	p.password() // a new one ends the sessions
	p.want(p.get("/admin/api/state", second), 401)
}

func TestAnotherSiteCannotChangeAnything(t *testing.T) {
	p := newPage(t)
	cookie := p.logIn(p.password())
	for _, origin := range []string{"", "null", "https://example.com", p.server.URL + ".example.com"} {
		p.want(p.ask("POST", "/admin/api/devices", cookie, `{"name":"x","kind":"phone"}`, map[string]string{"Origin": origin}), 403)
	}
	for _, c := range []struct{ host, origin, want string }{
		{"relay.example.com", "https://relay.example.com", "wss://relay.example.com"},
		{"relay.example.com:444", "https://relay.example.com:444", "wss://relay.example.com:444"},
		{"127.0.0.1:27608", "http://127.0.0.1:27608", "ws://127.0.0.1:27608"},
		{"relay.example.com", "http://relay.example.com", ""},
		{"relay.example.com", "https://relay.example.com:444", ""},
		{"127.0.0.1.example.com", "http://127.0.0.1.example.com", ""},
	} {
		if got := address(&http.Request{Host: c.host, Header: http.Header{"Origin": {c.origin}}}); got != c.want {
			t.Errorf("%s from %s: %q", c.host, c.origin, got)
		}
	}
}

func TestWrongPasswordsBlockOnlyTheirAddress(t *testing.T) {
	p := newPage(t)
	password := p.password()
	try := func(password, source string) reply {
		return p.ask("POST", "/admin/api/login", "", `{"password":"`+password+`"}`, map[string]string{"Origin": p.server.URL, "X-Real-IP": source})
	}
	for range 5 {
		p.want(try("wrong", "192.0.2.1"), 401)
	}
	p.want(try(password, "192.0.2.1"), 429)
	p.want(try(password, "192.0.2.2"), 200)
}

func TestOnlyHostsCanBeAdded(t *testing.T) {
	p := newPage(t)
	cookie := p.logIn(p.password())
	p.want(p.post("/admin/api/devices", cookie, `{"name":"手机","kind":"phone"}`), 400)
	added := p.want(p.post("/admin/api/devices", cookie, `{"name":" 我的电脑 ","kind":"host"}`), 200).body
	code, err := url.Parse(added["pair"].(string))
	if err != nil {
		t.Fatal("no pairing code")
	}
	if q := code.Query(); code.Scheme != "nexus" || code.Host != "relay" || q.Get("url") != "ws"+strings.TrimPrefix(p.server.URL, "http") || q.Get("name") != "我的电脑" {
		t.Error("the pairing code has another address or name")
	}
	device, err := p.store.DeviceOf(code.Query().Get("token"))
	if err != nil || device.Kind != store.Host || float64(device.ID) != added["id"] {
		t.Errorf("device %v, %v", device, err)
	}
	if qr := added["qr"].(map[string]any); qr["size"].(float64) < 21 || !strings.HasPrefix(qr["path"].(string), "M0 0h1v1h-1z") {
		t.Error("no QR code")
	}

	p.want(p.post("/admin/api/devices", cookie, `{"name":"我的电脑","kind":"host"}`), 409)
	p.want(p.post("/admin/api/devices", cookie, `{"name":" ","kind":"host"}`), 400)
	p.want(p.post("/admin/api/devices", cookie, `{"name":"`+strings.Repeat("长", 41)+`","kind":"host"}`), 400)
	p.want(p.post("/admin/api/devices", cookie, `{"name":"x","kind":"both"}`), 400)
	p.want(p.post("/admin/api/devices", cookie, `{"name":"`+strings.Repeat("x", 5000)+`","kind":"host"}`), 400)

	p.want(p.post("/admin/api/devices/1/revoke", cookie, `{}`), 200)
	if p.relay.looked != 1 {
		t.Error("the relay was not told")
	}
	p.want(p.post("/admin/api/devices/1/revoke", cookie, `{}`), 404)
	p.want(p.post("/admin/api/devices", cookie, `{"name":"我的电脑","kind":"host"}`), 200)
}
