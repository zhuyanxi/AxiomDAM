package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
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

func TestPDFThumbnail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "document.pdf")
	if err := os.WriteFile(path, samplePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	info, thumbnail, err := Prepare(t.Context(), path, "document.pdf")
	if err != nil || info.MIMEType != "application/pdf" || info.Kind != "document" {
		t.Fatalf("invalid PDF metadata: %+v %v", info, err)
	}
	if info.Width != 0 || info.Height != 0 {
		t.Fatalf("PDF metadata reported thumbnail dimensions as source dimensions: %+v", info)
	}
	dimensions, format, err := image.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || format != "jpeg" || dimensions.Width != 960 || dimensions.Height != 480 {
		t.Fatalf("invalid PDF thumbnail: %+v %s %v", dimensions, format, err)
	}
	if InlineSafe(info.MIMEType) {
		t.Fatal("PDF was marked inline safe")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := Prepare(ctx, path, "document.pdf"); !errors.Is(err, context.Canceled) {
		t.Fatalf("PDF preview ignored cancellation: %v", err)
	}
}

func TestSVGThumbnail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "vector.svg")
	content := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="50" viewBox="0 0 100 50"><rect width="100" height="50" fill="#d33"/></svg>`)
	if err := os.WriteFile(path, content, 0600); err != nil {
		t.Fatal(err)
	}
	info, thumbnail, err := Prepare(t.Context(), path, "vector.svg")
	if err != nil || info.MIMEType != "image/svg+xml" || info.Kind != "image" {
		t.Fatalf("invalid SVG metadata: %+v %v", info, err)
	}
	if info.Width != 0 || info.Height != 0 {
		t.Fatalf("SVG metadata reported thumbnail dimensions as source dimensions: %+v", info)
	}
	dimensions, format, err := image.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || format != "jpeg" || dimensions.Width != 960 || dimensions.Height != 480 {
		t.Fatalf("invalid SVG thumbnail: %+v %s %v", dimensions, format, err)
	}
	if InlineSafe(info.MIMEType) {
		t.Fatal("SVG was marked inline safe")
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

func samplePDF() []byte {
	var content bytes.Buffer
	content.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	writeObject := func(object string) {
		objectNumber := len(offsets)
		offsets = append(offsets, content.Len())
		fmt.Fprintf(&content, "%d 0 obj\n%s\nendobj\n", objectNumber, object)
	}
	writeObject("<< /Type /Catalog /Pages 2 0 R >>")
	writeObject("<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	writeObject("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Resources << >> /Contents 4 0 R >>")
	stream := "1 0 0 rg\n0 0 200 100 re\nf\n"
	writeObject(fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	xrefOffset := content.Len()
	fmt.Fprintf(&content, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&content, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&content, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xrefOffset)
	return content.Bytes()
}
