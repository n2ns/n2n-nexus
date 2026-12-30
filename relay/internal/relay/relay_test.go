package relay_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nexus/link"
	"nexus/relay/internal/relay"
	"nexus/relay/internal/store"
)

const (
	patience = 10 * time.Second
	quiet    = 200 * time.Millisecond

	online  = `{"hosts":[{"id":"host-1","name":"PC","online":true}]}`
	offline = `{"hosts":[{"id":"host-1","name":"PC","online":false}]}`
	unknown = `{"hosts":[]}`
	away    = `"status":503,"body":{"ok":false,"error":"The computer is not connected to the relay"}}`
)

// world is a relay with a registered host and phone.
type world struct {
	t               *testing.T
	file            string
	store           *store.Store
	relay           *relay.Relay
	server          *httptest.Server
	host, phone     string // the tokens
	hostID, phoneID int64
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, file: filepath.Join(t.TempDir(), "relay.db")}
	w.start()
	t.Cleanup(func() { w.stop() })
	w.hostID, w.host = w.add("PC", store.Host)
	w.phoneID, w.phone = w.add("手机", store.Phone)
	return w
}

func (w *world) start() {
	var err error
	if w.store, err = store.Open(w.file); err != nil {
		w.t.Fatal(err)
	}
	w.relay = relay.New(w.store, slog.New(slog.DiscardHandler))
	mux := http.NewServeMux()
	w.relay.Register(mux)
	w.server = httptest.NewServer(mux)
}

func (w *world) stop() {
	w.relay.Close()
	w.server.Close()
	w.store.Close()
}

func (w *world) add(name, kind string) (int64, string) {
	w.t.Helper()
	device, token, err := w.store.AddDevice(name, kind)
	if err != nil {
		w.t.Fatal(err)
	}
	return device.ID, token
}

// peer is a pretended host or phone.
type peer struct {
	t   *testing.T
	ws  *websocket.Conn
	got chan string // closed when the connection has ended
	// phones are the lists of the phones that the host gets, beside everything else.
	phones chan string
}

func (w *world) dial(path, token, source string) (*websocket.Conn, int) {
	header := http.Header{"Authorization": {"Bearer " + token}}
	if source != "" {
		header.Set("X-Real-IP", source)
	}
	ctx, done := context.WithTimeout(context.Background(), patience)
	defer done()
	ws, answer, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(w.server.URL, "http")+path, &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		if answer == nil {
			w.t.Fatal(err)
		}
		return nil, answer.StatusCode
	}
	return ws, answer.StatusCode
}

func (w *world) connect(path, token string) *peer {
	w.t.Helper()
	ws, status := w.dial(path, token, "")
	if ws == nil {
		w.t.Fatalf("%s: status %d", path, status)
	}
	ws.SetReadLimit(link.MaxFrame)
	p := &peer{w.t, ws, make(chan string, 2000), make(chan string, 100)}
	go func() {
		defer close(p.got)
		for {
			_, raw, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			if strings.HasPrefix(string(raw), `{"devices":`) {
				p.phones <- string(raw)
				continue
			}
			p.got <- string(raw)
		}
	}()
	w.t.Cleanup(func() { ws.CloseNow() })
	return p
}

// hostHere connects the host and waits until the relay has it.
func (w *world) hostHere() *peer {
	w.t.Helper()
	h := w.connect("/api/host", w.host)
	h.send(`{"host":{"id":"host-1","name":"PC"}}`)
	h.beats()
	return h
}

// phoneHere connects the phone, which expects to hear this of the host.
func (w *world) phoneHere(state string) *peer {
	w.t.Helper()
	p := w.connect("/api/link?host=host-1", w.phone)
	p.want(state)
	return p
}

func (p *peer) send(text string) {
	p.t.Helper()
	ctx, done := context.WithTimeout(context.Background(), patience)
	defer done()
	if err := p.ws.Write(ctx, websocket.MessageText, []byte(text)); err != nil {
		p.t.Fatal(err)
	}
}

