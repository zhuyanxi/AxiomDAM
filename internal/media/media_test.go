package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestRasterThumbnail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "image.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 2400, 1200))
	canvas.Set(0, 0, color.RGBA{R: 100, G: 200, B: 80, A: 255})
	if err := png.Encode(file, canvas); err != nil {
		t.Fatal(err)
	}
	file.Close()
	info, thumbnail, err := Prepare(t.Context(), path, "image.png")
	if err != nil || info.Kind != "image" || info.Width != 2400 || info.Height != 1200 {
		t.Fatalf("invalid image metadata: %+v %v", info, err)
	}
	dimensions, format, err := image.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || format != "jpeg" || dimensions.Width != 960 || dimensions.Height != 480 {
		t.Fatalf("invalid thumbnail: %+v %s %v", dimensions, format, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Prepare(ctx, path, "image.png"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation ignored: %v", err)
	}
}

func TestActiveContentNeverInline(t *testing.T) {
	for _, mediaType := range []string{"text/html", "image/svg+xml", "application/javascript", "application/pdf", "application/octet-stream"} {
		if InlineSafe(mediaType) {
			t.Fatalf("active content is inline safe: %s", mediaType)
		}
	}
	path := filepath.Join(t.TempDir(), "vector.svg")
	if err := os.WriteFile(path, []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 0600); err != nil {
		t.Fatal(err)
	}
	info, thumbnail, err := Prepare(t.Context(), path, "vector.svg")
	if err != nil || len(thumbnail) != 0 || InlineSafe(info.MIMEType) {
		t.Fatalf("unsafe vector preview: %+v %v", info, err)
	}
}

func TestOversizedImageHeaderSkipsDecoding(t *testing.T) {
	header := make([]byte, 13)
	binary.BigEndian.PutUint32(header[0:4], 30000)
	binary.BigEndian.PutUint32(header[4:8], 30000)
	header[8], header[9] = 8, 2
	var content bytes.Buffer
	content.WriteString("\x89PNG\r\n\x1a\n")
	if err := binary.Write(&content, binary.BigEndian, uint32(len(header))); err != nil {
		t.Fatal(err)
	}
	chunk := append([]byte("IHDR"), header...)
	content.Write(chunk)
	if err := binary.Write(&content, binary.BigEndian, crc32.ChecksumIEEE(chunk)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "oversized.png")
	if err := os.WriteFile(path, content.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	info, thumbnail, err := Prepare(t.Context(), path, "oversized.png")
	if err != nil || info.Width != 30000 || info.Height != 30000 || len(thumbnail) != 0 {
		t.Fatalf("oversized image was not safely retained without a preview: %+v %v", info, err)
	}
}
