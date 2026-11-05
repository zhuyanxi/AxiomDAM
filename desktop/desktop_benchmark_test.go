package main

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/axiomdam/axiomdam/desktop/localstore"
)

func BenchmarkDesktopCatalogSearch1000Assets(b *testing.B) {
	service := benchmarkDesktopService(b)
	for index := 0; index < 1000; index++ {
		input := localstore.IngestInput{
			BlobRef:  fmt.Sprintf("sha224-%056x", index+1),
			SHA256:   fmt.Sprintf("%064x", index+1),
			Size:     1024,
			Filename: fmt.Sprintf("campaign-%04d.bin", index),
			MIMEType: "application/octet-stream",
			Kind:     "other",
		}
		if _, _, err := service.store.Ingest(context.Background(), input); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page, err := service.store.List(context.Background(), localstore.Filter{Query: "campaign-", Limit: 60})
		if err != nil || len(page.Items) != 60 || page.Total != 1000 {
			b.Fatalf("catalog search returned %d assets (total %d): %v", len(page.Items), page.Total, err)
		}
	}
}

func BenchmarkDesktopChunkedUpload4MiB(b *testing.B) {
	service := benchmarkDesktopService(b)
	content := make([]byte, 4<<20)
	for index := range content {
		content[index] = byte(index*31 + 17)
	}
	b.SetBytes(int64(len(content)))
	b.ReportAllocs()
	b.ResetTimer()
	for iteration := 0; iteration < b.N; iteration++ {
		content[0] = byte(iteration)
		job, err := service.UploadStart("performance-fixture.bin", "", "")
		if err != nil {
			b.Fatal(err)
		}
		for offset := 0; offset < len(content); offset += 1 << 20 {
			chunk := base64.StdEncoding.EncodeToString(content[offset : offset+(1<<20)])
			if _, err := service.UploadChunk(job, chunk); err != nil {
				service.UploadAbort(job)
				b.Fatal(err)
			}
		}
		if response, err := service.UploadFinish(job); err != nil || response.Status != 200 {
			b.Fatalf("chunked upload failed: %+v %v", response, err)
		}
	}
}

func benchmarkDesktopService(b *testing.B) *DesktopService {
	b.Helper()
	b.Setenv("AXIOMDAM_DESKTOP_DATA_DIR", filepath.Join(b.TempDir(), "library"))
	service, err := NewDesktopService()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := service.shutdown(); err != nil {
			b.Error(err)
		}
	})
	return service
}
