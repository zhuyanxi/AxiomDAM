package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"
)

type Info struct {
	MIMEType string
	Kind     string
	Width    int
	Height   int
}

func Prepare(ctx context.Context, path, filename string) (Info, []byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return Info{}, nil, err
	}
	defer file.Close()
	header := make([]byte, 512)
	count, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Info{}, nil, err
	}
	mediaType := http.DetectContentType(header[:count])
	if mediaType == "application/octet-stream" || strings.HasPrefix(mediaType, "text/plain") {
		if extensionType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); extensionType != "" {
			mediaType = extensionType
		}
	}
	mediaType, _, _ = mime.ParseMediaType(mediaType)
	info := Info{MIMEType: mediaType, Kind: kindOf(filename, mediaType)}
	if !rasterImage(mediaType) {
		return info, nil, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return info, nil, err
	}
	dimensions, _, err := image.DecodeConfig(file)
	if err != nil {
		return info, nil, nil
	}
	info.Width, info.Height = dimensions.Width, dimensions.Height
	stat, err := file.Stat()
	if err != nil {
		return info, nil, err
	}
	if dimensions.Width < 1 || dimensions.Height < 1 || dimensions.Width > 20000 || dimensions.Height > 20000 ||
		int64(dimensions.Width)*int64(dimensions.Height) > 40000000 || stat.Size() > 64<<20 {
		return info, nil, nil
	}
	if err := ctx.Err(); err != nil {
		return info, nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return info, nil, err
	}
	decoded, err := imaging.Decode(file, imaging.AutoOrientation(true))
	if err != nil {
		return info, nil, nil
	}
	info.Width, info.Height = decoded.Bounds().Dx(), decoded.Bounds().Dy()
	thumbnail := imaging.Fit(decoded, 960, 960, imaging.Lanczos)
	flattened := image.NewRGBA(thumbnail.Bounds())
	draw.Draw(flattened, flattened.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flattened, flattened.Bounds(), thumbnail, image.Point{}, draw.Over)
	var output bytes.Buffer
	if err := imaging.Encode(&output, flattened, imaging.JPEG, imaging.JPEGQuality(82)); err != nil {
		return info, nil, err
	}
	return info, output.Bytes(), ctx.Err()
}

func rasterImage(mediaType string) bool {
	switch mediaType {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

func InlineSafe(mediaType string) bool {
	return rasterImage(mediaType) || mediaType == "image/avif" || mediaType == "video/mp4" ||
		mediaType == "video/webm" || mediaType == "audio/mpeg" || mediaType == "audio/wav" ||
		mediaType == "audio/ogg" || mediaType == "audio/mp4"
}

func kindOf(filename, mediaType string) string {
	extension := strings.ToLower(filepath.Ext(filename))
	switch extension {
	case ".psd", ".psb", ".ai", ".blend", ".sketch", ".fig", ".aep", ".prproj", ".fbx", ".obj", ".gltf", ".glb", ".stl":
		return "design"
	}
	switch {
	case strings.HasPrefix(mediaType, "image/"):
		return "image"
	case strings.HasPrefix(mediaType, "video/"):
		return "video"
	case strings.HasPrefix(mediaType, "audio/"):
		return "audio"
	}
	switch extension {
	case ".zip", ".tar", ".gz", ".7z", ".rar", ".bz2", ".xz":
		return "archive"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".csv", ".json":
		return "document"
	}
	if strings.HasPrefix(mediaType, "text/") {
		return "document"
	}
	return "other"
}
