package relay_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"nexus/link"
	"nexus/relay/internal/store"
)

const both = `{"hosts":[{"id":"host-1","name":"PC","online":true},{"id":"host-2","name":"Mac","online":true}]}`

func (w *world) secondHost() *peer {
	w.t.Helper()
	_, token := w.add("second", store.Host)
	h := w.connect("/api/host", token)
	h.send(`{"host":{"id":"host-2","name":"Mac"}}`)
	h.beats()
	return h
}

func TestSeparateComputers(t *testing.T) {
	w := newWorld(t)
	a := w.hostHere()
	p := w.phoneHere(online)
	a.want(`{"open":1,"device":"手机"}`)
	b := w.secondHost()
	p.want(both)
	q := w.connect("/api/link?host=host-2", w.phone)
	q.want(both)
	b.want(`{"open":2,"device":"手机"}`)
	q.send(`{"id":7,"tools":true}`)
	b.want(`{"on":2,"frame":{"id":7,"tools":true}}`)
	a.send(`{"on":2,"frame":{"id":7,"status":400}}`)
	a.beats()
	b.send(`{"on":2,"frame":{"id":7,"status":200}}`)
	q.want(`{"id":7,"status":200}`)

	// One phone can use the same request ID on both computers.
	p.send(later(1, "same", `{"n":1}`))
	q.send(later(1, "same", `{"n":2}`))
	p.want(kept(1))
	q.want(kept(1))
	a.want(toHost("same", `{"n":1}`))
	b.want(toHost("same", `{"n":2}`))
	b.send(fromHost("same"))
	q.want(result("same"))
	a.send(strings.Replace(fromHost("same"), "200", "400", 1))
	p.want(strings.Replace(result("same"), "200", "400", 1))
	p.send(`{"seen":"same"}`)
	p.beats()

	replacement := w.hostHere()
	a.ended()
	p.ended()
	q.beats()
	replacement.send(`{"host":{"id":"host-1","name":"office"}}`)
	q.want(strings.Replace(both, "PC", "office", 1))
	replacement.ws.CloseNow()
	q.want(strings.Replace(strings.Replace(both, "PC", "office", 1), "true", "false", 1))
	q.beats()
	w.leave(q, w.phoneID)
	q = w.connect("/api/link?host=host-2", w.phone)
	q.want(strings.Replace(strings.Replace(both, "PC", "office", 1), "true", "false", 1), result("same"))
}

func TestShortCodeExchange(t *testing.T) {
	w := newWorld(t)
	a, b := w.hostHere(), w.secondHost()
	const pairing = "nexus://pair?id=host-2"
	// These two hosts recognize the code on the second computer only, once.
	used := false
	exchange := func(want int) {
		t.Helper()
		done := make(chan int, 1)
		go func() {
			response, err := http.Post(w.server.URL+"/api/pair", "application/json", strings.NewReader(`{"code":"012345"}`))
			if err != nil {
				done <- 0
				return
			}
			defer response.Body.Close()
			if response.StatusCode == 200 {
				var reply struct{ Link string }
				if json.NewDecoder(response.Body).Decode(&reply) != nil || reply.Link != pairing {
					done <- -1
					return
				}
			}
			done <- response.StatusCode
		}()
		if want != 429 {
			var id string
			for _, h := range []*peer{a, b} {
				var message link.Message
				if json.Unmarshal([]byte(h.next()), &message) != nil || message.Pair == nil || message.Pair.ID == "" || message.Pair.Code != "012345" {
					t.Fatal("invalid pair query")
				}
				if id != "" && id != message.Pair.ID {
					t.Fatal("different query IDs")
				}
				id = message.Pair.ID
				answer := ""
				if h == b && !used {
					answer = pairing
					used = true
				}
				raw, _ := link.Encode(link.Message{Pair: &link.Pair{ID: id, Link: &answer}})
				h.send(string(raw))
			}
		}
		if got := <-done; got != want {
			t.Fatalf("pair status %d, want %d", got, want)
		}
	}
	exchange(200)
	for range 5 {
		exchange(404)
	}
	exchange(429)
	a.beats()
	b.beats()
}
