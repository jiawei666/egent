package tui

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// TestBlendHexMixesChannels 验证按不透明度把强调色混入背景色。
func TestBlendHexMixesChannels(t *testing.T) {
	tests := []struct {
		// name 是子测试名称。
		name string
		// base 是底色。
		base string
		// tint 是叠加色。
		tint string
		// alpha 是叠加不透明度。
		alpha float64
		// want 是期望结果。
		want string
	}{
		{"opaque base", "#000000", "#FFFFFF", 0, "#000000"},
		{"fully tinted", "#000000", "#FFFFFF", 1, "#FFFFFF"},
		{"quarter tint", "#000000", "#FFFFFF", 0.25, "#404040"},
		{"half tint", "#1E1E24", "#FFFFFF", 0.5, "#8F8F92"},
		{"alpha below zero", "#101010", "#FFFFFF", -1, "#101010"},
		{"alpha above one", "#101010", "#FFFFFF", 2, "#FFFFFF"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := blendHex(test.base, test.tint, test.alpha)
			if got != test.want {
				t.Fatalf("blendHex(%q, %q, %v) = %q, want %q",
					test.base, test.tint, test.alpha, got, test.want)
			}
		})
	}
}

// TestBlendHexFallsBackOnInvalidColor 验证颜色非法时退回仍可用的那一方。
func TestBlendHexFallsBackOnInvalidColor(t *testing.T) {
	if got := blendHex("not-a-color", "#123456", 0.5); got != "#123456" {
		t.Fatalf("blendHex with invalid base = %q, want the tint color", got)
	}
	if got := blendHex("#123456", "not-a-color", 0.5); got != "#123456" {
		t.Fatalf("blendHex with invalid tint = %q, want the base color", got)
	}
}

// TestSurfaceColorsStayTranslucent 验证所有铺底的表面都接近终端背景，
// 只比背景浅一层或暗一层，不会出现整块实色。
func TestSurfaceColorsStayTranslucent(t *testing.T) {
	colors := currentPalette()
	background := terminalBackground()

	tests := []struct {
		// name 是表面名称。
		name string
		// surface 是表面底色。
		surface string
		// maximum 是允许与背景相差的最大通道差值。
		maximum int
	}{
		{"user block", colors.userBlockBackground, 0x40},
		{"selection", colors.selectionSurface, 0x40},
		{"code", colors.codeSurface, 0x40},
		{"diff add", colors.diffAddSurface, 0x60},
		{"diff remove", colors.diffRemoveSurface, 0x60},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			distance := maxChannelDistance(t, test.surface, background)
			if distance == 0 {
				t.Fatalf("surface = %q, want a visible layer above %q",
					test.surface, background)
			}
			if distance > test.maximum {
				t.Fatalf("surface = %q is %d away from %q, want at most %d",
					test.surface, distance, background, test.maximum)
			}
		})
	}
}

// TestUserBlockUsesBodyTextColor 验证用户输入块在薄层底色上使用正文色，
// 不再用反相的深色文字撑出高对比色块。
func TestUserBlockUsesBodyTextColor(t *testing.T) {
	colors := currentPalette()
	if colors.userBlockForeground != colors.text {
		t.Fatalf("user block foreground = %q, want body text color %q",
			colors.userBlockForeground, colors.text)
	}
}

// TestLightSurfaceColorsStayTranslucent 验证浅色终端同样使用靠近背景的薄层底色。
func TestLightSurfaceColorsStayTranslucent(t *testing.T) {
	dark := lipgloss.HasDarkBackground()
	lipgloss.SetHasDarkBackground(false)
	t.Cleanup(func() {
		lipgloss.SetHasDarkBackground(dark)
	})

	colors := currentPalette()
	if colors.userBlockForeground != colors.text {
		t.Fatalf("light user block foreground = %q, want body text color %q",
			colors.userBlockForeground, colors.text)
	}
	for name, surface := range map[string]string{
		"user block": colors.userBlockBackground,
		"selection":  colors.selectionSurface,
		"code":       colors.codeSurface,
	} {
		if colors := maxChannelDistance(t, surface, fallbackLightBackground); colors > 0x40 {
			t.Fatalf("light %s surface = %q, want a subtle layer above the background",
				name, surface)
		}
	}
}

// maxChannelDistance 返回两个颜色之间最大的单通道差值。
func maxChannelDistance(t *testing.T, left string, right string) int {
	t.Helper()
	leftRed, leftGreen, leftBlue, leftOK := parseHexColor(left)
	rightRed, rightGreen, rightBlue, rightOK := parseHexColor(right)
	if !leftOK || !rightOK {
		t.Fatalf("parse colors %q and %q", left, right)
	}
	return max(
		absInt(leftRed-rightRed),
		max(absInt(leftGreen-rightGreen), absInt(leftBlue-rightBlue)),
	)
}

// absInt 返回整数的绝对值。
func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}
