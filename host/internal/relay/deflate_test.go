package relay_test

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

// Only a link that accepts it gets compressed frames, and only where they are smaller. The relay forwards them as they are.
func TestRelayCarriesCompressedFrames(t *testing.T) {
	host, _, relay := paired(t, nil)
	host.start("pc")
	module := func(d *device, op, key string, value any) map[string]any {
		d.send(map[string]any{"id": 9, "data": map[string]any{"module": "test", "op": op, "key": key, "value": value}})
		return d.next()
	}
	long := strings.Repeat("长回复 and words. ", 300)
	plain, phone := relay.open(1, "one", "a"), relay.open(2, "two", "b")
	module(plain, "put", "long", long)
	module(plain, "put", "short", "short")
	if got := phone.ask(map[string]any{"accept": []string{"deflate"}}); got["accept"] == nil {
		t.Fatalf("not accepted: %v", got)
	}
	frame := module(phone, "get", "long", nil)
	z, _ := frame["z"].(string)
	raw, err := base64.StdEncoding.DecodeString(z)
	if err != nil || z == "" || len(z) >= len(long) {
		t.Fatalf("not compressed: %v, %d characters", err, len(z))
	}
	inner, err := io.ReadAll(flate.NewReader(bytes.NewReader(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		ID   int
		Body struct{ Value string }
	}
	if err := json.Unmarshal(inner, &answer); err != nil || answer.ID != 9 || answer.Body.Value != long {
		t.Fatalf("another frame came out: %v", err)
	}
	if module(phone, "get", "short", nil)["z"] != nil || module(plain, "get", "long", nil)["z"] != nil {
		t.Fatal("compressed without need")
	}
}
