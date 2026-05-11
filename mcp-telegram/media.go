package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/gotd/td/telegram/downloader"
	"github.com/gotd/td/tg"
	"golang.org/x/image/draw"
)

const (
	maxImageSide = 1024
	jpegQuality  = 85
)

// MediaProcessor handles media download, caching and image processing.
type MediaProcessor struct {
	api      *tg.Client
	cacheDir string
}

func newMediaProcessor(api *tg.Client, cacheDir string) *MediaProcessor {
	return &MediaProcessor{api: api, cacheDir: cacheDir}
}

// ExtractImage returns a JPEG-encoded image from the message's media attachment.
// Priority: attached photo → first album photo → video thumbnail.
// Returns nil, nil when the message has no visual media.
func (m *MediaProcessor) ExtractImage(ctx context.Context, msg *tg.Message) ([]byte, error) {
	switch media := msg.Media.(type) {
	case *tg.MessageMediaPhoto:
		photo, ok := media.Photo.(*tg.Photo)
		if !ok {
			return nil, nil
		}
		return m.processPhoto(ctx, photo)

	case *tg.MessageMediaDocument:
		doc, ok := media.Document.(*tg.Document)
		if !ok {
			return nil, nil
		}
		if isVideo(doc) {
			return m.processVideo(ctx, doc)
		}
		return nil, nil
	}
	return nil, nil
}

// processPhoto downloads (if needed) and returns a resized JPEG.
func (m *MediaProcessor) processPhoto(ctx context.Context, photo *tg.Photo) ([]byte, error) {
	thumbPath := filepath.Join(m.cacheDir, fmt.Sprintf("photo_%d_thumb.jpg", photo.ID))
	if data, err := os.ReadFile(thumbPath); err == nil {
		return data, nil
	}

	rawPath := filepath.Join(m.cacheDir, fmt.Sprintf("photo_%d.jpg", photo.ID))
	if _, err := os.Stat(rawPath); os.IsNotExist(err) {
		if err := m.downloadPhoto(ctx, photo, rawPath); err != nil {
			return nil, fmt.Errorf("download photo: %w", err)
		}
	}

	data, err := resizeAndEncodeJPEG(rawPath)
	if err != nil {
		return nil, fmt.Errorf("resize photo: %w", err)
	}
	_ = os.WriteFile(thumbPath, data, 0644)
	return data, nil
}

// processVideo downloads (if needed) a video document and extracts a thumbnail via ffmpeg.
func (m *MediaProcessor) processVideo(ctx context.Context, doc *tg.Document) ([]byte, error) {
	thumbPath := filepath.Join(m.cacheDir, fmt.Sprintf("doc_%d_thumb.jpg", doc.ID))
	if data, err := os.ReadFile(thumbPath); err == nil {
		return data, nil
	}

	ext := videoExtension(doc)
	rawPath := filepath.Join(m.cacheDir, fmt.Sprintf("doc_%d%s", doc.ID, ext))
	if _, err := os.Stat(rawPath); os.IsNotExist(err) {
		if err := m.downloadDocument(ctx, doc, rawPath); err != nil {
			return nil, fmt.Errorf("download video: %w", err)
		}
	}

	if err := extractVideoThumbnail(rawPath, thumbPath); err != nil {
		return nil, fmt.Errorf("ffmpeg thumbnail: %w", err)
	}

	data, err := os.ReadFile(thumbPath)
	if err != nil {
		return nil, fmt.Errorf("read thumbnail: %w", err)
	}
	return data, nil
}

// downloadPhoto fetches the largest available photo size to dest.
func (m *MediaProcessor) downloadPhoto(ctx context.Context, photo *tg.Photo, dest string) error {
	thumbType := largestPhotoThumbType(photo.Sizes)
	if thumbType == "" {
		return fmt.Errorf("no photo sizes available")
	}
	location := &tg.InputPhotoFileLocation{
		ID:            photo.ID,
		AccessHash:    photo.AccessHash,
		FileReference: photo.FileReference,
		ThumbSize:     thumbType,
	}
	return m.downloadToFile(ctx, location, dest)
}

