package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/jiawei666/egent/domain"
)

// renderPlanBlock 渲染当前轮次的结构化计划。
func (m *model) renderPlanBlock(current *block, width int) string {
	if current == nil || current.plan == nil {
		return ""
	}
	update := current.plan
	completed := update.CompletedSteps()
	total := len(update.Plan)

	header := "  " + m.theme.tool.Render(textPlanTitle) + "  " +
		m.theme.toolMeta.Render(fmt.Sprintf(
			textPlanProgressFormat,
			completed,
			total,
		))
	lines := []string{ansi.Truncate(header, width, "…")}

	if explanation := oneLine(update.Explanation); explanation != "" {
		wrapped := wrapPlain(
			textPlanExplanation+explanation,
			max(1, width-4),
		)
		for _, line := range strings.Split(wrapped, "\n") {
			lines = append(lines, "    "+m.theme.faint.Render(line))
		}
	}
	if total == 0 {
		lines = append(lines, "    "+m.theme.faint.Render(textPlanEmpty))
		return strings.Join(lines, "\n")
	}

	for _, step := range update.Plan {
		marker, markerStyle, textStyle := planStepStyle(m, step.Status)
		wrapped := wrapPlain(oneLine(step.Step), max(1, width-8))
		for index, line := range strings.Split(wrapped, "\n") {
			prefix := "    " + markerStyle.Render(marker) + " "
			if index > 0 {
				prefix = "      "
			}
			lines = append(lines, prefix+textStyle.Render(line))
		}
	}
	return strings.Join(lines, "\n")
}

// planStepStyle 返回步骤标记、标记样式和正文样式。
func planStepStyle(
	m *model,
	status domain.PlanStatus,
) (string, lipgloss.Style, lipgloss.Style) {
	switch status {
	case domain.PlanStatusCompleted:
		return "✓", m.theme.success, m.theme.muted
	case domain.PlanStatusInProgress:
		return "◐", m.theme.warning, m.theme.text
	default:
		return "○", m.theme.faint, m.theme.faint
	}
}
