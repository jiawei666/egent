package bridge

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// 每个字符显示上下两个模块，保留四周的白边。奇数高度的最后一行下半格补白。
func terminalQR(secret string) (string, error) {
	qr, err := qrcode.New("EGENT:1:"+secret, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bitmap := qr.Bitmap()
	var out strings.Builder
	out.WriteString("  \x1b[1mEgent\x1b[0m  ·  扫码配对\n")
	for y := 0; y < len(bitmap); y += 2 {
		out.WriteString("  \x1b[38;5;16;48;5;231m")
		for x, top := range bitmap[y] {
			bottom := y+1 < len(bitmap) && bitmap[y+1][x]
			switch {
			case top && bottom:
				out.WriteRune('█')
			case top:
				out.WriteRune('▀')
			case bottom:
				out.WriteRune('▄')
			default:
				out.WriteByte(' ')
			}
		}
		out.WriteString("\x1b[0m\n")
	}
	out.WriteString("  5 分钟内有效  ·  请勿分享\n")
	return out.String(), nil
}