func (p *peer) next() string {
	p.t.Helper()
	select {
	case text, ok := <-p.got:
		if !ok {
			p.t.Fatal("the connection has ended")
		}
		return text
	case <-time.After(patience):
		p.t.Fatal("nothing came")
	}
	return ""
}

func (p *peer) want(texts ...string) {
	p.t.Helper()
	for _, text := range texts {
		if got := p.next(); !same(got, text) {
			p.t.Fatalf("got  %.300s\nwant %.300s", got, text)
		}
	}
}

func same(a, b string) bool {
	var x, y any
	return json.Unmarshal([]byte(a), &x) == nil && json.Unmarshal([]byte(b), &y) == nil && reflect.DeepEqual(x, y)
}

// beats shows that the connection is alive and nothing else has come on it.
func (p *peer) beats() {
	p.t.Helper()
	p.send(`{"beat":true}`)
	p.want(`{"beat":true}`)
}

func (p *peer) nothing() {
	p.t.Helper()
	select {
	case text, ok := <-p.got:
		p.t.Fatalf("got %.300s (open: %v)", text, ok)
	case <-time.After(quiet):
	}
}

// ended waits until the relay has ended the connection.
func (p *peer) ended() {
	p.t.Helper()
	after := time.After(patience)
	for {
		select {
		case text, ok := <-p.got:
			if !ok {
				return
			}
			p.t.Logf("before the end: %.300s", text)
		case <-after:
			p.t.Fatal("still connected")
		}
	}
}

// leave ends the connection as when the network is gone, and waits until the relay knows.
func (w *world) leave(p *peer, device int64) {
	w.t.Helper()
	p.ws.CloseNow()
	for start := time.Now(); w.relay.Online()[device]; time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > patience {
			w.t.Fatal("still online")
		}
	}
}

func later(id int, request, call string) string {
	return fmt.Sprintf(`{"id":%d,"later":{"requestId":%q,"call":%s}}`, id, request, call)
}

func kept(id int) string { return fmt.Sprintf(`{"id":%d,"status":202,"body":{"ok":true}}`, id) }

func toHost(request, call string) string {
	return fmt.Sprintf(`{"later":{"device":"手机","requestId":%q,"call":%s}}`, request, call)
}

func fromHost(request string) string {
	return fmt.Sprintf(`{"later":{"device":"手机","requestId":%q,"status":200,"body":{"ok":true,"result":%q}}}`, request, request)
}

func result(request string) string {
	return fmt.Sprintf(`{"later":{"requestId":%q,"status":200,"body":{"ok":true,"result":%q}}}`, request, request)
}

// Forwarding.

func TestEachPhoneHasItsChannel(t *testing.T) {
	w := newWorld(t)
	_, tablet := w.add("平板", store.Phone)
	h := w.hostHere()
	a := w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	b := w.connect("/api/link?host=host-1", tablet)
	b.want(online)
	h.want(`{"open":2,"device":"平板"}`)

	call := `{"id":7,"call":{"tool":"anything","args":{"text":"<a> & 字"}}}`
	b.send(call)
	h.want(`{"on":2,"frame":` + call + `}`)
	a.send(`{"id":7,"tools":true}`)
	h.want(`{"on":1,"frame":{"id":7,"tools":true}}`)
	h.send(`{"on":2,"frame":{"id":7,"status":200,"body":"for the tablet"}}`)
	h.send(`{"on":1,"frame":{"hostname":"x"}}`)
	h.send(`{"on":9,"frame":{"for":"nobody"}}`)
	a.want(`{"hostname":"x"}`)
	b.want(`{"id":7,"status":200,"body":"for the tablet"}`)
	a.nothing()

	a.ws.CloseNow()
	h.want(`{"close":1}`)
	h.send(`{"close":2}`)
	b.ended()
	h.want(`{"close":2}`)
	h.beats()
}

