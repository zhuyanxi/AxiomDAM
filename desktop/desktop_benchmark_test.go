package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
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

func BenchmarkDesktopImportFile4MiB(b *testing.B) {
	service := benchmarkDesktopService(b)
	service.minFreeBytes = 0
	api := newDesktopAPI(service)
	source := filepath.Join(b.TempDir(), "performance-fixture.bin")
	content := make([]byte, 4<<20)
	for index := range content {
		content[index] = byte(index*31 + 17)
	}
	b.SetBytes(int64(len(content)))
	b.ReportAllocs()
	b.ResetTimer()
	for iteration := 0; iteration < b.N; iteration++ {
		binary.LittleEndian.PutUint64(content, uint64(iteration)+1)
		if err := os.WriteFile(source, content, 0600); err != nil {
			b.Fatal(err)
		}
		if _, err := api.ImportFile(context.Background(), source, "", "", nil); err != nil {
			b.Fatalf("import failed: %v", err)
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
	service.maxUploadBytes = testDesktopUploadLimit
	service.minFreeBytes = 0
	service.capacitySource = testDesktopCapacitySource
	b.Cleanup(func() {
		if err := service.shutdown(); err != nil {
			b.Error(err)
		}
	})
	return service
}