// downloadDocument fetches a document file to dest.
func (m *MediaProcessor) downloadDocument(ctx context.Context, doc *tg.Document, dest string) error {
	location := &tg.InputDocumentFileLocation{
		ID:            doc.ID,
		AccessHash:    doc.AccessHash,
		FileReference: doc.FileReference,
		ThumbSize:     "",
	}
	return m.downloadToFile(ctx, location, dest)
}

// downloadToFile streams a Telegram file location to a local file.
func (m *MediaProcessor) downloadToFile(ctx context.Context, location tg.InputFileLocationClass, dest string) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = downloader.NewDownloader().Download(m.api, location).Stream(ctx, f)
	return err
}

// largestPhotoThumbType returns the type string of the largest photo size.
func largestPhotoThumbType(sizes []tg.PhotoSizeClass) string {
	// Ordered preference: w > y > x > m > s (Telegram size letters roughly map to resolution)
	preference := []string{"w", "y", "x", "m", "s"}
	available := map[string]bool{}
	for _, sz := range sizes {
		switch s := sz.(type) {
		case *tg.PhotoSize:
			available[s.Type] = true
		case *tg.PhotoSizeProgressive:
			available[s.Type] = true
		}
	}
	for _, p := range preference {
		if available[p] {
			return p
		}
	}
	// Fall back to whatever is first
	for _, sz := range sizes {
		switch s := sz.(type) {
		case *tg.PhotoSize:
			return s.Type
		case *tg.PhotoSizeProgressive:
			return s.Type
		}
	}
	return ""
}

// isVideo reports whether a document has a video attribute.
func isVideo(doc *tg.Document) bool {
	for _, attr := range doc.Attributes {
		if _, ok := attr.(*tg.DocumentAttributeVideo); ok {
			return true
		}
	}
	return false
}

// videoExtension returns a file extension for a video document based on MIME type.
func videoExtension(doc *tg.Document) string {
	switch doc.MimeType {
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	default:
		return ".mp4"
	}
}

// extractVideoThumbnail uses ffmpeg's thumbnail filter to pick the most
// representative frame from the first few seconds of a video.
// The output is already scaled to ≤ maxImageSide and encoded as JPEG 85.
func extractVideoThumbnail(inputPath, outputPath string) error {
	scale := fmt.Sprintf(
		"thumbnail,scale='if(gt(iw,ih),min(%d,iw),-2)':'if(gt(ih,iw),min(%d,ih),-2)'",
		maxImageSide, maxImageSide,
	)
	cmd := exec.Command("ffmpeg",
		"-i", inputPath,
		"-vf", scale,
		"-frames:v", "1",
		"-q:v", "2", // roughly JPEG 85
		"-y",
		outputPath,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\nffmpeg output: %s", err, string(out))
	}
	return nil
}

// resizeAndEncodeJPEG reads an image file, resizes it so neither dimension
// exceeds maxImageSide, and encodes it as JPEG at jpegQuality.
func resizeAndEncodeJPEG(srcPath string) ([]byte, error) {
	f, err := os.Open(srcPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode image: %w", err)
	}

	resized := scaleDown(src, maxImageSide)

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, resized, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

// scaleDown resizes img so neither dimension exceeds maxSide, preserving
// aspect ratio.  Returns the original image unchanged if it already fits.
func scaleDown(src image.Image, maxSide int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= maxSide && h <= maxSide {
		return src
	}
	var newW, newH int
	if w > h {
		newW = maxSide
		newH = h * maxSide / w
	} else {
		newH = maxSide
		newW = w * maxSide / h
	}
	if newW < 1 {
		newW = 1
	}
	if newH < 1 {
		newH = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	return dst
}
