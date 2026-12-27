package bridge

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// 固定入口只传版本与 Base32 邀请。60 个大写字母数字模式字符可放入版本 3。
// 每格两个空格，以背景色填满字符单元，不依赖字体的半块字形或终端主题。
func terminalQR(secret string) (string, error) {
	qr, err := qrcode.New("EGENT:1:"+secret, qrcode.Medium)
	if err != nil {
		return "", err
	}
	var out strings.Builder
	for _, row := range qr.Bitmap() {
		for i, black := range row {
			if i == 0 || row[i-1] != black {
				if black {
					out.WriteString("\x1b[48;5;16m")
				} else {
					out.WriteString("\x1b[48;5;231m")
				}
			}
			out.WriteString("  ")
		}
		out.WriteString("\x1b[0m\n")
	}
	return out.String(), nil
}
