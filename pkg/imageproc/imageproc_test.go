package imageproc

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

// TestPreparePreservesSmallPNG 验证小尺寸 PNG 不重编码。
func TestPreparePreservesSmallPNG(t *testing.T) {
	data := encodedPNG(t, 64, 32)
	result, err := Prepare(data, "image/png")
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if result.Resized {
		t.Fatal("small image was resized")
	}
	if result.Width != 64 || result.Height != 32 {
		t.Fatalf("dimensions = %d×%d", result.Width, result.Height)
	}
	payload := dataURLPayload(t, result.DataURL)
	if !bytes.Equal(payload, data) {
		t.Fatal("small image bytes changed")
	}
}

// TestPrepareResizesLargeImage 验证大图按 Codex 高细节预算缩小。
func TestPrepareResizesLargeImage(t *testing.T) {
	data := encodedPNG(t, 3000, 3000)
	result, err := Prepare(data, "image/png")
	if err != nil {
		t.Fatalf("Prepare() error = %v", err)
	}
	if !result.Resized {
		t.Fatal("large image was not resized")
	}
	if result.Width > MaxDimension || result.Height > MaxDimension {
		t.Fatalf("dimensions = %d×%d", result.Width, result.Height)
	}
	if result.Width*result.Height > MaxPixels {
		t.Fatalf("pixels = %d, max %d", result.Width*result.Height, MaxPixels)
	}
	if result.OriginalWidth != 3000 || result.OriginalHeight != 3000 {
		t.Fatalf(
			"original dimensions = %d×%d",
			result.OriginalWidth,
			result.OriginalHeight,
		)
	}
	decoded, _, err := image.Decode(bytes.NewReader(dataURLPayload(t, result.DataURL)))
	if err != nil {
		t.Fatalf("decode prepared image: %v", err)
	}
	if decoded.Bounds().Dx() != result.Width ||
		decoded.Bounds().Dy() != result.Height {
		t.Fatalf("decoded dimensions = %v", decoded.Bounds())
	}
}

// TestPrepareRejectsNonImage 验证非图片内容返回错误。
func TestPrepareRejectsNonImage(t *testing.T) {
	_, err := Prepare([]byte("plain text"), "text/plain")
	if err == nil {
		t.Fatal("Prepare() accepted non-image content")
	}
}

// TestPrepareRejectsOversizedInput 验证原始文件超过字节上限时拒绝读取。
func TestPrepareRejectsOversizedInput(t *testing.T) {
	_, err := Prepare(make([]byte, MaxInputBytes+1), "image/png")
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("Prepare() error = %v, want size error", err)
	}
}

// encodedPNG 生成指定尺寸的纯色 PNG。
func encodedPNG(t *testing.T, width int, height int) []byte {
	t.Helper()
	source := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			source.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, source); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buffer.Bytes()
}

// dataURLPayload 解码 data URL 的 base64 内容。
func dataURLPayload(t *testing.T, value string) []byte {
	t.Helper()
	_, payload, ok := strings.Cut(value, ",")
	if !ok {
		t.Fatalf("data URL has no comma: %q", value)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatalf("decode data URL: %v", err)
	}
	return decoded
}