func TestManyFramesKeepTheirOrder(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	for i := range 500 {
		p.send(fmt.Sprintf(`{"id":%d,"tools":true}`, i+1))
	}
	for i := range 500 {
		h.want(fmt.Sprintf(`{"on":1,"frame":{"id":%d,"tools":true}}`, i+1))
	}
}

func TestBeatsAreAnsweredAndNotPassedOn(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	p.beats()
	h.beats()
	h.nothing()
	p.nothing()
}

func TestWithoutTheHostARequestFailsAtOnce(t *testing.T) {
	w := newWorld(t)
	p := w.phoneHere(unknown)
	p.send(`{"id":3,"tools":true}`)
	p.want(`{"id":3,` + away)
	p.send(later(4, "unknown", `{}`))
	p.want(`{"id":4,"status":404,"body":{"ok":false,"error":"Unknown host"}}`)

	h := w.hostHere()
	p.ended() // to register its sessions again
	p = w.phoneHere(online)
	h.want(`{"open":2,"device":"手机"}`)
	h.ws.CloseNow()
	p.want(offline)
	p.send(`{"id":4,"call":{}}`)
	p.want(`{"id":4,` + away)

	h = w.hostHere()
	p.ended()
	p = w.phoneHere(online)
	h.want(`{"open":3,"device":"手机"}`)
	p.send(`{"id":1,"tools":true}`)
	h.want(`{"on":3,"frame":{"id":1,"tools":true}}`)
}

func TestTheNewConnectionOfTheHostReplacesTheOld(t *testing.T) {
	w := newWorld(t)
	old := w.hostHere()
	p := w.phoneHere(online)
	silent := w.connect("/api/host", w.host)
	silent.nothing()
	p.beats() // a connection that has not said who it is changes nothing
	old.want(`{"open":1,"device":"手机"}`)
	old.beats()

	h := w.hostHere()
	old.ended()
	p.ended()
	p = w.phoneHere(online)
	h.want(`{"open":2,"device":"手机"}`)
	p.nothing() // the end of the old one is not the end of the host
}

func TestTheFirstMessageOfTheHostIsItsID(t *testing.T) {
	w := newWorld(t)
	for _, text := range []string{`{"beat":true}`, `{"host":{"id":"","name":"PC"}}`, `no JSON`} {
		h := w.connect("/api/host", w.host)
		h.send(text)
		h.ended()
	}
	raw, err := os.ReadFile("../../../link/messages/host.json")
	if err != nil {
		t.Fatal(err)
	}
	h := w.connect("/api/host", w.host)
	h.send(string(raw))
	h.beats()
	w.phoneHere(`{"hosts":[{"id":"0b0e7a52-2c1f-4b8e-9a37-5f3f3c1f9f10","name":"工作站","online":true}]}`)
}

func TestATooLargeMessageDoesNotEndTheConnectionOfTheHost(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.ws.SetReadLimit(link.MaxFrame)
	h.want(`{"open":1,"device":"手机"}`)
	text := func(letters int, letter string) string { return `"` + strings.Repeat(letter, letters) + `"` }

	fits := `{"id":1,"call":` + text(16<<20-100, "x") + `}`
	p.send(fits)
	h.want(`{"on":1,"frame":` + fits + `}`)
	const tooLarge = `"status":413,"body":{"ok":false,"error":"Too large for one message"}}`
	p.send(`{"id":2,"call":` + text(16<<20, "x") + `}`)
	p.want(`{"id":2,` + tooLarge)
	p.send(later(3, "a", text(16<<20, "x")))
	p.want(`{"id":3,` + tooLarge)
	// Each < stays one byte on the way.
	p.send(later(4, "b", text(16<<20-100, "<")))
	p.want(kept(4))
	h.want(toHost("b", text(16<<20-100, "<")))
	h.beats()
}

// Calls kept while the host is away.

