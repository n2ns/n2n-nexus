package relay_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nexus/host/internal/config"
	"nexus/host/internal/host"
	"nexus/host/internal/protocol"
	"nexus/host/internal/relay"
	"nexus/link"
)

const (
	token   = "the-secret-token"
	patient = 10 * time.Second
)

// fakeRelay accepts the host as the relay does. The tests play the devices.
type fakeRelay struct {
	t      *testing.T
	server *httptest.Server
	tries  atomic.Int32
	// answer, when not 0, refuses the host with this HTTP status.
	answer atomic.Int32
	hosts  chan *hostConn
	// from has the address that each try came from.
	from sync.Map
}

func startRelay(t *testing.T, listener net.Listener) *fakeRelay {
	r := &fakeRelay{t: t, hosts: make(chan *hostConn, 100)}
	r.server = httptest.NewUnstartedServer(http.HandlerFunc(r.serve))
	if listener != nil {
		r.server.Listener.Close()
		r.server.Listener = listener
	}
	r.server.Start()
	t.Cleanup(r.server.Close)
	return r
}

func (r *fakeRelay) serve(w http.ResponseWriter, req *http.Request) {
	r.tries.Add(1)
	r.from.Store(req.RemoteAddr, true)
	if status := r.answer.Load(); status != 0 {
		w.Header().Set("Location", "/elsewhere")
		w.WriteHeader(int(status))
		return
	}
	if req.URL.Path != "/api/host" || req.Header.Get("Authorization") != "Bearer "+token {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	ws, err := websocket.Accept(w, req, nil)
	if err != nil {
		return
	}
	c := &hostConn{t: r.t, Conn: link.New(context.Background(), ws), first: make(chan link.Host, 1), ended: make(chan struct{}),
		pairs: make(chan link.Pair, 1000), devices: make(chan []link.Device, 1000), later: make(chan link.Later, 1000), closed: make(chan int64, 1000), frames: map[int64]chan json.RawMessage{}}
	greeted := false
	_ = c.Run(false, func(raw []byte) error {
		var m link.Message
		if err := json.Unmarshal(raw, &m); err != nil {
			r.t.Errorf("the host sent %s", raw)
			return err
		}
		switch {
		case !greeted:
			greeted = true
			if m.Host == nil {
				return errors.New("missing host greeting")
			}
			c.first <- *m.Host
			r.hosts <- c
		case m.On != 0:
			c.framesOf(m.On) <- m.Frame
		case m.Close != 0:
			c.closed <- m.Close
		case m.Later != nil:
			c.later <- *m.Later
		case m.Pair != nil:
			c.pairs <- *m.Pair
		case m.Devices != nil:
			c.devices <- m.Devices
		}
		return nil
	})
	close(c.ended)
}

// host waits for the next connection of the host.
func (r *fakeRelay) host() *hostConn {
	r.t.Helper()
	return get(r.t, r.hosts, "a connection of the host")
}

type hostConn struct {
	*link.Conn
	t       *testing.T
	first   chan link.Host
	ended   chan struct{}
	later   chan link.Later
	devices chan []link.Device
	pairs   chan link.Pair
	closed  chan int64
	mu      sync.Mutex
	frames  map[int64]chan json.RawMessage
}

func (c *hostConn) framesOf(channel int64) chan json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.frames[channel] == nil {
		c.frames[channel] = make(chan json.RawMessage, 1000)
	}
	return c.frames[channel]
}

func (c *hostConn) drop() { c.End(errors.New("dropped by the test")) }

// device is one that is connected to the relay, on a channel of its own.
type device struct {
	*hostConn
	channel, id int64
	session     string
}

// open connects a device. Its first frame tells the contract version of the host, but not the name of the host's computer.
func (c *hostConn) open(channel int64, name, session string) *device {
	c.t.Helper()
	contract, err := protocol.Load()
	if err != nil {
		c.t.Fatal(err)
	}
	_ = c.Send(link.Message{Open: channel, Device: name})
	d := &device{hostConn: c, channel: channel, session: session}
	if first := d.next(); len(first) != 1 || first["contractVersion"] != float64(contract.Version) {
		c.t.Fatalf("the first frame on channel %d is %v, want contract version %d", channel, first, contract.Version)
	}
	return d
}

