package tools

import (
	"fmt"
	"strings"

	"github.com/hexops/gotextdiff"
	"github.com/hexops/gotextdiff/myers"
	"github.com/hexops/gotextdiff/span"

	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

// newFileChange 根据改动前后的文本生成结构化文件改动。
func newFileChange(
	path string,
	kind agenttool.FileChangeKind,
	before string,
	after string,
) agenttool.FileChange {
	edits := myers.ComputeEdits(span.URIFromPath(path), before, after)
	unified := gotextdiff.ToUnified("a/"+path, "b/"+path, before, edits)
	diff := fmt.Sprint(unified)
	added, removed := countDiffLines(diff)
	return agenttool.FileChange{
		Path:         path,
		Kind:         kind,
		UnifiedDiff:  diff,
		AddedLines:   added,
		RemovedLines: removed,
	}
}

// countDiffLines 统计统一 diff 中的新增行和删除行。
func countDiffLines(diff string) (int, int) {
	added := 0
	removed := 0
	for _, line := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}
