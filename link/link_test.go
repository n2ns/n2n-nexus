package link

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestMessagesArriveInTheirOrderUntilOneSideEnds(t *testing.T) {
	const count = 500
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		conn := New(r.Context(), ws)
		_ = conn.Run(false, func(raw []byte) error { return conn.Send(json.RawMessage(raw)) })
	}))
	defer server.Close()
	ws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	conn := New(context.Background(), ws)
	for n := range count {
		if err := conn.Send(Message{On: int64(n + 1), Frame: json.RawMessage(`{"id":1}`)}); err != nil {
			t.Fatal(err)
		}
	}
	all := errors.New("all came back")
	next := int64(1)
	why := conn.Run(true, func(raw []byte) error {
		var m Message
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		if m.On != next || string(m.Frame) != `{"id":1}` {
			t.Errorf("message %d came as %s", next, raw)
		}
		if next++; next > count {
			return all
		}
		return nil
	})
	if !errors.Is(why, all) {
		t.Fatalf("ended with %v", why)
	}
	if err := conn.Send(Message{Beat: true}); !errors.Is(err, all) {
		t.Fatalf("a message after the end: %v", err)
	}
}

func TestTheLargestFrameFitsWhateverItsLetters(t *testing.T) {
	frame, _ := Encode(strings.Repeat("<", 16<<20-2))
	raw, err := Encode(Message{On: 1 << 60, Frame: frame})
	if err != nil || len(raw) > MaxFrame {
		t.Fatalf("%d bytes, %v", len(raw), err)
	}
}
