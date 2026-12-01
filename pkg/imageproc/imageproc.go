// Package imageproc 负责在图片进入模型上下文前执行尺寸限制和重新编码。
package imageproc

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"math"
	"strings"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	// MaxInputBytes 是单张图片允许读取的原始字节上限。
	MaxInputBytes = 20 << 20
	// MaxOutputBytes 是编码后图片字节的上限。
	MaxOutputBytes = 10 << 20
	// MaxInputPixels 是解码前允许的原始像素总数上限。
	MaxInputPixels = 40_000_000
	// MaxDimension 是图片进入模型上下文后的最大宽或高。
	MaxDimension = 2048
	// MaxPixels 是图片进入模型上下文后的最大像素总数。
	//
	// 该上限与 Codex 高细节图片约 2500 个 32×32 patch 的预算一致。
	MaxPixels = 2_560_000
	// jpegQuality 是重新编码 JPEG 时使用的固定质量。
	jpegQuality = 85
)

// Result 是一次图片预处理的结果。
type Result struct {
	// DataURL 是可以直接传给 image_url 字段的 data URL。
	DataURL string
	// MediaType 是编码后图片的 MIME 类型。
	MediaType string
	// Width 是编码后的图片宽度。
	Width int
	// Height 是编码后的图片高度。
	Height int
	// OriginalWidth 是输入图片的原始宽度。
	OriginalWidth int
	// OriginalHeight 是输入图片的原始高度。
	OriginalHeight int
	// Resized 表示图片尺寸是否发生了变化。
	Resized bool
}

// Prepare 校验图片大小，并在需要时缩放和重新编码为 data URL。
func Prepare(data []byte, mediaType string) (Result, error) {
	if len(data) == 0 {
		return Result{}, fmt.Errorf("image is empty")
	}
	if len(data) > MaxInputBytes {
		return Result{}, fmt.Errorf(
			"image is too large: %d bytes, max %d bytes",
			len(data),
			MaxInputBytes,
		)
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("decode image header: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 {
		return Result{}, fmt.Errorf("image has invalid dimensions")
	}
	if int64(config.Width)*int64(config.Height) > MaxInputPixels {
		return Result{}, fmt.Errorf(
			"image has too many pixels: %d×%d, max %d pixels",
			config.Width,
			config.Height,
			MaxInputPixels,
		)
	}

	decoded, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, fmt.Errorf("decode image: %w", err)
	}
	if decodedFormat != "" {
		format = decodedFormat
	}
	mediaType = canonicalMediaType(format, mediaType)

	width, height := targetDimensions(
		decoded.Bounds().Dx(),
		decoded.Bounds().Dy(),
	)
	resized := width != config.Width || height != config.Height

	if !resized && canPreserveSource(format) && len(data) <= MaxOutputBytes {
		return Result{
			DataURL:        dataURL(mediaType, data),
			MediaType:      mediaType,
			Width:          config.Width,
			Height:         config.Height,
			OriginalWidth:  config.Width,
			OriginalHeight: config.Height,
		}, nil
	}

	prepared := decoded
	if resized {
		prepared = resize(decoded, width, height)
	}

	encoded, encodedType, err := encodeWithinLimit(prepared, format)
	if err != nil {
		return Result{}, err
	}
	return Result{
		DataURL:        dataURL(encodedType, encoded),
		MediaType:      encodedType,
		Width:          width,
		Height:         height,
		OriginalWidth:  config.Width,
		OriginalHeight: config.Height,
		Resized:        resized,
	}, nil
}

