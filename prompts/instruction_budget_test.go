package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRepositoryAgentsFileFitsBudget 验证仓库自己的 AGENTS.md 不会被注入上限截断。
//
// 注入时按字节截断，中文一个字三字节，很容易悄悄超限：超限后文件尾部整段不进模型，
// 谁也不知道被丢的是哪一节。这条用例把「预算」变成会失败的检查，改文档的人必须
// 顺手删掉等量的旧内容，而不是继续追加。
func TestRepositoryAgentsFileFitsBudget(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	path := filepath.Join(root, "AGENTS.md")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("读取 AGENTS.md: %v", err)
	}
	if info.Size() > maxAgentInstructionsBytes {
		t.Fatalf(
			"AGENTS.md 有 %d 字节，超过注入上限 %d 字节，尾部内容会被截断：请删掉等量的旧内容而不是继续追加",
			info.Size(), maxAgentInstructionsBytes,
		)
	}

	instructions, err := loadAgentInstructions(root, root)
	if err != nil {
		t.Fatalf("加载 AGENTS.md: %v", err)
	}
	if len(instructions) != 1 {
		t.Fatalf("期望只加载仓库根目录的 AGENTS.md，实际 %d 个", len(instructions))
	}
	if strings.Contains(instructions[0].Content, "Content truncated") {
		t.Fatal("AGENTS.md 注入时被截断")
	}
}
