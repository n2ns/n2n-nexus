//go:build !darwin || cgo

package tray

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/service"
)

// answer serves /health as a host of version v on the port of s until the returned function is called.
func answer(t *testing.T, s config.Settings, v string) (stop func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", service.HealthAddr(s.Host, s.Port))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, `{"ok":true,"service":"n2n-nexus","version":"%s","sessions":{"online":1}}`, v)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return func() { _ = srv.Close() }
}

func newTestApp(t *testing.T, dir string) (a *app, trayLog func() string) {
	t.Helper()
	logDir := t.TempDir()
	a, logs := newApp(Options{Version: "test", DataDir: dir, LogDir: logDir})
	a.t = chinese
	a.mu.Lock()
	t.Cleanup(func() {
		a.stopHost()
		a.mu.Unlock()
		_ = logs.Close()
	})
	return a, func() string {
		raw, _ := os.ReadFile(filepath.Join(logDir, "tray.log"))
		return string(raw)
	}
}

// The host this tray controlled is gone and nobody holds the lock (the other
// tray was closed, the service was uninstalled): Restart runs the host here.
func TestRestartStartsTheHostWhenNobodyHoldsTheLock(t *testing.T) {
	dir := t.TempDir()
	s := serviceSettings(t, dir)
	lock, err := host.AcquireLock(dir, 4242, 0, host.RoleTray)
	if err != nil {
		t.Fatal(err)
	}
	stop := answer(t, s, "1.0.0")
	a, _ := newTestApp(t, dir)
	a.start()
	if a.h != nil || !a.running() || !strings.Contains(a.statusTitle(), "另一个托盘") {
		t.Fatalf("while another tray runs the host: %q %v", a.statusTitle(), a.lastErr)
	}
	stop()
	lock.Release()
	a.poll()
	if a.running() {
		t.Fatal("the closed host counts as running")
	}
	a.restartHost()
	if a.h == nil {
		t.Fatalf("restart did not start the host: %v", a.lastErr)
	}
}

// A failed start is tried again, and the same error is logged once.
func TestPollStartsTheHostOnceThePortIsFree(t *testing.T) {
	dir := t.TempDir()
	s := serviceSettings(t, dir)
	ln, err := net.Listen("tcp4", service.HealthAddr(s.Host, s.Port))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(c, "not a host\r\n")
			_ = c.Close()
		}
	}()
	a, trayLog := newTestApp(t, dir)
	a.start()
	a.poll()
	a.poll()
	if a.h != nil || a.lastErr == nil || !strings.Contains(a.lastErr.Error(), fmt.Sprintf("端口 %d 被其他程序占用", s.Port)) {
		t.Errorf("port in use: %v", a.lastErr)
	}
	if n := strings.Count(trayLog(), fmt.Sprint(s.Port)); n != 1 {
		t.Errorf("the error was logged %d times:\n%s", n, trayLog())
	}
	_ = ln.Close()
	a.poll()
	if a.h == nil {
		t.Fatalf("the host was not started again: %v", a.lastErr)
	}
}

// A host of another data directory on the port is not this tray's.
func TestHostOfAnotherDataDirectoryIsNotControlled(t *testing.T) {
	dir := t.TempDir()
	s := serviceSettings(t, dir)
	stop := answer(t, s, "0.9.9")
	a, _ := newTestApp(t, dir)
	a.start()
	a.poll()
	if a.running() || a.lastErr == nil || !strings.Contains(a.lastErr.Error(), "被另一个 Host 占用") || !strings.Contains(a.lastErr.Error(), "0.9.9") {
		t.Fatalf("status %q, error %v", a.statusTitle(), a.lastErr)
	}
	stop()
	a.poll()
	if a.h == nil {
		t.Fatalf("the host was not started once the port was free: %v", a.lastErr)
	}
}