// targetDimensions 按最大边和像素预算等比缩小图片。
func targetDimensions(width int, height int) (int, int) {
	if width <= 0 || height <= 0 {
		return 1, 1
	}
	scale := 1.0
	longest := max(width, height)
	if longest > MaxDimension {
		scale = float64(MaxDimension) / float64(longest)
	}
	scaledWidth := max(1, int(float64(width)*scale))
	scaledHeight := max(1, int(float64(height)*scale))
	if int64(scaledWidth)*int64(scaledHeight) > MaxPixels {
		scale *= math.Sqrt(
			float64(MaxPixels) / float64(scaledWidth) / float64(scaledHeight),
		)
		scaledWidth = max(1, int(float64(width)*scale))
		scaledHeight = max(1, int(float64(height)*scale))
	}
	return scaledWidth, scaledHeight
}

// resize 使用高质量插值生成目标尺寸图片。
func resize(source image.Image, width int, height int) *image.RGBA {
	target := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.CatmullRom.Scale(target, target.Bounds(), source, source.Bounds(), draw.Src, nil)
	return target
}

// encodeWithinLimit 在字节预算内编码图片。
func encodeWithinLimit(source image.Image, format string) ([]byte, string, error) {
	if format == "jpeg" {
		encoded, err := encodeJPEG(source, jpegQuality)
		if err != nil {
			return nil, "", err
		}
		if len(encoded) <= MaxOutputBytes {
			return encoded, "image/jpeg", nil
		}
	}

	encoded, err := encodePNG(source)
	if err != nil {
		return nil, "", err
	}
	if len(encoded) <= MaxOutputBytes {
		return encoded, "image/png", nil
	}

	for _, quality := range []int{80, 70, 60} {
		encoded, err = encodeJPEG(source, quality)
		if err != nil {
			return nil, "", err
		}
		if len(encoded) <= MaxOutputBytes {
			return encoded, "image/jpeg", nil
		}
	}
	return nil, "", fmt.Errorf(
		"encoded image is too large: more than %d bytes",
		MaxOutputBytes,
	)
}

// encodePNG 把图片编码为 PNG。
func encodePNG(source image.Image) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := encoder.Encode(&buffer, source); err != nil {
		return nil, fmt.Errorf("encode png: %w", err)
	}
	return buffer.Bytes(), nil
}

// encodeJPEG 把图片编码为白底 JPEG。
func encodeJPEG(source image.Image, quality int) ([]byte, error) {
	var buffer bytes.Buffer
	if err := jpeg.Encode(&buffer, flattenAlpha(source), &jpeg.Options{
		Quality: quality,
	}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buffer.Bytes(), nil
}

// flattenAlpha 把透明图片铺到白色背景上，避免 JPEG 编码出现黑底。
func flattenAlpha(source image.Image) image.Image {
	if !hasTransparency(source) {
		return source
	}
	target := image.NewRGBA(source.Bounds())
	draw.Draw(target, target.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(target, target.Bounds(), source, source.Bounds().Min, draw.Over)
	return target
}

// hasTransparency 判断图片是否包含非完全不透明像素。
func hasTransparency(source image.Image) bool {
	if opaque, ok := source.(interface{ Opaque() bool }); ok {
		return !opaque.Opaque()
	}
	bounds := source.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := source.At(x, y).RGBA()
			if alpha != 0xffff {
				return true
			}
		}
	}
	return false
}

// canonicalMediaType 根据实际解码格式返回稳定的 MIME 类型。
func canonicalMediaType(format string, fallback string) string {
	switch strings.ToLower(format) {
	case "jpeg", "jpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		fallback = strings.TrimSpace(strings.ToLower(fallback))
		if strings.HasPrefix(fallback, "image/") {
			return fallback
		}
		return "application/octet-stream"
	}
}

// canPreserveSource 判断图片格式是否可以安全保留原始字节。
func canPreserveSource(format string) bool {
	switch strings.ToLower(format) {
	case "jpeg", "jpg", "png", "webp":
		return true
	default:
		return false
	}
}

// dataURL 把图片字节包装为 base64 data URL。
func dataURL(mediaType string, data []byte) string {
	return "data:" + mediaType + ";base64," +
		base64.StdEncoding.EncodeToString(data)
}

