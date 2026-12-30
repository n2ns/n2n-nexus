// Package admin is the page where the user sees the devices and the state of the
// relay, registers devices and revokes them. A registered device can have things done
// on the user's computer, so everything but the login itself needs a session, and there
// is no page at all until `nexus-relay admin password` has made a password.
package admin

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rsc.io/qr"

	"nexus/relay/internal/failures"
	"nexus/relay/internal/pair"
	"nexus/relay/internal/store"
)

//go:embed page
var files embed.FS

const (
	// Browsers take a cookie with this start only over HTTPS, and only from this very
	// host, not from another site on the same domain.
	cookieName = "__Host-nexus-relay-admin"
	maxBody    = 4 << 10
)

// Connections is what the page needs of the relay.
type Connections interface {
	Online() map[int64]bool
	// EndRevoked ends the connections of the devices that are revoked.
	EndRevoked()
}

type admin struct {
	store *store.Store
	relay Connections
	log   *slog.Logger
	// failures are apart from those of the devices, so that neither keeps the other out.
	failures failures.Failures
	version  string
	release  string
	started  time.Time
}

// New makes the page, for everything at and below /admin.
func New(s *store.Store, relay Connections, log *slog.Logger, version string) http.Handler {
	a := &admin{store: s, relay: relay, log: log, version: version, release: release(), started: time.Now()}
	page, _ := fs.Sub(files, "page")
	file := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.ServeFileFS(w, r, page, name) }
	}
	// ServeFileFS would send a request for index.html away.
	index, _ := fs.ReadFile(page, "index.html")
	home := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin", home)
	mux.HandleFunc("GET /admin/{$}", home)
	mux.HandleFunc("GET /admin/app.js", file("app.js"))
	mux.HandleFunc("GET /admin/style.css", file("style.css"))
	mux.HandleFunc("POST /admin/api/login", a.logIn)
	mux.HandleFunc("GET /admin/api/state", a.withSession(a.state))
	mux.HandleFunc("POST /admin/api/devices", a.withSession(a.addDevice))
	mux.HandleFunc("POST /admin/api/devices/{id}/revoke", a.withSession(a.revokeDevice))
	mux.HandleFunc("POST /admin/api/logout", a.withSession(a.logOut))
	return safeHeaders(a.ifOpen(a.fromThePage(mux)))
}

// release is the name of the directory of the program in a directory `releases`.
func release() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	directory := filepath.Dir(exe)
	if filepath.Base(filepath.Dir(directory)) != "releases" {
		return ""
	}
	return filepath.Base(directory)
}

func safeHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for name, value := range map[string]string{
			"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src data:; " +
				"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
			"Cache-Control":                "no-store",
			"Cross-Origin-Opener-Policy":   "same-origin",
			"Cross-Origin-Resource-Policy": "same-origin",
			"Referrer-Policy":              "same-origin",
			"Strict-Transport-Security":    "max-age=31536000",
			"X-Content-Type-Options":       "nosniff",
			"X-Frame-Options":              "DENY",
			"X-Robots-Tag":                 "noindex",
		} {
			w.Header().Set(name, value)
		}
		next.ServeHTTP(w, r)
	})
}

