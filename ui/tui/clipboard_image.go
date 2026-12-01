package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	goruntime "runtime"
	"strings"
)

// errClipboardImageUnavailable 表示系统剪贴板中没有可读取的图片。
var errClipboardImageUnavailable = errors.New("clipboard does not contain an image")

// clipboardImage 是从系统剪贴板读取到的图片内容。
type clipboardImage struct {
	// Data 是图片二进制内容。
	Data []byte
	// MediaType 是识别出的图片 MIME 类型。
	MediaType string
	// FileName 是附加图片时使用的文件名。
	FileName string
}

// readClipboardImage 读取系统剪贴板中的图片，由调用方统一预处理。
func readClipboardImage(ctx context.Context) (clipboardImage, error) {
	var (
		data []byte
		err  error
	)
	switch goruntime.GOOS {
	case "darwin":
		data, err = readClipboardImageDarwin(ctx)
	case "linux":
		data, err = readClipboardImageLinux(ctx)
	case "windows":
		data, err = readClipboardImageWindows(ctx)
	default:
		return clipboardImage{}, fmt.Errorf(
			"clipboard images are not supported on %s",
			goruntime.GOOS,
		)
	}
	if err != nil {
		return clipboardImage{}, err
	}
	if len(data) == 0 {
		return clipboardImage{}, errClipboardImageUnavailable
	}
	mediaType := http.DetectContentType(data)
	if !strings.HasPrefix(mediaType, "image/") {
		return clipboardImage{}, errClipboardImageUnavailable
	}
	return clipboardImage{
		Data:      data,
		MediaType: mediaType,
		FileName:  clipboardImageFileName(mediaType),
	}, nil
}

// readClipboardImageDarwin 通过 macOS 自带的脚本桥读取并统一转换为 PNG。
func readClipboardImageDarwin(ctx context.Context) ([]byte, error) {
	const script = `
ObjC.import("AppKit");
const pasteboard = $.NSPasteboard.generalPasteboard;
let data = pasteboard.dataForType($.NSPasteboardTypePNG);
if (data.isNil()) {
  const tiff = pasteboard.dataForType($.NSPasteboardTypeTIFF);
  if (!tiff.isNil()) {
    const representation = $.NSBitmapImageRep.imageRepWithData(tiff);
    if (!representation.isNil()) {
      data = representation.representationUsingTypeProperties(
        $.NSPNGFileType,
        $({})
      );
    }
  }
}
if (data.isNil() || data.length === 0) {
  "";
} else {
  data.base64EncodedStringWithOptions(0).js;
}
`
	command := exec.CommandContext(
		ctx,
		"osascript",
		"-l",
		"JavaScript",
		"-e",
		script,
	)
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("read clipboard image: %w", err)
	}
	encoded := strings.TrimSpace(string(output))
	if encoded == "" {
		return nil, errClipboardImageUnavailable
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode clipboard image: %w", err)
	}
	return data, nil
}

// readClipboardImageLinux 依次尝试 Wayland 和 X11 剪贴板图片命令。
func readClipboardImageLinux(ctx context.Context) ([]byte, error) {
	candidates := []struct {
		// name 是可执行文件名。
		name string
		// args 是读取 PNG 所需的命令参数。
		args []string
	}{
		{name: "wl-paste", args: []string{"--no-newline", "--type", "image/png"}},
		{name: "xclip", args: []string{"-selection", "clipboard", "-t", "image/png", "-o"}},
	}
	for _, candidate := range candidates {
		if _, err := exec.LookPath(candidate.name); err != nil {
			continue
		}
		data, err := exec.CommandContext(
			ctx,
			candidate.name,
			candidate.args...,
		).Output()
		if err != nil {
			continue
		}
		if len(data) > 0 {
			return data, nil
		}
	}
	return nil, errClipboardImageUnavailable
}

// readClipboardImageWindows 使用 PowerShell 把 Windows 剪贴板图片编码为 PNG。
func readClipboardImageWindows(ctx context.Context) ([]byte, error) {
	const script = `
Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing
$image = [System.Windows.Forms.Clipboard]::GetImage()
if ($null -eq $image) { exit 2 }
$stream = New-Object System.IO.MemoryStream
$image.Save($stream, [System.Drawing.Imaging.ImageFormat]::Png)
[Convert]::ToBase64String($stream.ToArray())
`
	command := exec.CommandContext(
		ctx,
		"powershell",
		"-NoProfile",
		"-NonInteractive",
		"-STA",
		"-Command",
		script,
	)
	output, err := command.Output()
	if err != nil {
		return nil, errClipboardImageUnavailable
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(output)))
	if err != nil {
		return nil, fmt.Errorf("decode clipboard image: %w", err)
	}
	return data, nil
}

// clipboardImageFileName 根据图片 MIME 类型返回附件文件名。
func clipboardImageFileName(mediaType string) string {
	switch mediaType {
	case "image/png":
		return "clipboard.png"
	case "image/jpeg":
		return "clipboard.jpg"
	case "image/gif":
		return "clipboard.gif"
	case "image/webp":
		return "clipboard.webp"
	default:
		return "clipboard"
	}
}