func (d *device) send(frame any) {
	raw, _ := json.Marshal(frame)
	_ = d.Send(link.Message{On: d.channel, Frame: raw})
}

func (d *device) next() map[string]any {
	d.t.Helper()
	var frame map[string]any
	_ = json.Unmarshal(get(d.t, d.framesOf(d.channel), fmt.Sprintf("a frame on channel %d", d.channel)), &frame)
	return frame
}

// ask sends a request and returns the body of its answer, the next frame.
func (d *device) ask(frame map[string]any) map[string]any {
	d.t.Helper()
	d.id++
	frame["id"] = d.id
	d.send(frame)
	answer := d.next()
	if answer["id"] != float64(d.id) || answer["status"] != float64(200) {
		d.t.Fatalf("answer to %v: %v", frame, answer)
	}
	return answer["body"].(map[string]any)
}

func event(client, session, name string, extra map[string]any) map[string]any {
	input := map[string]any{"hook_event_name": name, "session_id": session, "cwd": "/x",
		"machine": map[string]any{"hostname": "box", "platform": "linux", "environment": "", "utcOffset": 0}}
	for k, v := range extra {
		input[k] = v
	}
	return map[string]any{"client": client, "input": input}
}

func (d *device) hook(name string, extra map[string]any) map[string]any {
	d.t.Helper()
	output, _ := d.ask(map[string]any{"hook": event("web", d.session, name, extra)})["output"].(map[string]any)
	return output
}

func call(client, session, tool string, args map[string]any) map[string]any {
	return map[string]any{"tool": tool, "args": args, "caller": map[string]any{"client": client, "sessionId": session}}
}

func get[T any](t *testing.T, from chan T, what string) T {
	t.Helper()
	select {
	case v := <-from:
		return v
	case <-time.After(patient):
		t.Fatalf("waited in vain for %s", what)
		panic("unreachable")
	}
}

func until(t *testing.T, what string, holds func() bool) {
	t.Helper()
	for end := time.Now().Add(patient); !holds(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("waited in vain until %s", what)
		}
	}
}

// lines is the log of a host.
type lines struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// nexus is a host that runs, reached over HTTP like the programs of the computer do.
type nexus struct {
	t    *testing.T
	dir  string
	base string
	log  lines
}