func TestAKeptCallGoesAllTheWay(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	p.send(later(1, "a", `{"tool":"anything","args":{"n":1}}`))
	p.want(kept(1))
	h.want(toHost("a", `{"tool":"anything","args":{"n":1}}`))
	h.send(fromHost("a"))
	p.want(result("a"))
	p.send(`{"seen":"a"}`)
	p.beats()

	w.leave(p, w.phoneID)
	p = w.phoneHere(online)
	p.nothing()
	if w.waiting() != 0 {
		t.Error("something is left")
	}
}

// waiting counts what the relay keeps for the host and the phone.
func (w *world) waiting() int {
	w.t.Helper()
	count := 0
	for after := int64(0); ; count++ {
		later, seq, err := w.store.Give("host-1", after)
		if err != nil {
			w.t.Fatal(err)
		}
		if later == nil {
			break
		}
		after = seq
	}
	for after := int64(0); ; count++ {
		later, seq, err := w.store.NextAnswer("host-1", w.phoneID, after)
		if err != nil {
			w.t.Fatal(err)
		}
		if later == nil {
			return count
		}
		after = seq
	}
}

func TestCallsWaitForTheHostInTheirOrder(t *testing.T) {
	w := newWorld(t)
	w.leave(w.hostHere(), w.hostID)
	p := w.phoneHere(offline)
	for i, name := range []string{"c", "a", "b"} {
		p.send(later(i+1, name, `{}`))
		p.want(kept(i + 1))
	}
	h := w.hostGets(toHost("c", `{}`), toHost("a", `{}`), toHost("b", `{}`))
	h.nothing()
}

// hostGets connects the host, which gets these at once.
func (w *world) hostGets(texts ...string) *peer {
	w.t.Helper()
	h := w.connect("/api/host", w.host)
	h.send(`{"host":{"id":"host-1","name":"PC"}}`)
	h.want(texts...)
	return h
}

func TestThePhoneIsGoneBeforeItHears202(t *testing.T) {
	w := newWorld(t)
	h := w.hostHere()
	p := w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	p.send(later(1, "a", `{"n":1}`))
	p.ws.CloseNow()   // without reading the 202
	first := h.next() // the call, or the end of the channel if the call was lost

	p = w.phoneHere(online)
	p.send(later(1, "a", `{"n":1}`))
	p.want(kept(1))
	calls := strings.Count(first, "requestId")
	for more := true; more; {
		select {
		case text := <-h.got:
			calls += strings.Count(text, "requestId")
		case <-time.After(2 * quiet):
			more = false
		}
	}
	if calls != 1 {
		t.Fatalf("the host got the call %d times", calls)
	}
	h.send(fromHost("a"))
	p.want(result("a"))
	p.nothing()
}

func TestTheSameCallIsKeptOnce(t *testing.T) {
	w := newWorld(t)
	other, token := w.add("平板", store.Phone)
	w.leave(w.hostHere(), w.hostID)
	p := w.phoneHere(offline)
	for i := range 3 {
		p.send(later(i+1, "a", fmt.Sprintf(`{"n":%d}`, i)))
		p.want(kept(i + 1))
	}
	// Another device may use the same number.
	b := w.connect("/api/link?host=host-1", token)
	b.want(offline)
	b.send(later(1, "a", `{"other":true}`))
	b.want(kept(1))
	h := w.hostGets(toHost("a", `{"n":0}`), `{"later":{"device":"平板","requestId":"a","call":{"other":true}}}`)
	p.ended()
	b.ended()
	h.send(fromHost("a"))
	p = w.phoneHere(online)
	p.want(result("a"))
	h.want(`{"open":3,"device":"手机"}`)
	// Also after the answer, as long as the phone has not confirmed it.
	p.send(later(9, "a", `{}`))
	p.want(kept(9))
	h.nothing()
	p.nothing()
	if w.relay.Online()[other] {
		t.Error("the tablet has not come back")
	}
}

