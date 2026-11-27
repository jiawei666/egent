package contextmgr

import (
	"strings"
	"testing"
)

// TestCompactionInstructionHasAllSectionsInOrder 验证压缩指令包含固定顺序的章节。
func TestCompactionInstructionHasAllSectionsInOrder(t *testing.T) {
	t.Parallel()

	sections := []string{
		"## Primary Request and Intent",
		"## Key Technical Concepts",
		"## Files and Code",
		"## Errors and Fixes",
		"## Pending Jobs",
		"## Current Work",
		"## Next Step",
		"## Critical Context",
	}

	last := -1
	for _, section := range sections {
		index := strings.Index(CompactionInstruction, section)
		if index < 0 {
			t.Fatalf("CompactionInstruction is missing section %q", section)
		}
		if index <= last {
			t.Fatalf("section %q is out of order", section)
		}
		last = index
	}
}

// TestFrameSummaryWrapsTextWithCheckpointTags 验证摘要正文被检查点前后缀包裹。
func TestFrameSummaryWrapsTextWithCheckpointTags(t *testing.T) {
	t.Parallel()

	framed := FrameSummary("## Primary Request and Intent\n- build egent")
	if !strings.HasPrefix(framed, CheckpointPreamble) {
		t.Fatal("framed summary does not start with the checkpoint preamble")
	}
	if !strings.Contains(framed, SummaryOpenTag) {
		t.Fatal("framed summary has no opening tag")
	}
	if !strings.Contains(framed, "## Primary Request and Intent") {
		t.Fatal("framed summary lost the model output")
	}
	if !strings.Contains(framed, SummaryCloseTag) {
		t.Fatal("framed summary has no closing tag")
	}
	if strings.Index(framed, SummaryOpenTag) > strings.Index(framed, SummaryCloseTag) {
		t.Fatal("framed summary tags are out of order")
	}
}
