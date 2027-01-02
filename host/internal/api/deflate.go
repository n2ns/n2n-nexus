package api

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"

	"nexus/link"
)

// How the frames of a link are compressed once its program accepts that (accept in contract/errors.json).

func (l *Link) accept(id int64, raw json.RawMessage) {
	var ways []string
	if json.Unmarshal(raw, &ways) != nil || !slices.Contains(ways, "deflate") {
		l.push(linkAnswer{id, 400, errorBody("accept expects [\"deflate\"]")})
		return
	}
	l.push(linkAnswer{id, http.StatusOK, map[string]any{"accept": []string{"deflate"}}})
	l.deflate.Store(true)
}

// deflateFrom is the size from which compressing the frames of real conversations saves anything after Base64.
const deflateFrom = 2048

// fileAnswer is a linkAnswer with a chunk of a file, which is compressed already more often than not.
type fileAnswer linkAnswer

// deflated is frame, compressed when that makes it smaller.
func deflated(frame any) any {
	if _, file := frame.(fileAnswer); file {
		return frame
	}
	raw, err := link.Encode(frame)
	if err != nil || len(raw) < deflateFrom {
		return frame
	}
	var out bytes.Buffer
	w, _ := flate.NewWriter(&out, flate.DefaultCompression) // only a wrong level fails
	_, _ = w.Write(raw)
	_ = w.Close()
	z, err := link.Encode(map[string]string{"z": base64.StdEncoding.EncodeToString(out.Bytes())})
	if err != nil || len(z) >= len(raw) {
		return json.RawMessage(raw)
	}
	return json.RawMessage(z)
}
