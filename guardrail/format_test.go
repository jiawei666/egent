package guardrail

import (
	"os/exec"
	"strings"
	"testing"
)

// TestGoFilesAreFormatted 验证仓库里的 Go 文件都过了 gofmt。
//
// 这条检查替代 AGENTS.md 里「使用 gofmt 格式化本次修改的文件」那句话：
// 格式化是命令能判定的事，不需要靠提醒。
func TestGoFilesAreFormatted(t *testing.T) {
	root, err := repoRoot()
	if err != nil {
		t.Fatalf("定位仓库根目录: %v", err)
	}
	paths, err := walkFiles(root, ".go")
	if err != nil {
		t.Fatalf("遍历 Go 文件: %v", err)
	}

	args := append([]string{"-l"}, paths...)
	output, err := exec.Command("gofmt", args...).Output()
	if err != nil {
		t.Fatalf("执行 gofmt: %v", err)
	}
	if unformatted := strings.TrimSpace(string(output)); unformatted != "" {
		t.Fatalf("以下文件未格式化，请运行 gofmt -w：\n%s", unformatted)
	}
}
