package relay_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"nexus/contract"
)

// What the relay takes for itself has names that no request to the host has: each request in the contract passes.
func TestEveryRequestOfThePhoneReachesTheHost(t *testing.T) {
	var all struct {
		Endpoints map[string]map[string]any
	}
	if err := json.Unmarshal(contract.ErrorsJSON, &all); err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	host := w.hostHere()
	phone := w.phoneHere(online)
	host.want(`{"open":1,"device":"手机"}`)
	passed := 0
	for name, text := range all.Endpoints["GET /api/link"] {
		if s, _ := text.(string); !strings.Contains(s, "{ id, "+name+":") {
			continue
		}
		passed++
		frame := fmt.Sprintf(`{"id":1,%q:{"eventId":"e","minutes":10}}`, name)
		phone.send(frame)
		select {
		case got := <-host.got:
			if !strings.Contains(got, frame) {
				t.Errorf("%s: the host got %s", name, got)
			}
		case got := <-phone.got:
			t.Errorf("%s: the relay answered %s", name, got)
		}
	}
	if passed < 15 {
		t.Fatalf("only %d requests found in the contract", passed)
	}
}
