package attachments

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (d *Store) inspect(item *attachment) error {
	file, err := os.Open(d.file(item.ID))
	if err != nil {
		return err
	}
	defer file.Close()
	var head [512]byte
	n, err := file.ReadAt(head[:], 0)
	if err != nil && err != io.EOF {
		return err
	}
	item.MIME = http.DetectContentType(head[:n])
	if item.MIME == "video/webm" {
		item.MIME = webmType(file)
		return nil
	}
	if item.MIME == "image/png" || item.MIME == "image/jpeg" {
		cfg, _, err := image.DecodeConfig(file)
		if err == nil && cfg.Height > 0 && cfg.Width > 0 && cfg.Width <= 24_000_000/cfg.Height {
			if _, err = file.Seek(0, 0); err != nil {
				return err
			}
			if _, _, err = image.Decode(file); err == nil {
				item.Width, item.Height = cfg.Width, cfg.Height
				return nil
			}
		}
	}
	if item.MIME == "application/octet-stream" || strings.HasPrefix(item.MIME, "text/plain") {
		if byName := mime.TypeByExtension(filepath.Ext(item.Filename)); byName != "" {
			item.MIME = byName
		}
	}
	return nil
}