func TestTheHostIsGoneBeforeItAnswers(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	p.send(later(1, "a", `{}`))
	p.send(later(2, "b", `{}`))
	p.want(kept(1), kept(2))
	h.want(toHost("a", `{}`), toHost("b", `{}`))
	h.send(fromHost("b"))
	p.want(result("b"))
	h.ws.CloseNow()
	p.want(offline)

	// Only what has no answer comes again.
	h = w.hostGets(toHost("a", `{}`))
	h.nothing()
	h.send(fromHost("a"))
	h.send(fromHost("a"))
	p = w.phoneHere(online)
	p.want(result("b"), result("a"))
	p.nothing()
}

func TestThePhoneIsGoneBeforeItConfirms(t *testing.T) {
	w := newWorld(t)
	w.leave(w.hostHere(), w.hostID)
	p := w.phoneHere(offline)
	p.send(later(1, "a", `{}`))
	p.want(kept(1))
	w.leave(p, w.phoneID)
	h := w.hostGets(toHost("a", `{}`))
	h.send(fromHost("a"))
	h.beats()

	p = w.phoneHere(online)
	p.want(result("a"))
	w.leave(p, w.phoneID) // before it has noted it
	p = w.phoneHere(online)
	p.want(result("a"))
	p.send(`{"seen":"a"}`)
	p.beats()
	w.leave(p, w.phoneID)
	p = w.phoneHere(online)
	p.nothing()
}

func TestWhatIsKeptOutlivesTheRelay(t *testing.T) {
	w := newWorld(t)
	restart := func() {
		w.stop()
		w.start()
	}
	w.leave(w.hostHere(), w.hostID)
	p := w.phoneHere(offline)
	p.send(later(1, "a", `{"n":1}`))
	p.send(later(2, "b", `{"n":2}`))
	p.want(kept(1), kept(2))

	restart() // before the host has got them
	p.ended()
	h := w.hostGets(toHost("a", `{"n":1}`), toHost("b", `{"n":2}`))

	restart() // before the host has answered
	h.ended()
	h = w.hostGets(toHost("a", `{"n":1}`), toHost("b", `{"n":2}`))
	h.send(fromHost("a"))
	h.beats()

	restart() // before the phone has got the answer
	h = w.hostGets(toHost("b", `{"n":2}`))
	h.nothing()
	p = w.phoneHere(online)
	p.want(result("a"))
	p.send(`{"seen":"a"}`)
	p.beats()

	restart()
	p = w.phoneHere(offline)
	p.nothing()
	p.send(`{"id":5,"drop":"b"}`)
	p.want(`{"id":5,"status":409,"body":{"ok":false,"error":"The computer has got this call already"}}`)
}

func TestTheConnectionsOfADeviceAllGetTheAnswer(t *testing.T) {
	w := newWorld(t)
	h, old := w.hostHere(), w.phoneHere(online)
	p := w.phoneHere(online) // the network has changed, and nobody has noticed the end of the old one
	h.want(`{"open":1,"device":"手机"}`, `{"open":2,"device":"手机"}`)
	old.send(later(1, "a", `{}`))
	h.want(toHost("a", `{}`))
	h.send(fromHost("a"))
	p.want(result("a"))
	old.want(kept(1), result("a"))
}

func TestOnlyACallThatNoHostHasGotCanBeTakenBack(t *testing.T) {
	w := newWorld(t)
	w.leave(w.hostHere(), w.hostID)
	p := w.phoneHere(offline)
	p.send(later(1, "a", `{}`))
	p.send(later(2, "b", `{}`))
	p.want(kept(1), kept(2))
	p.send(`{"id":3,"drop":"a"}`)
	p.want(`{"id":3,"status":200,"body":{"ok":true}}`)
	p.send(`{"id":4,"drop":"a"}`)
	p.want(`{"id":4,"status":404,"body":{"ok":false,"error":"The relay does not keep this call"}}`)

	h := w.hostGets(toHost("b", `{}`))
	h.nothing()
	p = w.phoneHere(online)
	h.want(`{"open":2,"device":"手机"}`)
	const late = `"status":409,"body":{"ok":false,"error":"The computer has got this call already"}}`
	p.send(`{"id":1,"drop":"b"}`)
	p.want(`{"id":1,` + late)
	h.send(fromHost("b"))
	p.want(result("b"))
	p.send(`{"id":2,"drop":"b"}`)
	p.want(`{"id":2,` + late)
}

