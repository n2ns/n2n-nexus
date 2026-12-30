package relay_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
)

func TestRelayAttachment(t *testing.T) {
	host, _, relay := paired(t, nil)
	host.start("pc")
	receiver := relay.open(1, "phone", "chat")
	ask := func(op, key string) map[string]any {
		return receiver.ask(map[string]any{"data": map[string]any{"module": "nexus-attachments", "op": op, "key": key}})
	}
	ask("watch", "meta/")
	content := bytes.Repeat([]byte{1, 2, 3, 4}, 1<<18)
	res, err := http.Post(host.base+"/api/attachments", "application/octet-stream", bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var upload struct {
		ID string `json:"attachmentId"`
	}
	if err := json.NewDecoder(res.Body).Decode(&upload); err != nil || upload.ID == "" {
		t.Fatalf("upload HTTP %d: %v", res.StatusCode, err)
	}
	host.tool("pc", "send_file", map[string]any{"filename": "data.bin", "attachmentId": upload.ID})
	if receiver.next()["changed"].(map[string]any)["key"] != "meta/"+upload.ID {
		t.Fatal("missing notification")
	}
	file := ask("get", "file/"+upload.ID+"/0")
	if file["value"] != base64.StdEncoding.EncodeToString(content) {
		t.Fatal("wrong file bytes")
	}
}
