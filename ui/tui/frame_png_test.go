package tui

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

const (
	// frameCellWidth 是帧图片中一个单元格的像素宽度。
	frameCellWidth = 7
	// frameCellHeight 是帧图片中一个单元格的像素高度。
	frameCellHeight = 13
	// framePlaceholderAlpha 是缺少字形时占位方块的透明度。
	framePlaceholderAlpha = 0x70
)

// frameCell 是渲染成位图的一个终端单元格。
type frameCell struct {
	// text 是单元格字符，宽字符的第二列保留空格。
	text rune
	// foreground 是单元格前景色。
	foreground color.RGBA
	// background 是单元格背景色。
	background color.RGBA
}

// frameStyle 是解析 ANSI 时维护的当前样式。
type frameStyle struct {
	// defaultForeground 是终端默认前景色。
	defaultForeground color.RGBA
	// defaultBackground 是终端默认背景色。
	defaultBackground color.RGBA
	// foreground 是当前前景色。
	foreground color.RGBA
	// background 是当前背景色。
	background color.RGBA
	// reverse 表示当前启用了反色。
	reverse bool
}

// frameBasicColors 是 ANSI 前 16 色，按终端常规色板取值。
var frameBasicColors = [16]color.RGBA{
	{0x1E, 0x1E, 0x24, 0xFF}, {0xC5, 0x35, 0x42, 0xFF},
	{0x3E, 0xA5, 0x5C, 0xFF}, {0xC9, 0x9A, 0x2E, 0xFF},
	{0x45, 0x6D, 0xD8, 0xFF}, {0x9A, 0x5C, 0xC4, 0xFF},
	{0x39, 0xA5, 0xB5, 0xFF}, {0xD6, 0xD6, 0xDC, 0xFF},
	{0x6E, 0x6E, 0x7A, 0xFF}, {0xF2, 0x6D, 0x7A, 0xFF},
	{0x6F, 0xD1, 0x8B, 0xFF}, {0xF2, 0xC7, 0x4C, 0xFF},
	{0x6F, 0x94, 0xF5, 0xFF}, {0xC6, 0x8C, 0xE8, 0xFF},
	{0x62, 0xC8, 0xD8, 0xFF}, {0xFF, 0xFF, 0xFF, 0xFF},
}