func TestACallNeedsANumber(t *testing.T) {
	w := newWorld(t)
	p := w.phoneHere(unknown)
	const bad = `"status":400,"body":{"ok":false,"error":"Expected later with a requestId and a call"}}`
	for i, text := range []string{`{"call":{}}`, `{"requestId":"a"}`, `{"requestId":"` + strings.Repeat("a", 201) + `","call":{}}`} {
		p.send(fmt.Sprintf(`{"id":%d,"later":%s}`, i+1, text))
		p.want(fmt.Sprintf(`{"id":%d,%s`, i+1, bad))
	}
}

// More calls and answers than fit into the queue of a connection.
func TestALongTimeAway(t *testing.T) {
	const count = 1100
	w := newWorld(t)
	w.leave(w.hostHere(), w.hostID)
	for i := range count {
		if err := w.store.Keep("host-1", w.phoneID, fmt.Sprint(i), []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
	}
	h := w.connect("/api/host", w.host)
	h.send(`{"host":{"id":"host-1","name":"PC"}}`)
	for i := range store.Window {
		h.want(toHost(fmt.Sprint(i), `{}`))
	}
	h.nothing()
	for i := range count {
		h.send(fromHost(fmt.Sprint(i)))
		if next := i + store.Window; next < count {
			h.want(toHost(fmt.Sprint(next), `{}`))
		}
	}
	h.beats()
	p := w.phoneHere(online)
	for i := range count {
		p.want(result(fmt.Sprint(i)))
		p.send(fmt.Sprintf(`{"seen":"%d"}`, i))
		// On a slow computer this loop takes longer than link.Silence.
		h.send(`{"beat":true}`)
	}
	p.beats()
	if w.waiting() != 0 {
		t.Error("something is left")
	}
}

// Devices.

func TestOnlyARegisteredDeviceOfTheRightKindConnects(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		path, token string
		status      int
	}{
		{"/api/link", w.phone, 400},
		{"/api/link?host=host-1", w.phone, 101},
		{"/api/host", w.host, 101},
		{"/api/link?host=host-1", w.host, 403},
		{"/api/host", w.phone, 403},
		{"/api/link?host=host-1", "", 401},
		{"/api/link?host=host-1", w.phone[1:], 401},
	} {
		ws, status := w.dial(c.path, c.token, "")
		if ws != nil {
			ws.CloseNow()
		}
		if status != c.status {
			t.Errorf("%s: %d, want %d", c.path, status, c.status)
		}
	}
}

func TestWrongTokensBlockOnlyTheirAddress(t *testing.T) {
	w := newWorld(t)
	try := func(token, source string, want int) {
		t.Helper()
		ws, status := w.dial("/api/link?host=host-1", token, source)
		if ws != nil {
			ws.CloseNow()
		}
		if status != want {
			t.Fatalf("status %d, want %d", status, want)
		}
	}
	for range 5 {
		try("wrong", "192.0.2.1", 401)
	}
	try(w.phone, "192.0.2.1", 429)
	try(w.phone, "192.0.2.2", 101)
	try(w.phone, "", 101)
}

