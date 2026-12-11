package agent

import (
	"fmt"
	"strings"

	"github.com/jiawei666/egent/domain"
)

// defaultStepBudgetWarnings 返回未配置时使用的步数提醒阈值副本。
//
// 首项与旧版硬停步数一致，原本能跑完的轮次不会收到任何提醒；末项是硬停点。
func defaultStepBudgetWarnings() []int {
	return []int{100, 250, 450, 700, 1024}
}

// goalStepBudgetWarnings 返回目标续行轮次使用的固定阈值。
//
// 目标轮次是"进展单元"而不是整个任务：下一轮会自动接上，所以只保留硬停
// 前的一次提醒，硬停也比普通轮次更早——切早了几乎没有代价，切晚了会让
// 用户长时间看不到进度，也让控制权回不来。
func goalStepBudgetWarnings() []int {
	return []int{300, 400}
}

// stepBudget 保存一次轮次的步数提醒阈值，末项同时是硬停点。
type stepBudget struct {
	// warnings 是严格递增的提醒阈值。
	warnings []int
	// goal 表示这是目标续行轮次，提醒语义是"收口本轮"而不是"结束任务"。
	goal bool
}

// newStepBudget 校验并复制阈值列表。
func newStepBudget(warnings []int) (stepBudget, error) {
	if len(warnings) == 0 {
		return stepBudget{}, fmt.Errorf("agent: step budget warnings must not be empty")
	}
	previous := 1
	for _, warning := range warnings {
		if warning < 2 {
			return stepBudget{}, fmt.Errorf(
				"agent: step budget warnings must only contain integers >= 2",
			)
		}
		if warning <= previous {
			return stepBudget{}, fmt.Errorf(
				"agent: step budget warnings must be strictly increasing",
			)
		}
		previous = warning
	}
	return stepBudget{warnings: append([]int(nil), warnings...)}, nil
}

// hardStop 返回本轮的硬停步数。
func (b stepBudget) hardStop() int {
	if len(b.warnings) == 0 {
		return 0
	}
	return b.warnings[len(b.warnings)-1]
}

// isFinal 报告该步是否已经没有后续预算，需要禁用工具并收尾。
func (b stepBudget) isFinal(step int) bool {
	return step >= b.hardStop()
}

// isWarning 报告该步是否命中提醒阈值。
func (b stepBudget) isWarning(step int) bool {
	for _, warning := range b.warnings {
		if warning == step {
			return true
		}
	}
	return false
}

// isFinalWarning 报告该步是否命中最后一个阈值。
func (b stepBudget) isFinalWarning(step int) bool {
	return step == b.hardStop()
}

// notice 返回该步注入模型的运行时反馈，未命中阈值时返回空字符串。
func (b stepBudget) notice(step int) string {
	if !b.isWarning(step) {
		return ""
	}
	if b.goal {
		if b.isFinalWarning(step) {
			return fmt.Sprintf(
				"Runtime notice: this is the last step of this goal turn; the "+
					"turn budget ends at %d and tools are now disabled. Do not "+
					"request tools. Write a short handoff: what this turn "+
					"completed, what remains, and the concrete next action. The "+
					"goal stays active and the next turn continues automatically.",
				b.hardStop(),
			)
		}
		return fmt.Sprintf(
			"Runtime notice: this goal turn has used %d of %d steps, %d left. "+
				"Wrap up the work block in flight and note what remains and the "+
				"next concrete action. Do not start work that cannot finish "+
				"within the remaining steps.",
			step,
			b.hardStop(),
			b.hardStop()-step,
		)
	}
	if b.isFinalWarning(step) {
		return fmt.Sprintf(
			"Runtime notice: this is the last step of the turn; the step budget "+
				"ends at %d and tools are now disabled. Do not request tools. "+
				"Write the final response now: what you completed, what remains, "+
				"and where to resume.",
			b.hardStop(),
		)
	}
	if step == b.warnings[0] {
		return fmt.Sprintf(
			"Runtime notice: this turn has used %d steps. Before continuing, "+
				"check whether the current approach is still making progress "+
				"toward the request. If you can already answer, stop and write "+
				"the final response; if work remains, keep going with focused "+
				"steps and avoid repeating calls that already failed.",
			step,
		)
	}
	return fmt.Sprintf(
		"Runtime notice: this turn has used %d of %d steps, %d left. Do not "+
			"spend the remaining budget retrying an approach that is not "+
			"working: if a call keeps failing, change the strategy or the "+
			"arguments; if the task is larger than the remaining budget, stop "+
			"and report what is done, what remains, and where to resume.",
		step,
		b.hardStop(),
		b.hardStop()-step,
	)
}

// hasTextPart 报告分段列表中是否存在非空文本，用于判断收尾响应是否可用。
func hasTextPart(parts []domain.ContentPart) bool {
	for _, part := range parts {
		switch value := part.(type) {
		case domain.TextPart:
			if strings.TrimSpace(value.Text) != "" {
				return true
			}
		case *domain.TextPart:
			if value != nil && strings.TrimSpace(value.Text) != "" {
				return true
			}
		}
	}
	return false
}
