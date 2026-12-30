package link

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// The host and relay use the same wire examples in link/messages.
func TestSamples(t *testing.T) {
	const phone = "我的手机"
	revoked := int64(1785000000)
	want := map[string]Message{
		"beat.json":  {Beat: true},
		"host.json":  {Host: &Host{ID: "0b0e7a52-2c1f-4b8e-9a37-5f3f3c1f9f10", Name: "工作站"}},
		"pair.json":  {Pair: &Pair{ID: "p-1", Code: "012345"}},
		"open.json":  {Open: 3, Device: phone},
		"on.json":    {On: 3, Frame: json.RawMessage(`{"id":7,"call":{"tool":"peers","args":{"note":"<b> & 你好"},"caller":{"client":"sixer","sessionId":"phone-1"}}}`)},
		"error.json": {On: 3, Frame: json.RawMessage(`{"id":7,"status":503,"body":{"ok":false,"error":"The computer is not connected to its Host"}}`)},
		"close.json": {Close: 3},
		"devices.json": {Devices: []Device{
			{Token: "5994471abb01112afcc18159f6cc74b4f511b99806da59b3caf5a9c173cacfc5", Name: phone, CreatedAt: 1790000000},
			{Token: "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b", Name: "old", CreatedAt: 1780000000, RevokedAt: &revoked},
		}},
		"later-request.json": {Later: &Later{Device: phone, RequestID: "r-1",
			Call: json.RawMessage(`{"tool":"assign_task","args":{"to":"codex:1","brief":"<b> & 你好","requestId":"r-1"},"caller":{"client":"sixer","sessionId":"phone-1"}}`)}},
		"later-answer.json": {Later: &Later{Device: phone, RequestID: "r-1", Status: 200, Body: json.RawMessage(`{"ok":true,"result":{"taskId":"task_1"}}`)}},
		"later-error.json":  {Later: &Later{Device: phone, RequestID: "r-1", Status: 413, Body: json.RawMessage(`{"ok":false,"error":"The result is too long for the relay"}`)}},
	}
	files, err := filepath.Glob("messages/*.json")
	if err != nil || len(files) != len(want) {
		t.Fatalf("%d samples, %d expected, %v", len(files), len(want), err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		raw = bytes.TrimSpace(raw)
		message, name := want[filepath.Base(file)], filepath.Base(file)
		var got Message
		strict := json.NewDecoder(bytes.NewReader(raw))
		strict.DisallowUnknownFields()
		if err := strict.Decode(&got); err != nil || !reflect.DeepEqual(got, message) {
			t.Errorf("%s is read as %+v, %v", name, got, err)
		}
		if written, err := Encode(message); err != nil || !bytes.Equal(written, raw) {
			t.Errorf("%s is written as %s, %v", name, written, err)
		}
	}
}

func TestUnknownPairCode(t *testing.T) {
	empty := ""
	raw, err := Encode(Message{Pair: &Pair{ID: "p-1", Link: &empty}})
	if err != nil || string(raw) != `{"pair":{"id":"p-1","link":""}}` {
		t.Fatalf("missing empty link: %s, %v", raw, err)
	}
}
