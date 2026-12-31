package attachments

import (
	"bytes"
	"io"
	"math/bits"
)

// DetectContentType labels every WebM video/webm. Inspect the track table,
// including all tracks when an audio track comes first (RFC 9559 section 5.1.4).
func webmType(r io.Reader) string {
	const unknown = "application/octet-stream"
	header, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		return unknown
	}
	segment, _ := nextElement(header, 0x18538067)
	tracks, _ := nextElement(segment, 0x1654ae6b)
	audio := false
	for len(tracks) > 0 {
		entry, rest := nextElement(tracks, 0xae)
		if entry == nil {
			return unknown
		}
		tracks = rest
		kind, _ := nextElement(entry, 0x83)
		if len(kind) == 0 || len(kind) > 8 {
			return unknown
		}
		switch string(bytes.TrimLeft(kind, "\x00")) {
		case "\x01":
			return "video/webm"
		case "\x02":
			audio = true
		}
	}
	if audio {
		return "audio/webm"
	}
	return unknown
}

// Find a child without scanning inside unrelated elements. EBML IDs keep
// their leading marker bit, sizes discard it (RFC 8794 section 4).
func nextElement(data []byte, want uint64) ([]byte, []byte) {
	for len(data) > 0 {
		n := 1 + bits.LeadingZeros8(data[0])
		if n > 4 || n >= len(data) {
			return nil, nil
		}
		var id uint64
		for _, b := range data[:n] {
			id = id<<8 | uint64(b)
		}
		data = data[n:]
		n = 1 + bits.LeadingZeros8(data[0])
		if n > 8 || n > len(data) {
			return nil, nil
		}
		size := uint64(data[0] & (0xff >> n))
		for _, b := range data[1:n] {
			size = size<<8 | uint64(b)
		}
		data = data[n:]
		if size > uint64(len(data)) {
			// The Segment may have unknown length or extend beyond the header.
			if id == 0x18538067 && id == want {
				return data, nil
			}
			return nil, nil
		}
		if id == want {
			return data[:size], data[size:]
		}
		data = data[size:]
	}
	return nil, nil
}