func startHost(t *testing.T, dir string, change func(*config.Settings)) *nexus {
	n := &nexus{t: t, dir: dir}
	settings := config.Defaults()
	settings.Port = 0
	if change != nil {
		change(&settings)
	}
	h, err := host.Start(host.Options{Version: "test", DataDir: dir, Settings: settings, Logger: log.New(&n.log, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.Stop()
		if text := n.log.String(); strings.Contains(text, token) {
			t.Errorf("the log holds the token:\n%s", text)
		}
	})
	n.base = "http://" + h.Addr.String()
	return n
}

func (n *nexus) pair(address, token string) {
	n.t.Helper()
	if err := relay.Save(n.dir, relay.Pairing{URL: "ws" + strings.TrimPrefix(address, "http"), Token: token, Name: "home"}); err != nil {
		n.t.Fatal(err)
	}
}

func (n *nexus) post(path string, body any) map[string]any {
	n.t.Helper()
	raw, _ := json.Marshal(body)
	res, err := http.Post(n.base+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		n.t.Fatal(err)
	}
	defer res.Body.Close()
	var answer map[string]any
	_ = json.NewDecoder(res.Body).Decode(&answer)
	if res.StatusCode != 200 {
		n.t.Fatalf("%s %s: %d %v", path, raw, res.StatusCode, answer)
	}
	return answer
}

// start brings a conversation of the computer online, which the tests call by tool.
func (n *nexus) start(session string) {
	n.post("/api/hook", event("codex", session, "SessionStart", nil))
}

func (n *nexus) tool(session, tool string, args map[string]any) map[string]any {
	n.t.Helper()
	return n.post("/api/tools/call", call("codex", session, tool, args))["result"].(map[string]any)
}

func (n *nexus) status(id string) string {
	n.t.Helper()
	answer := n.tool("pc", "peers", map[string]any{})
	for _, s := range append(answer["peers"].([]any), answer["self"]) {
		if s := s.(map[string]any); s["id"] == id {
			return s["status"].(string)
		}
	}
	return "unknown"
}

func (n *nexus) hostID() any {
	n.t.Helper()
	res, err := http.Get(n.base + "/health")
	if err != nil {
		n.t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	_ = json.NewDecoder(res.Body).Decode(&body)
	return body["hostId"]
}

func (n *nexus) state() string {
	all, err := relay.Load(n.dir)
	if err != nil || len(all) == 0 {
		return ""
	}
	state, err := relay.LoadState(n.dir, all[0])
	if err != nil || state == nil {
		return ""
	}
	return state.State
}

func paired(t *testing.T, change func(*config.Settings)) (*nexus, *fakeRelay, *hostConn) {
	r := startRelay(t, nil)
	n := startHost(t, t.TempDir(), change)
	n.pair(r.server.URL, token)
	return n, r, r.host()
}

func TestHostNamesItselfAndCarriesSeveralDevices(t *testing.T) {
	n, _, c := paired(t, nil)
	if id := get(t, c.first, "the hostId"); id.ID == "" || id.ID != n.hostID() || id.Name == "" {
		t.Fatalf("the host said %q, GET /health %v", id, n.hostID())
	}
	n.start("pc")
	const count = 5
	devices := make([]*device, count)
	for i := range devices {
		devices[i] = c.open(int64(i+1), fmt.Sprintf("phone %d", i), fmt.Sprintf("s%d", i))
	}
	var all sync.WaitGroup
	for _, d := range devices {
		all.Go(func() {
			d.hook("SessionStart", nil)
			for range 20 {
				d.ask(map[string]any{"call": call("web", d.session, "peers", map[string]any{})})
			}
			d.ask(map[string]any{"data": map[string]any{"module": "notes", "op": "watch", "key": ""}})
		})
	}
	all.Wait()
	if t.Failed() {
		return
	}
	for i := range devices {
		if got := n.status(fmt.Sprintf("web:s%d", i)); got != "working" && got != "idle" {
			t.Errorf("device %d is %s", i, got)
		}
	}

	// A frame that is no object ends the channel of that device and no other.
	devices[0].send("nonsense")
	if closed := get(t, c.closed, "the end of the channel"); closed != 1 {
		t.Fatalf("channel %d ended", closed)
	}
	devices[0].send(map[string]any{"beat": true}) // too late, ignored
	devices[1].send(map[string]any{"id": 99, "data": map[string]any{"module": "notes", "op": "put", "key": "a", "value": "<b>"}})
	for _, d := range devices[1:] {
		changed, _ := d.next()["changed"].(map[string]any)
		if changed["key"] != "a" || changed["value"] != "<b>" {
			t.Fatalf("the watching device on channel %d got %v", d.channel, changed)
		}
	}
	if len(c.framesOf(1)) != 0 {
		t.Fatal("a closed channel still gets frames")
	}
}

func TestClosedChannelEndsItsWaitsAndTheMessageComesAgain(t *testing.T) {
	n, _, c := paired(t, nil)
	n.start("pc")
	phone := c.open(1, "phone", "p")
	phone.hook("SessionStart", nil)
	stop := map[string]any{"stop_hook_active": true}
	phone.hook("Stop", stop)
	wait := map[string]any{"id": 50, "hook": event("web", "p", "BackgroundWait", nil)}
	phone.send(wait)
	until(t, "the phone listens", func() bool { return n.status("web:p") == "listening" })
	_ = c.Send(link.Message{Close: 1})
	until(t, "its wait ended", func() bool { return n.status("web:p") != "listening" })
	if status := n.status("web:p"); status == "offline" {
		t.Fatal("the session is offline at once, not after a minute")
	}

	// Taken by a wait, but the channel ends before the phone confirms it.
	phone = c.open(2, "phone", "p")
	phone.send(wait)
	until(t, "the phone listens again", func() bool { return n.status("web:p") == "listening" })
	sent := n.tool("pc", "send", map[string]any{"to": "web:p", "text": "hello"})
	woken := func() map[string]any {
		t.Helper()
		body := phone.next()["body"].(map[string]any)
		return body["output"].(map[string]any)
	}
	if ids := fmt.Sprint(woken()["messageIds"]); ids != fmt.Sprint([]any{sent["messageId"]}) {
		t.Fatalf("woken with %s", ids)
	}
	_ = c.Send(link.Message{Close: 2})
	until(t, "the wake is undone", func() bool { return strings.Contains(n.log.String(), "was not delivered") })
	phone = c.open(3, "phone", "p")
	phone.send(wait)
	again := woken()
	if ids := fmt.Sprint(again["messageIds"]); ids != fmt.Sprint([]any{sent["messageId"]}) {
		t.Fatalf("woken again with %s", ids)
	}
	phone.hook("WakeResult", map[string]any{"dispatch_id": again["dispatchId"], "ok": true})
}

func TestHostConnectsAgainAndDoesALaterCallOnce(t *testing.T) {
	n, r, c := paired(t, nil)
	first := get(t, c.first, "the hostId")
	n.start("pc")
	phone := c.open(1, "phone", "p")
	phone.hook("SessionStart", nil)
	phone.send(map[string]any{"id": 9, "hook": event("web", "p", "BackgroundWait", nil)})
	until(t, "the phone listens", func() bool { return n.status("web:p") == "listening" })

	args := map[string]any{"to": "codex:pc", "brief": "Open the folder", "requestId": "r1"}
	raw, _ := json.Marshal(call("web", "p", "assign_task", args))
	later := link.Message{Later: &link.Later{Device: "phone", RequestID: "r1", Call: raw}}
	taskOf := func(l link.Later) any {
		t.Helper()
		var body struct {
			OK     bool
			Result map[string]any
		}
		if err := json.Unmarshal(l.Body, &body); err != nil || l.Status != 200 || !body.OK || l.Device != "phone" || l.RequestID != "r1" {
			t.Fatalf("answered with %+v %s", l, l.Body)
		}
		return body.Result["taskId"]
	}
	var task any
	for round := range 5 {
		// Handed over twice, and each time the relay loses the answer with the connection.
		_ = c.Send(later)
		_ = c.Send(later)
		one, two := taskOf(get(t, c.later, "an answer")), taskOf(get(t, c.later, "an answer"))
		if round == 0 {
			task = one
		}
		if one != task || two != task {
			t.Fatalf("round %d: tasks %v and %v, want %v", round, one, two, task)
		}
		_ = c.Send(later) // perhaps interrupted
		c.drop()
		c = r.host()
		if id := get(t, c.first, "the hostId"); id != first {
			t.Fatalf("the host is now %q, was %q", id, first)
		}
	}
	if status := n.status("web:p"); status == "listening" {
		t.Fatal("the wait outlived its connection")
	}
	// The same request on a direct link, or on a channel, finds the task too.
	direct := n.post("/api/tools/call", call("web", "p", "assign_task", args))["result"].(map[string]any)
	phone = c.open(1, "phone", "p")
	channel := phone.ask(map[string]any{"call": call("web", "p", "assign_task", args)})["result"].(map[string]any)
	if direct["taskId"] != task || channel["taskId"] != task {
		t.Fatalf("tasks %v and %v, want %v", direct["taskId"], channel["taskId"], task)
	}
	if count := n.tool("pc", "list_tasks", map[string]any{})["count"]; count != float64(1) {
		t.Fatalf("%v tasks", count)
	}
}

func TestLaterCallsKeepTheirOrderAndAreNotRefusedByTheLimits(t *testing.T) {
	n, _, c := paired(t, func(s *config.Settings) { s.RateLimit, s.RateBurst = 10, 2 })
	n.start("pc")
	phone := c.open(1, "phone", "p")
	phone.hook("SessionStart", nil)
	const count = 8
	for i := range count {
		raw, _ := json.Marshal(call("web", "p", "assign_task", map[string]any{"to": "codex:pc", "brief": fmt.Sprintf("work %d", i), "requestId": fmt.Sprint(i)}))
		_ = c.Send(link.Message{Later: &link.Later{Device: "phone", RequestID: fmt.Sprint(i), Call: raw}})
	}
	for i := range count {
		if l := get(t, c.later, "an answer"); l.Status != 200 || l.RequestID != fmt.Sprint(i) {
			t.Fatalf("answer %d: %s %d %s", i, l.RequestID, l.Status, l.Body)
		}
	}
	// What cannot be done is answered too, or the relay would keep it for ever.
	for bad, status := range map[string]int{`{"tool":"no_such_tool"}`: 404, `[]`: 400, ``: 400} {
		_ = c.Send(link.Message{Later: &link.Later{Device: "phone", RequestID: "bad", Call: json.RawMessage(bad)}})
		if l := get(t, c.later, "an answer"); l.Status != status || !strings.Contains(string(l.Body), `"ok":false`) {
			t.Fatalf("%q: %d %s, want %d", bad, l.Status, l.Body, status)
		}
	}
}

func TestRunningHostFollowsThePairing(t *testing.T) {
	n, r, c := paired(t, nil)
	until(t, "the state is connected", func() bool { return n.state() == relay.Connected })
	if had, err := relay.Remove(n.dir, ""); !had || err != nil {
		t.Fatal(had, err)
	}
	get(t, c.ended, "the end of the connection")

	// A token that the relay does not know: said once, and not tried again soon.
	tries := r.tries.Load()
	n.pair(r.server.URL, "wrong-token")
	until(t, "the state is rejected", func() bool { return n.state() == relay.Rejected })
	time.Sleep(200 * time.Millisecond)
	if got := r.tries.Load() - tries; got != 1 {
		t.Fatalf("%d tries with a wrong token", got)
	}
	if text := n.log.String(); !strings.Contains(text, "does not accept") || strings.Contains(text, "wrong-token") {
		t.Fatalf("log:\n%s", text)
	}
	n.pair(r.server.URL, token)
	r.host()

	// Another relay takes the place of the first.
	if had, err := relay.Remove(n.dir, "ws"+strings.TrimPrefix(r.server.URL, "http")); !had || err != nil {
		t.Fatal(had, err)
	}
	other := startRelay(t, nil)
	n.pair(other.server.URL, token)
	c = other.host()

	// A redirect is not followed: the token stays with the address of the pairing.
	other.answer.Store(http.StatusFound)
	tries = other.tries.Load()
	c.drop()
	until(t, "it tried several times", func() bool { return other.tries.Load() >= tries+3 })
	until(t, "the state is disconnected", func() bool { return n.state() == relay.Disconnected })
	other.answer.Store(0)
	other.host()
	until(t, "the state is connected again", func() bool { return n.state() == relay.Connected })
}

// The name of the relay can lead to another server at any time, and only a new connection finds it.
func TestEveryTryLooksUpTheRelayAgain(t *testing.T) {
	_, r, c := paired(t, nil)
	r.answer.Store(http.StatusBadGateway)
	before := r.tries.Load()
	c.drop()
	until(t, "it tried several times", func() bool { return r.tries.Load() >= before+3 })
	connections := int32(0)
	r.from.Range(func(any, any) bool { connections++; return true })
	if tries := r.tries.Load(); connections < before+3 {
		t.Fatalf("%d tries over %d connections", tries, connections)
	}
}

func TestHostWorksWithoutItsRelay(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	dir := t.TempDir()
	if err := relay.Save(dir, relay.Pairing{URL: "ws://" + address, Token: token}); err != nil {
		t.Fatal(err)
	}
	n := startHost(t, dir, nil)
	until(t, "the state is disconnected", func() bool { return n.state() == relay.Disconnected })
	n.start("pc")
	if status := n.status("codex:pc"); status == "offline" || status == "unknown" {
		t.Fatalf("the session is %s", status)
	}
	if listener, err = net.Listen("tcp", address); err != nil {
		t.Skipf("the port was taken meanwhile: %v", err)
	}
	startRelay(t, listener).host()
}

func TestSeveralRelaysAtOnce(t *testing.T) {
	n, main, c := paired(t, nil)
	n.start("pc")
	backup := startRelay(t, nil)
	n.pair(backup.server.URL, token)
	b := backup.host()
	select {
	case <-c.ended:
		t.Fatal("a second pairing ended the connection to the first relay")
	default:
	}

	// The phone learns both addresses, on a direct link just the same.
	phone := b.open(1, "phone", "p")
	want := fmt.Sprint([]any{"ws" + strings.TrimPrefix(main.server.URL, "http"), "ws" + strings.TrimPrefix(backup.server.URL, "http")})
	if got := fmt.Sprint(phone.ask(map[string]any{"relays": true})["relays"]); got != want {
		t.Fatalf("relays %s, want %s", got, want)
	}

	// The same call over both is done once.
	phone.hook("SessionStart", nil)
	raw, _ := json.Marshal(call("web", "p", "assign_task", map[string]any{"to": "codex:pc", "brief": "Open the folder", "requestId": "r1"}))
	for _, conn := range []*hostConn{c, b} {
		_ = conn.Send(link.Message{Later: &link.Later{Device: "phone", RequestID: "r1", Call: raw}})
	}
	for _, conn := range []*hostConn{c, b} {
		if l := get(t, conn.later, "an answer"); l.Status != 200 {
			t.Fatalf("%d %s", l.Status, l.Body)
		}
	}
	if count := n.tool("pc", "list_tasks", map[string]any{})["count"]; count != float64(1) {
		t.Fatalf("%v tasks", count)
	}

	// One relay goes, the other stays.
	c.drop()
	c = main.host()
	phone.ask(map[string]any{"tools": true})
}

func TestDevicesOfOneRelayComeToTheOther(t *testing.T) {
	n, _, c := paired(t, nil)
	backup := startRelay(t, nil)
	n.pair(backup.server.URL, token)
	b := backup.host()
	raw, err := os.ReadFile("../../../link/messages/devices.json")
	if err != nil {
		t.Fatal(err)
	}
	var sample link.Message
	if err := json.Unmarshal(raw, &sample); err != nil || len(sample.Devices) != 2 {
		t.Fatalf("devices sample: %v", err)
	}
	one, two := sample.Devices[1], sample.Devices[0]
	revoked := one.RevokedAt
	one.RevokedAt = nil
	_ = c.Send(link.Message{Devices: []link.Device{one}})
	_ = b.Send(link.Message{Devices: []link.Device{}})
	if got := get(t, b.devices, "the phone of the first"); len(got) != 1 || got[0] != one {
		t.Fatalf("%+v", got)
	}
	_ = b.Send(link.Message{Devices: []link.Device{one, two}})
	if got := get(t, c.devices, "the phone of the second"); len(got) != 1 || got[0] != two {
		t.Fatalf("%+v", got)
	}
	// Revoked while the other relay is away.
	b.drop()
	one.RevokedAt = revoked
	_ = c.Send(link.Message{Devices: []link.Device{one, two}})
	b = backup.host()
	old := one
	old.RevokedAt = nil
	_ = b.Send(link.Message{Devices: []link.Device{old, two}})
	if got := get(t, b.devices, "the revocation"); len(got) != 1 || got[0].Token != one.Token || got[0].RevokedAt == nil {
		t.Fatalf("%+v", got)
	}
	if len(c.devices) != 0 {
		t.Fatalf("the first relay is told again: %+v", <-c.devices)
	}
}

// A phone behind the relay watches the tasks: those that conversations of the
// computer change and those that a phone leaves at the relay.
func TestPairingRegistersThePhoneAtTheRelay(t *testing.T) {
	n, r, c := paired(t, nil)
	_ = c.Send(link.Message{Devices: []link.Device{}})
	// The relay takes the phone and says so.
	take := func() link.Device {
		t.Helper()
		phone := get(t, c.devices, "the registration of the phone")[0]
		_ = c.Send(link.Message{Devices: []link.Device{phone}})
		return phone
	}
	type answer = map[string]any
	ask := func() chan answer {
		done := make(chan answer, 1)
		go func() { done <- n.post("/api/pairing", answer{}) }()
		return done
	}
	reply := ask()
	phone := take()
	p := get(t, reply, "the pairing")
	secret := p["token"].(string)
	if sum := sha256.Sum256([]byte(secret)); p["url"] != "ws"+strings.TrimPrefix(r.server.URL, "http") || hex.EncodeToString(sum[:]) != phone.Token || p["problem"] != "" {
		t.Fatalf("the pairing does not fit the registration: %v", p["problem"])
	}
	if again := get(t, ask(), "the pairing again"); again["token"] != secret || again["short"] != p["short"] {
		t.Fatal("the code changed before a phone took it")
	}
	// A phone away from home gives the short code to the relay.
	for _, want := range []bool{true, false} {
		_ = c.Send(link.Message{Pair: &link.Pair{ID: "q", Code: p["short"].(string)}})
		got := get(t, c.pairs, "the answer to the short code")
		if got.ID != "q" || got.Link == nil || strings.Contains(*got.Link, "&token="+secret) != want {
			t.Fatal("wrong answer to the short code")
		}
	}
	d := c.open(1, "phone", "p")
	d.ask(map[string]any{"paired": phone.Token})
	reply = ask()
	if take().Token == phone.Token || get(t, reply, "the next pairing")["token"] == secret {
		t.Fatal("the next phone gets the same token")
	}
	if strings.Contains(n.log.String(), secret) {
		t.Fatal("the token is in the log")
	}
}

func TestPhoneWatchesTasks(t *testing.T) {
	n, _, c := paired(t, nil)
	n.start("pc")
	n.start("worker")
	phone := c.open(1, "phone", "chat")
	phone.hook("SessionStart", nil)
	if tasks := phone.ask(map[string]any{"watchTasks": map[string]any{"limit": 10}})["tasks"].([]any); len(tasks) != 0 {
		t.Fatalf("snapshot %v", tasks)
	}
	// change returns the one task of the next delta, which is as list_tasks shows it.
	change := func() map[string]any {
		t.Helper()
		frame := phone.next()
		delta, _ := frame["taskDelta"].(map[string]any)
		if delta == nil || len(delta["upsert"].([]any)) != 1 || len(delta["removed"].([]any)) != 0 {
			t.Fatalf("delta %v", frame)
		}
		task := delta["upsert"].([]any)[0].(map[string]any)
		for _, listed := range n.tool("pc", "list_tasks", map[string]any{})["tasks"].([]any) {
			if listed.(map[string]any)["id"] == task["id"] {
				if fmt.Sprint(listed) != fmt.Sprint(task) {
					t.Fatalf("pushed %v, listed %v", task, listed)
				}
				return task
			}
		}
		t.Fatalf("%v is not listed", task)
		return nil
	}
	dispatch := func(task map[string]any) map[string]any { return task["dispatch"].(map[string]any) }

	given := n.tool("pc", "assign_task", map[string]any{"to": "codex:worker", "brief": "check it"})
	if task := change(); task["id"] != given["taskId"] || dispatch(task)["status"] != "assigned" || dispatch(task)["assigneeId"] != "codex:worker" {
		t.Fatalf("assigned %v", task)
	}
	report := func(status string, revision int) {
		n.tool("worker", "report_task", map[string]any{"taskId": given["taskId"], "dispatchId": given["dispatchId"], "status": status, "report": "it is " + status, "expectedRevision": revision})
	}
	report("accepted", 0)
	if task := change(); task["status"] != "running" || dispatch(task)["status"] != "accepted" {
		t.Fatalf("accepted %v", task)
	}
	// The list shows the present title of the owner.
	n.tool("pc", "set_profile", map[string]any{"title": "lead"})
	if task := change(); dispatch(task)["ownerName"] != "lead" {
		t.Fatalf("renamed %v", task)
	}
	report("completed", 1)
	if task := change(); task["status"] != "completed" || dispatch(task)["report"] != "it is completed" {
		t.Fatalf("completed %v", task)
	}

	raw, _ := json.Marshal(call("web", "chat", "assign_task", map[string]any{"to": "codex:worker", "brief": "from the phone", "requestId": "r"}))
	_ = c.Send(link.Message{Later: &link.Later{Device: "phone", RequestID: "r", Call: raw}})
	left := change()
	if dispatch(left)["brief"] != "from the phone" || dispatch(left)["ownerId"] != "web:chat" {
		t.Fatalf("left at the relay %v", left)
	}
	// On the same link the answer to a call can come before or after its delta.
	phone.send(map[string]any{"id": 99, "call": call("web", "chat", "cancel_task", map[string]any{"taskId": left["id"]})})
	for answered, cancelled := false, false; !answered || !cancelled; {
		frame := phone.next()
		if delta, _ := frame["taskDelta"].(map[string]any); delta != nil {
			cancelled = delta["upsert"].([]any)[0].(map[string]any)["status"] == "cancelled"
		} else {
			answered = frame["id"] == 99.0 && frame["status"] == 200.0
		}
	}
}
