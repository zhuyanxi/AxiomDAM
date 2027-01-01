package media

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/disintegration/imaging"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	"github.com/timzifer/cera"
	_ "golang.org/x/image/webp"
)

const (
	maxSourceBytes       = 64 << 20
	maxSVGSourceBytes    = 4 << 20
	maxThumbnailSide     = 960
	maxPDFPagePoints     = 20000
	maxPDFRenderDuration = 3 * time.Second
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
	extension := strings.ToLower(filepath.Ext(filename))
	if mediaType == "application/octet-stream" || strings.HasPrefix(mediaType, "text/plain") {
		if extensionType := mime.TypeByExtension(extension); extensionType != "" {
			mediaType = extensionType
		}
	}
	if extension == ".svg" && (mediaType == "text/xml" || mediaType == "application/xml") {
		mediaType = "image/svg+xml"
	}
	mediaType, _, _ = mime.ParseMediaType(mediaType)
	info := Info{MIMEType: mediaType, Kind: kindOf(filename, mediaType)}
	if !rasterImage(mediaType) && mediaType != "image/svg+xml" && mediaType != "application/pdf" {
		return info, nil, nil
	}
	stat, err := file.Stat()
	if err != nil {
		return info, nil, err
	}
	if stat.Size() < 0 || stat.Size() > maxSourceBytes || (mediaType == "image/svg+xml" && stat.Size() > maxSVGSourceBytes) {
		return info, nil, nil
	}
	if err := ctx.Err(); err != nil {
		return info, nil, err
	}
	if mediaType == "image/svg+xml" || mediaType == "application/pdf" {
		var preview image.Image
		if mediaType == "image/svg+xml" {
			preview, err = svgThumbnail(file)
		} else {
			preview, err = pdfThumbnail(ctx, file, stat.Size())
		}
		if err != nil {
			if ctx.Err() != nil {
				return info, nil, ctx.Err()
			}
			return info, nil, nil
		}
		if preview == nil {
			return info, nil, nil
		}
		thumbnail, err := encodeThumbnail(preview)
		if err != nil {
			return info, nil, err
		}
		return info, thumbnail, ctx.Err()
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return info, nil, err
	}
	dimensions, _, err := image.DecodeConfig(file)
	if err != nil {
		return info, nil, nil
	}
	info.Width, info.Height = dimensions.Width, dimensions.Height
	if dimensions.Width < 1 || dimensions.Height < 1 || dimensions.Width > 20000 || dimensions.Height > 20000 ||
		int64(dimensions.Width)*int64(dimensions.Height) > 40000000 {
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
	thumbnail, err := encodeThumbnail(decoded)
	if err != nil {
		return info, nil, err
	}
	return info, thumbnail, ctx.Err()
}

func encodeThumbnail(source image.Image) ([]byte, error) {
	thumbnail := imaging.Fit(source, maxThumbnailSide, maxThumbnailSide, imaging.Lanczos)
	flattened := image.NewRGBA(thumbnail.Bounds())
	draw.Draw(flattened, flattened.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flattened, flattened.Bounds(), thumbnail, image.Point{}, draw.Over)
	var output bytes.Buffer
	if err := imaging.Encode(&output, flattened, imaging.JPEG, imaging.JPEGQuality(82)); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func svgThumbnail(file *os.File) (image.Image, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	icon, err := oksvg.ReadIconStream(io.LimitReader(file, maxSVGSourceBytes), oksvg.StrictErrorMode)
	if err != nil {
		return nil, err
	}
	width, height := icon.ViewBox.W, icon.ViewBox.H
	if math.IsNaN(width) || math.IsInf(width, 0) || math.IsNaN(height) || math.IsInf(height, 0) ||
		width <= 0 || height <= 0 || width > 1000000 || height > 1000000 {
		return nil, nil
	}
	scale := math.Min(float64(maxThumbnailSide)/width, float64(maxThumbnailSide)/height)
	outWidth := max(1, int(math.Ceil(width*scale)))
	outHeight := max(1, int(math.Ceil(height*scale)))
	icon.SetTarget(0, 0, float64(outWidth), float64(outHeight))
	canvas := image.NewRGBA(image.Rect(0, 0, outWidth, outHeight))
	scanner := rasterx.NewScannerGV(outWidth, outHeight, canvas, canvas.Bounds())
	icon.Draw(rasterx.NewDasher(outWidth, outHeight, scanner), 1)
	return canvas, nil
}

func pdfThumbnail(ctx context.Context, file *os.File, size int64) (image.Image, error) {
	document, err := cera.OpenReaderAt(file, size, cera.OpenOptions{ImageCacheBytes: -1, StreamCacheBytes: -1})
	if err != nil {
		return nil, err
	}
	if document.NumPages() < 1 {
		return nil, nil
	}
	page, err := document.Page(0)
	if err != nil {
		return nil, err
	}
	defer page.Release()
	width, height := page.Size()
	if math.IsNaN(width) || math.IsInf(width, 0) || math.IsNaN(height) || math.IsInf(height, 0) ||
		width <= 0 || height <= 0 || width > maxPDFPagePoints || height > maxPDFPagePoints {
		return nil, nil
	}
	scale := math.Min(float64(maxThumbnailSide)/width, float64(maxThumbnailSide)/height)
	bounds := page.Bounds(scale)
	if bounds.Dx() < 1 || bounds.Dy() < 1 || bounds.Dx() > maxThumbnailSide || bounds.Dy() > maxThumbnailSide {
		return nil, nil
	}
	renderContext, cancel := context.WithTimeout(ctx, maxPDFRenderDuration)
	defer cancel()
	deadline, _ := renderContext.Deadline()
	canvas := image.NewRGBA(bounds)
	if err := page.Render(renderContext, canvas, cera.RenderOptions{
		Scale:       scale,
		Background:  color.RGBA{R: 255, G: 255, B: 255, A: 255},
		Deadline:    deadline,
		Workers:     1,
		Annotations: cera.AnnotsNone,
	}); err != nil {
		return nil, err
	}
	return canvas, nil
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