func TestARevokedDeviceIsGoneWithWhatIsKeptForIt(t *testing.T) {
	w := newWorld(t)
	h, p := w.hostHere(), w.phoneHere(online)
	h.want(`{"open":1,"device":"手机"}`)
	p.send(later(1, "answered", `{}`))
	p.send(later(2, "given", `{}`))
	p.want(kept(1), kept(2))
	h.want(toHost("answered", `{}`), toHost("given", `{}`))
	h.send(fromHost("answered"))
	p.want(result("answered"))
	if w.waiting() != 2 {
		t.Fatal("not both are kept")
	}

	// The command has the file open on its own. The relay notices it by itself.
	command, err := store.Open(w.file)
	if err != nil {
		t.Fatal(err)
	}
	defer command.Close()
	start := time.Now()
	if err := command.Revoke(w.phoneID); err != nil {
		t.Fatal(err)
	}
	p.ended()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("connected for %v more", took)
	}
	h.want(`{"close":1}`)
	if w.waiting() != 0 {
		t.Error("something is left")
	}
	if _, status := w.dial("/api/link?host=host-1", w.phone, ""); status != 401 {
		t.Errorf("status %d", status)
	}
	if err := w.store.Keep("host-1", w.phoneID, "late", []byte(`{}`)); err != store.ErrNoDevice {
		t.Errorf("kept for a revoked device: %v", err)
	}

	// A new device with the name does not get the late answer for the old one.
	_, w.phone = w.add("手机", store.Phone)
	p = w.phoneHere(online)
	h.want(`{"open":2,"device":"手机"}`)
	h.send(fromHost("given"))
	h.beats()
	p.nothing()

	devices, err := w.store.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.store.Revoke(devices[0].ID); err != nil {
		t.Fatal(err)
	}
	w.relay.EndRevoked()
	p.want(unknown)
	h.ended()
}

// list waits for a list of the phones: each with its name, and a minus if it is revoked.
func (p *peer) list(want string) []link.Device {
	p.t.Helper()
	select {
	case text := <-p.phones:
		var m link.Message
		if err := json.Unmarshal([]byte(text), &m); err != nil {
			p.t.Fatal(err)
		}
		var names []string
		for _, phone := range m.Devices {
			if phone.RevokedAt != nil {
				phone.Name = "-" + phone.Name
			}
			names = append(names, phone.Name)
		}
		if got := strings.Join(names, ","); got != want {
			p.t.Fatalf("phones %s, want %s", got, want)
		}
		return m.Devices
	case <-time.After(patience):
		p.t.Fatal("no list of the phones came")
	}
	return nil
}

func TestThePhonesOfTwoRelaysBecomeTheSame(t *testing.T) {
	one, two := newWorld(t), newWorld(t)
	h1, h2 := one.hostHere(), two.hostHere()
	first, second := h1.list("手机"), h2.list("手机")
	give := func(h *peer, phones []link.Device) {
		raw, _ := link.Encode(link.Message{Devices: phones})
		h.send(string(raw))
	}
	give(h1, second)
	give(h2, first)
	// Two phones with one name: the second gets a number, because calls go by the name.
	h1.list("手机,手机 2")
	h2.list("手机,手机 2")
	give(h1, second) // again, which changes nothing
	h1.beats()

	// The phone of the first relay gets on at the second with its own token.
	here := one.phoneHere(online)
	there := two.connect("/api/link?host=host-1", one.phone)
	there.want(online)
	there.send(later(1, "a", `{}`))
	there.want(kept(1))
	h2.want(`{"open":1,"device":"手机 2"}`, `{"later":{"device":"手机 2","requestId":"a","call":{}}}`)

	// Revoked at one, by a command beside the running relay, it is gone at both.
	if err := one.store.Revoke(one.phoneID); err != nil {
		t.Fatal(err)
	}
	here.ended()
	give(h2, h1.list("-手机,手机 2"))
	there.ended()
	h2.want(`{"close":1}`)
	h2.list("手机,-手机 2")
	if _, status := two.dial("/api/link?host=host-1", one.phone, ""); status != http.StatusUnauthorized {
		t.Fatalf("status %d", status)
	}
	// Nothing brings it back.
	give(h2, first)
	h2.beats()
	if _, status := two.dial("/api/link?host=host-1", one.phone, ""); status != http.StatusUnauthorized {
		t.Fatalf("status %d", status)
	}
	// What is no registration is left out, and a host is not made a phone.
	give(h2, []link.Device{{Token: "x", Name: "x"}, {Token: first[0].Token, Name: ""}})
	h2.beats()
	if len(h2.phones) != 0 {
		t.Fatalf("the list has changed: %s", <-h2.phones)
	}
}
