package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// farewellModel 构造一个已经展示过会话的界面状态，用于渲染告别页。
func farewellModel(t *testing.T) *model {
	t.Helper()
	current := newModel(
		context.Background(),
		nil,
		domain.Session{ID: "session-farewell"},
		nil,
		Options{
			AgentType:    domain.AgentTypeMain,
			SessionTitle: "问候",
			ModelName:    "test-model",
		},
	)
	current.width = 96
	current.sessionReady = true
	return current
}

// TestFarewellViewShowsLogoThanksAndSession 验证告别页包含字标、感谢语和会话信息。
func TestFarewellViewShowsLogoThanksAndSession(t *testing.T) {
	current := farewellModel(t)
	rendered := current.farewellView(current.width)

	for _, want := range []string{
		textFarewellThanks,
		textFarewellSessionLabel,
		textFarewellSessionIDLabel,
		textFarewellResumeLabel,
		textFarewellResume,
		"问候",
		"session-farewell",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("farewell view missing %q:\n%s", want, rendered)
		}
	}
	// 字标用的是欢迎页那一份六行字符画，取首行确认已经渲染出来。
	if plain := ansi.Strip(rendered); !strings.Contains(plain, welcomeWideLogo[0]) {
		t.Fatalf("farewell view missing logo:\n%s", plain)
	}
}

// TestFarewellViewNarrowTerminalUsesCompactLogo 验证窄屏退回紧凑字标。
func TestFarewellViewNarrowTerminalUsesCompactLogo(t *testing.T) {
	current := farewellModel(t)
	plain := ansi.Strip(current.farewellView(24))

	if strings.Contains(plain, welcomeWideLogo[0]) {
		t.Fatalf("narrow farewell view should not use the wide logo:\n%s", plain)
	}
	if !strings.Contains(plain, "egent") {
		t.Fatalf("narrow farewell view lost the wordmark:\n%s", plain)
	}
}

// TestFarewellViewSkipsSessionBeforeCreation 验证懒创建的空界面不给续接提示。
func TestFarewellViewSkipsSessionBeforeCreation(t *testing.T) {
	current := newModel(
		context.Background(),
		nil,
		domain.Session{},
		nil,
		Options{AgentType: domain.AgentTypeMain},
	)
	current.width = 96

	rendered := current.farewellView(current.width)
	if !strings.Contains(rendered, textFarewellThanks) {
		t.Fatalf("farewell view missing thanks:\n%s", rendered)
	}
	for _, unwanted := range []string{
		textFarewellSessionIDLabel,
		textFarewellResumeLabel,
	} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("farewell view should not show %q:\n%s", unwanted, rendered)
		}
	}
}

// TestWriteFarewellUsesFallbackWidth 验证没收到窗口尺寸时仍能打印告别页。
func TestWriteFarewellUsesFallbackWidth(t *testing.T) {
	current := farewellModel(t)
	current.width = 0
	var out bytes.Buffer
	current.writeFarewell(&out)

	if !strings.Contains(out.String(), textFarewellThanks) {
		t.Fatalf("farewell output = %q", out.String())
	}
}

// TestCloseShutsDownRuntime 验证退出时调用 Runtime 收尾。
//
// Ctrl+C 与 /exit 都是正常退出，统一走 close：会话占用和运行中的轮次
// 由 Runtime.Shutdown 同步收尾，不再由界面各自释放。
func TestCloseShutsDownRuntime(t *testing.T) {
	client := &slashTestClient{}
	current := newModel(
		context.Background(),
		client,
		domain.Session{ID: "session-close"},
		nil,
		Options{AgentType: domain.AgentTypeMain},
	)

	current.close()
	if client.shutdowns != 1 {
		t.Fatalf("Shutdown calls = %d, want 1", client.shutdowns)
	}
}

// TestCloseWithoutClientIsSafe 验证没有 Runtime 客户端时退出不会崩。
func TestCloseWithoutClientIsSafe(t *testing.T) {
	current := testModel(t)
	current.close()
}
