package launcher

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"strings"
	"testing"

	"image/png"
)

func TestRenderSkinHeadPNGCropsHeadAndHatOnly(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 32))
	img.SetNRGBA(8, 8, color.NRGBA{R: 255, A: 255})
	img.SetNRGBA(40, 8, color.NRGBA{B: 255, A: 255})
	img.SetNRGBA(0, 0, color.NRGBA{G: 255, A: 255})
	rendered, err := renderSkinHeadPNG(img)
	if err != nil {
		t.Fatal(err)
	}
	prefix := "data:image/png;base64,"
	if !strings.HasPrefix(rendered, prefix) {
		t.Fatalf("prefix=%q", rendered)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(rendered, prefix))
	if err != nil {
		t.Fatal(err)
	}
	head, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if head.Bounds().Dx() != 8 || head.Bounds().Dy() != 8 {
		t.Fatalf("size=%v", head.Bounds())
	}
	// Full-skin pixels outside head + hat are not present; hat composites over base.
	if _, _, b, a := head.At(0, 0).RGBA(); b == 0 || a == 0 {
		t.Fatalf("hat was not applied: %v", head.At(0, 0))
	}
}

func TestRenderSkinHeadEmptyAndInvalid(t *testing.T) {
	if value, err := RenderSkinHead(""); err != nil || value != "" {
		t.Fatalf("empty value=%q err=%v", value, err)
	}
	if _, err := RenderSkinHead("not a real file"); err == nil {
		t.Fatal("invalid source accepted")
	}
}