func (a *admin) ifOpen(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		open, err := a.store.AdminOpen()
		switch {
		case err != nil:
			a.broken(w, err)
		case !open:
			w.WriteHeader(http.StatusNotFound)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// fromThePage lets a change through only if it comes from a page of this very address:
// for the cookie, the other sites on the user's domain count as the same site.
func (a *admin) fromThePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead && address(r) == "" {
			a.log.Warn("refused a request to the admin page from another site")
			fail(w, http.StatusForbidden, "请求不是从这个页面发出的")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

// address is that of the relay for the devices, if the request comes from a page of it,
// or "". Without encryption only on this computer.
func address(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	switch origin := r.Header.Get("Origin"); {
	case origin == "https://"+r.Host:
		return "wss://" + r.Host
	case origin == "http://"+r.Host && host == "127.0.0.1":
		return "ws://" + r.Host
	}
	return ""
}

func (a *admin) withSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, token := range tokens(r) {
			found, err := a.store.HasSession(token)
			if err != nil {
				a.broken(w, err)
				return
			}
			if found {
				next(w, r)
				return
			}
		}
		fail(w, http.StatusUnauthorized, "请先登录")
	}
}

func tokens(r *http.Request) []string {
	var out []string
	for _, cookie := range r.CookiesNamed(cookieName) {
		out = append(out, cookie.Value)
	}
	return out[:min(len(out), 4)]
}

func setSession(w http.ResponseWriter, token string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: token, Path: "/", MaxAge: seconds, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func (a *admin) logIn(w http.ResponseWriter, r *http.Request) {
	var login struct {
		Password string `json:"password"`
	}
	if !read(w, r, &login) {
		return
	}
	source, known := failures.Source(r)
	if !known {
		source = netip.IPv4Unspecified()
	}
	if a.failures.Blocks(source, time.Now()) {
		a.log.Warn("refused a login after too many wrong passwords from its address")
		fail(w, http.StatusTooManyRequests, "密码错了太多次，过两分钟再试")
		return
	}
	token, err := a.store.LogIn(login.Password)
	if err != nil {
		a.broken(w, err)
		return
	}
	if token == "" {
		a.failures.Add(source, time.Now())
		a.log.Warn("wrong password for the admin page")
		fail(w, http.StatusUnauthorized, "密码不对")
		return
	}
	a.failures.Forget(source)
	a.log.Info("login to the admin page")
	setSession(w, token, int(store.SessionTime/time.Second))
	answer(w, http.StatusOK, struct{}{})
}

func (a *admin) logOut(w http.ResponseWriter, r *http.Request) {
	for _, token := range tokens(r) {
		if err := a.store.LogOut(token); err != nil {
			a.broken(w, err)
			return
		}
	}
	setSession(w, "", -1)
	answer(w, http.StatusOK, struct{}{})
}

func (a *admin) state(w http.ResponseWriter, _ *http.Request) {
	type shown struct {
		store.Device
		Online bool `json:"online"`
	}
	registered, err := a.store.Devices()
	if err != nil {
		a.broken(w, err)
		return
	}
	online, devices := a.relay.Online(), []shown{}
	for _, d := range registered {
		devices = append(devices, shown{d, d.RevokedAt == nil && online[d.ID]})
	}
	answer(w, http.StatusOK, map[string]any{
		"now": time.Now().Unix(), "started_at": a.started.Unix(), "version": a.version, "release": a.release, "devices": devices,
	})
}

// addDevice answers with the pairing code, which nobody can get a second time.
func (a *admin) addDevice(w http.ResponseWriter, r *http.Request) {
	var wanted struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if !read(w, r, &wanted) {
		return
	}
	if wanted.Kind != store.Host && wanted.Kind != store.Phone {
		fail(w, http.StatusBadRequest, "要选是手机还是电脑")
		return
	}
	device, token, err := a.store.AddDevice(wanted.Name, wanted.Kind)
	switch {
	case errors.Is(err, store.ErrName):
		fail(w, http.StatusBadRequest, fmt.Sprintf("名字要有 1 到 %d 个字", store.LongestName))
		return
	case errors.Is(err, store.ErrTaken):
		fail(w, http.StatusConflict, "已经有一台设备叫这个名字")
		return
	case err != nil:
		a.broken(w, err)
		return
	}
	a.log.Info("device added on the admin page", "device", device.ID, "kind", device.Kind)
	code := pair.Code(address(r), token, device.Name)
	answer(w, http.StatusOK, map[string]any{"id": device.ID, "name": device.Name, "pair": code, "qr": qrCode(code)})
}

// qrCode is the size, and the dark squares as the path of an SVG.
func qrCode(text string) map[string]any {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil
	}
	var path strings.Builder
	for y := range code.Size {
		for x := range code.Size {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	return map[string]any{"size": code.Size, "path": path.String()}
}

func (a *admin) revokeDevice(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	err := a.store.Revoke(id)
	if errors.Is(err, store.ErrNoDevice) {
		fail(w, http.StatusNotFound, "没有这台设备，或者已经作废了")
		return
	}
	if err != nil {
		a.broken(w, err)
		return
	}
	a.relay.EndRevoked()
	a.log.Info("device revoked on the admin page", "device", id)
	answer(w, http.StatusOK, struct{}{})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if json.NewDecoder(r.Body).Decode(into) != nil {
		fail(w, http.StatusBadRequest, "看不懂这个请求")
		return false
	}
	return true
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func fail(w http.ResponseWriter, status int, why string) {
	answer(w, status, map[string]string{"error": why})
}

func (a *admin) broken(w http.ResponseWriter, err error) {
	a.log.Error("the admin page got no answer from the database", "error", err)
	fail(w, http.StatusServiceUnavailable, "中枢的数据库现在读写不了")
}