// Restart with a broken settings.json says so and leaves the running host alone.
func TestRestartWithBrokenSettingsKeepsTheHost(t *testing.T) {
	told, silent := make(chan string, 1), notify
	notify = func(_, msg string) { told <- msg }
	t.Cleanup(func() { notify = silent })
	dir := t.TempDir()
	serviceSettings(t, dir)
	a, _ := newTestApp(t, dir)
	a.start()
	if a.h == nil {
		t.Fatal(a.lastErr)
	}
	before := a.h
	if err := os.WriteFile(config.SettingsFile(dir), []byte(`{"port": 5x}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.restartHost()
	if a.h != before {
		t.Fatalf("the running host was stopped: %v", a.lastErr)
	}
	if msg := <-told; !strings.Contains(msg, "设置文件有误") || !strings.Contains(msg, "settings.json") {
		t.Fatalf("the user was told %q", msg)
	}
}

// A serve on another port than settings.json names holds this data directory: it is controlled there.
func TestHostOnAnotherPortIsControlled(t *testing.T) {
	dir := t.TempDir()
	serviceSettings(t, dir)
	other := config.Defaults()
	other.Port = freePort(t)
	lock, err := host.AcquireLock(dir, 4242, 0, host.RoleServe)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	addr := service.HealthAddr(other.Host, other.Port)
	if err := host.RecordListener(dir, addr, "", "1.0.0", 1, ""); err != nil {
		t.Fatal(err)
	}
	answer(t, other, "1.0.0")
	a, _ := newTestApp(t, dir)
	a.start()
	if a.external != addr || !strings.Contains(a.statusTitle(), "前台运行") {
		t.Fatalf("external %q, status %q, error %v", a.external, a.statusTitle(), a.lastErr)
	}
}

// A second tray says that one runs already and ends; quitting the first one
// stops its host although the menu loop of macOS does not call exit.
func TestRunStopsItsHostAndRefusesASecondTray(t *testing.T) {
	savedLoop, silent := runLoop, notify
	t.Cleanup(func() { runLoop, notify = savedLoop, silent })
	told := make(chan string, 1)
	notify = func(_, msg string) { told <- msg }
	dir := t.TempDir()
	serviceSettings(t, dir)
	first, _ := newTestApp(t, dir)
	first.start()
	if first.h == nil {
		t.Fatal(first.lastErr)
	}
	loops := 0
	runLoop = func(*app) { loops++ }
	o := Options{Version: "test", DataDir: dir, LogDir: t.TempDir()}
	if err := Run(o, nil); err != nil {
		t.Fatal(err)
	}
	if loops != 0 {
		t.Fatal("a second tray was opened")
	}
	if msg := <-told; msg != english.AlreadyOpen && msg != chinese.AlreadyOpen {
		t.Fatalf("the user was told %q", msg)
	}
	first.stopHost()

	runLoop = func(a *app) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.start(); a.h == nil {
			t.Fatal(a.lastErr)
		}
	}
	if err := Run(o, nil); err != nil {
		t.Fatal(err)
	}
	if info, err := host.ReadLock(dir); err != nil || info.Held {
		t.Fatalf("the host still runs after the tray ended: %+v %v", info, err)
	}
}

// Restart asks the program on disk first: one that cannot start must not cost the running host.
func TestRestartNeedsAProgramThatStarts(t *testing.T) {
	told, silent := make(chan string, 1), notify
	notify = func(_, msg string) { told <- msg }
	t.Cleanup(func() { notify = silent })
	dir := t.TempDir()
	serviceSettings(t, dir)
	a, _ := newTestApp(t, dir)
	a.o.Exe = filepath.Join(dir, "gone")
	a.start()
	if a.restartFromDisk() || a.h == nil {
		t.Fatal("relaunches a program that is not there")
	}
	if msg := <-told; !strings.Contains(msg, "gone") {
		t.Fatalf("the user was told %q", msg)
	}
}

// While the background service runs the host, the first tray opens and
// controls it, a second one ends with a notice, and a new one opens after the first.
func TestOnlyOneTrayControlsTheService(t *testing.T) {
	savedLoop, silent := runLoop, notify
	t.Cleanup(func() { runLoop, notify = savedLoop, silent })
	told := make(chan string, 1)
	notify = func(_, msg string) { told <- msg }
	dir := t.TempDir()
	fakeService(t, dir, serviceSettings(t, dir))
	opened, quit := make(chan string, 2), make(chan struct{})
	runLoop = func(a *app) {
		a.mu.Lock()
		a.start()
		title := a.statusTitle()
		a.mu.Unlock()
		opened <- title
		<-quit
	}
	o := Options{Version: "test", DataDir: dir, LogDir: t.TempDir()}
	ended := make(chan error, 3)
	run := func() { ended <- Run(o, nil) }
	go run()
	if title := <-opened; !strings.Contains(title, "svc") {
		t.Fatalf("the first tray does not control the service: %q", title)
	}
	go run()
	select {
	case <-opened:
		close(quit)
		t.Fatal("a second tray opened")
	case msg := <-told:
		if msg != english.AlreadyOpen && msg != chinese.AlreadyOpen {
			t.Fatalf("the user was told %q", msg)
		}
	}
	close(quit)
	for range 2 {
		if err := <-ended; err != nil {
			t.Fatal(err)
		}
	}
	run()
	if len(opened) != 1 {
		t.Fatal("no tray opens after the first one ended")
	}
}

// A tray whose host does not start relaunches when an updater that restored the previous version asks for it.
func TestTrayWithoutAHostRelaunchesOnRequest(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, _ := newTestApp(t, dir)
	relaunched := make(chan struct{}, 1)
	a.onUpdate = func() { relaunched <- struct{}{} }
	a.start()
	request := filepath.Join(dir, host.UpdateRestartFile)
	if err := os.WriteFile(request, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a.poll(); len(relaunched) != 0 {
		t.Fatal("relaunched for the request to another process")
	}
	if err := os.WriteFile(request, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	a.poll()
	<-relaunched
}