// parseFrameCells 把带 ANSI 样式的界面输出解析成单元格网格。
func parseFrameCells(
	input string,
	foreground color.RGBA,
	background color.RGBA,
) [][]frameCell {
	style := frameStyle{
		defaultForeground: foreground,
		defaultBackground: background,
		foreground:        foreground,
		background:        background,
	}
	rows := make([][]frameCell, 0, 32)
	row := make([]frameCell, 0, 96)
	write := func(current rune, width int) {
		cell := frameCell{
			text:       current,
			foreground: style.foreground,
			background: style.background,
		}
		if style.reverse {
			cell.foreground, cell.background = cell.background, cell.foreground
		}
		row = append(row, cell)
		for index := 1; index < width; index++ {
			row = append(row, frameCell{
				text:       ' ',
				foreground: cell.foreground,
				background: cell.background,
			})
		}
	}

	for index := 0; index < len(input); {
		switch {
		case strings.HasPrefix(input[index:], "\x1b]"):
			index = skipFrameOSC(input, index)
		case strings.HasPrefix(input[index:], "\x1b["):
			end := index + 2
			for end < len(input) && (input[end] < 0x40 || input[end] > 0x7e) {
				end++
			}
			if end < len(input) && input[end] == 'm' {
				applyFrameSGR(&style, input[index+2:end])
			}
			index = min(end+1, len(input))
		case input[index] == '\x1b':
			index = min(index+2, len(input))
		case input[index] == '\n':
			rows = append(rows, row)
			row = make([]frameCell, 0, 96)
			index++
		case input[index] == '\r':
			index++
		default:
			current, size := utf8.DecodeRuneInString(input[index:])
			write(current, max(1, ansi.StringWidth(string(current))))
			index += size
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

// skipFrameOSC 跳过一段 OSC 序列，返回其后的起始位置。
func skipFrameOSC(input string, start int) int {
	for index := start + 2; index < len(input); index++ {
		if input[index] == '\a' {
			return index + 1
		}
		if input[index] == '\x1b' && index+1 < len(input) && input[index+1] == '\\' {
			return index + 2
		}
	}
	return len(input)
}

// applyFrameSGR 按 SGR 参数更新当前样式，只处理渲染需要的子集。
func applyFrameSGR(style *frameStyle, body string) {
	if body == "" {
		body = "0"
	}
	params := strings.Split(body, ";")
	for index := 0; index < len(params); index++ {
		value, err := strconv.Atoi(strings.TrimSpace(params[index]))
		if err != nil {
			continue
		}
		switch {
		case value == 0:
			style.foreground = style.defaultForeground
			style.background = style.defaultBackground
			style.reverse = false
		case value == 7:
			style.reverse = true
		case value == 27:
			style.reverse = false
		case value == 39:
			style.foreground = style.defaultForeground
		case value == 49:
			style.background = style.defaultBackground
		case value >= 30 && value <= 37:
			style.foreground = frameBasicColors[value-30]
		case value >= 90 && value <= 97:
			style.foreground = frameBasicColors[value-90+8]
		case value >= 40 && value <= 47:
			style.background = frameBasicColors[value-40]
		case value >= 100 && value <= 107:
			style.background = frameBasicColors[value-100+8]
		case value == 38 || value == 48:
			index = applyFrameExtendedColor(style, params, index, value == 48)
		}
	}
}

// applyFrameExtendedColor 解析 256 色和真彩色参数，返回消费到的参数下标。
func applyFrameExtendedColor(
	style *frameStyle,
	params []string,
	index int,
	background bool,
) int {
	colorAt := func(offset int) (int, bool) {
		if index+offset >= len(params) {
			return 0, false
		}
		value, err := strconv.Atoi(strings.TrimSpace(params[index+offset]))
		return value, err == nil
	}
	mode, ok := colorAt(1)
	if !ok {
		return index
	}
	var value color.RGBA
	switch mode {
	case 5:
		index256, valid := colorAt(2)
		if !valid {
			return index + 1
		}
		value = frame256Color(index256)
		index += 2
	case 2:
		red, redOK := colorAt(2)
		green, greenOK := colorAt(3)
		blue, blueOK := colorAt(4)
		if !redOK || !greenOK || !blueOK {
			return index + 1
		}
		value = color.RGBA{uint8(red), uint8(green), uint8(blue), 0xFF}
		index += 4
	default:
		return index + 1
	}
	if background {
		style.background = value
	} else {
		style.foreground = value
	}
	return index
}

// frame256Color 按 xterm 规则把 256 色下标转换为 RGB。
func frame256Color(index int) color.RGBA {
	switch {
	case index < 0:
		return frameBasicColors[0]
	case index < 16:
		return frameBasicColors[index]
	case index < 232:
		levels := [6]uint8{0, 95, 135, 175, 215, 255}
		value := index - 16
		return color.RGBA{
			levels[value/36], levels[value/6%6], levels[value%6], 0xFF,
		}
	default:
		gray := uint8(min(255, 8+10*(index-232)))
		return color.RGBA{gray, gray, gray, 0xFF}
	}
}

// writeFramePNG 把单元格网格画成 PNG 图片并写出到指定路径。
func writeFramePNG(t *testing.T, path string, cells [][]frameCell) {
	t.Helper()
	columns := 0
	for _, row := range cells {
		columns = max(columns, len(row))
	}
	width := max(1, columns*frameCellWidth+1)
	height := max(1, len(cells)*frameCellHeight+1)
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	face := basicfont.Face7x13
	ascent := face.Metrics().Ascent

	for rowIndex, row := range cells {
		for columnIndex, cell := range row {
			origin := image.Pt(columnIndex*frameCellWidth, rowIndex*frameCellHeight)
			area := image.Rect(
				origin.X, origin.Y,
				origin.X+frameCellWidth, origin.Y+frameCellHeight,
			)
			draw.Draw(canvas, area, image.NewUniform(cell.background), image.Point{}, draw.Src)
			if cell.text == ' ' || cell.text == 0 {
				continue
			}
			if _, _, ok := face.GlyphBounds(cell.text); ok {
				drawer := &font.Drawer{
					Dst:  canvas,
					Src:  image.NewUniform(cell.foreground),
					Face: face,
					Dot: fixed.Point26_6{
						X: fixed.I(origin.X),
						Y: fixed.I(origin.Y) + ascent,
					},
				}
				drawer.DrawString(string(cell.text))
				continue
			}
			if drawFrameLineGlyph(canvas, origin, cell) {
				continue
			}
			// 位图字体没有中文字形，用半透明方块占位，仍能看出配色和排版。
			placeholder := color.RGBA{
				cell.foreground.R, cell.foreground.G, cell.foreground.B,
				framePlaceholderAlpha,
			}
			inset := image.Rect(
				origin.X+1, origin.Y+2,
				origin.X+frameCellWidth-2, origin.Y+frameCellHeight-3,
			)
			draw.Draw(canvas, inset, image.NewUniform(placeholder), image.Point{}, draw.Over)
		}
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create frame directory: %v", err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatalf("create frame image: %v", err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			t.Fatalf("close frame image: %v", closeErr)
		}
	}()
	if err := png.Encode(file, canvas); err != nil {
		t.Fatalf("encode frame image: %v", err)
	}
}

// drawFrameLineGlyph 用像素线条近似边框和分隔线字符。
//
// 位图字体只有 ASCII 字形，边框字符会退化成占位色块，导致图片里的输入框
// 看起来是一整条实色；这里用横线与竖线还原它，报告是否已处理。
func drawFrameLineGlyph(canvas *image.RGBA, origin image.Point, cell frameCell) bool {
	middleX := origin.X + frameCellWidth/2
	middleY := origin.Y + frameCellHeight/2
	pen := image.NewUniform(cell.foreground)
	switch cell.text {
	case '─', '━', '═':
		draw.Draw(canvas, image.Rect(
			origin.X, middleY, origin.X+frameCellWidth, middleY+1,
		), pen, image.Point{}, draw.Src)
	case '│', '┃', '║':
		draw.Draw(canvas, image.Rect(
			middleX, origin.Y, middleX+1, origin.Y+frameCellHeight,
		), pen, image.Point{}, draw.Src)
	case '╭', '╮', '╰', '╯', '┌', '┐', '└', '┘':
		draw.Draw(canvas, image.Rect(
			middleX-1, middleY-1, middleX+1, middleY+1,
		), pen, image.Point{}, draw.Src)
	default:
		return false
	}
	return true
}
