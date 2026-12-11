package launcher

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"os"
	"strings"
	"time"

	"image/png"
)

const maxSkinBytes = 4 << 20

// RenderSkinHead returns a tiny PNG data URL containing only Minecraft's 8×8
// head face plus the optional hat overlay. Rendering happens in Go so Ely.by /
// skinsystem images don't require browser CORS access. Full skin images are
// never returned. Empty source returns an empty string; callers show a local
// Steve head fallback.
func (s *Service) RenderSkinHead(source string) (string, error) { return RenderSkinHead(source) }

func RenderSkinHead(source string) (string, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", nil
	}
	data, err := readSkinBytes(source)
	if err != nil {
		return "", err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	rendered, err := renderSkinHeadPNG(img)
	if err != nil {
		return "", err
	}
	return rendered, nil
}

func readSkinBytes(source string) ([]byte, error) {
	if strings.HasPrefix(source, "data:") {
		return readSkinDataURL(source)
	}
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return fetchURL(ctx, defaultHTTPClient(), source, maxSkinBytes)
	}
	if info, err := os.Stat(source); err != nil {
		return nil, err
	} else if info.IsDir() {
		return nil, fmt.Errorf("skin source is a directory")
	} else if info.Size() > maxSkinBytes {
		return nil, fmt.Errorf("skin image is too large")
	}
	return os.ReadFile(source)
}

func readSkinDataURL(source string) ([]byte, error) {
	comma := strings.Index(source, ",")
	if comma < 0 {
		return nil, fmt.Errorf("invalid data URL")
	}
	header, payload := source[:comma], source[comma+1:]
	if !strings.HasPrefix(header, "data:image/") {
		return nil, fmt.Errorf("data URL is not an image")
	}
	if strings.Contains(header, ";base64") {
		decoded, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, err
		}
		if len(decoded) > maxSkinBytes {
			return nil, fmt.Errorf("skin image is too large")
		}
		return decoded, nil
	}
	if len(payload) > maxSkinBytes {
		return nil, fmt.Errorf("skin image is too large")
	}
	return []byte(payload), nil
}

func renderSkinHeadPNG(img image.Image) (string, error) {
	if img == nil {
		return "", fmt.Errorf("empty skin image")
	}
	bounds := img.Bounds()
	if bounds.Dx() < 16 || bounds.Dy() < 16 {
		return "", fmt.Errorf("skin image is too small")
	}
	head := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	draw.Draw(head, head.Bounds(), img, image.Pt(bounds.Min.X+8, bounds.Min.Y+8), draw.Src)
	if bounds.Dx() >= 48 && bounds.Dy() >= 16 {
		draw.Draw(head, head.Bounds(), img, image.Pt(bounds.Min.X+40, bounds.Min.Y+8), draw.Over)
	}
	var output bytes.Buffer
	if err := png.Encode(&output, head); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(output.Bytes()), nil
}
