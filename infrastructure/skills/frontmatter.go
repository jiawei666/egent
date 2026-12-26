package skills

import (
	"fmt"
	"regexp"
	"strings"
)

// skillNamePattern 是技能名称必须满足的 kebab-case 形式。
var skillNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// frontmatterDelimiter 是分隔 frontmatter 与正文的围栏行。
const frontmatterDelimiter = "---"

// validateSkillName 校验技能名称是否符合 kebab-case 约定。
func validateSkillName(name string) error {
	if name == "" {
		return fmt.Errorf("skills: name is required")
	}
	if !skillNamePattern.MatchString(name) {
		return fmt.Errorf(
			"skills: name %q must be lowercase kebab-case",
			name,
		)
	}
	return nil
}

// parseSkillFile 拆分 SKILL.md 的 frontmatter 字段与正文。
//
// 只支持 `key: value` 以及 `|`、`>` 两种块标量，足以表达现有技能定义；
// 不引入 YAML 依赖。
func parseSkillFile(content string) (map[string]string, string, error) {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimPrefix(normalized, "\ufeff")

	lines := strings.Split(normalized, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != frontmatterDelimiter {
		return nil, "", fmt.Errorf("skills: missing frontmatter")
	}

	end := -1
	for index := 1; index < len(lines); index++ {
		if strings.TrimSpace(lines[index]) != frontmatterDelimiter {
			continue
		}
		end = index
		break
	}
	if end < 0 {
		return nil, "", fmt.Errorf("skills: frontmatter is not closed")
	}

	fields, err := parseFrontmatterFields(lines[1:end])
	if err != nil {
		return nil, "", err
	}
	body := strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	return fields, body, nil
}

// parseFrontmatterFields 逐行解析 frontmatter 的顶层字段。
func parseFrontmatterFields(lines []string) (map[string]string, error) {
	values := make(map[string]string, len(lines))
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			// 缩进行属于上一字段的嵌套映射或块内容，本包只读取顶层标量字段。
			continue
		}

		key, raw, found := strings.Cut(line, ":")
		if !found {
			return nil, fmt.Errorf(
				"skills: frontmatter line is not a key/value pair: %q",
				trimmed,
			)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("skills: frontmatter key is empty")
		}
		raw = strings.TrimSpace(raw)

		if isBlockScalarHeader(raw) {
			block := make([]string, 0, 4)
			for index+1 < len(lines) && isBlockScalarLine(lines[index+1]) {
				index++
				block = append(block, lines[index])
			}
			values[key] = renderBlockScalar(block, strings.HasPrefix(raw, ">"), raw)
			continue
		}
		values[key] = unquoteScalar(raw)
	}
	return values, nil
}

// isBlockScalarHeader 报告字段值是否使用块标量语法。
func isBlockScalarHeader(raw string) bool {
	if raw == "" {
		return false
	}
	switch raw[0] {
	case '|', '>':
	default:
		return false
	}
	for _, char := range raw[1:] {
		if char != '-' && char != '+' {
			return false
		}
	}
	return true
}

// isBlockScalarLine 报告该行是否属于块标量内容。
func isBlockScalarLine(line string) bool {
	return strings.TrimSpace(line) == "" ||
		strings.HasPrefix(line, " ") ||
		strings.HasPrefix(line, "\t")
}

// renderBlockScalar 把块标量内容还原为单段文本。
func renderBlockScalar(block []string, folded bool, header string) string {
	if len(block) > 0 {
		indent := countIndent(block[0])
		for _, line := range block {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if current := countIndent(line); current < indent {
				indent = current
			}
		}
		for index, line := range block {
			if len(line) >= indent {
				block[index] = line[indent:]
			} else {
				block[index] = strings.TrimSpace(line)
			}
		}
	}

	for len(block) > 0 && strings.TrimSpace(block[len(block)-1]) == "" {
		block = block[:len(block)-1]
	}

	var value string
	if folded {
		value = strings.Join(block, " ")
	} else {
		value = strings.Join(block, "\n")
	}
	// 单个换行结尾对应 YAML 的 clip 行为，显式 strip 时才去掉。
	if !strings.HasSuffix(header, "-") {
		value = strings.TrimSpace(value)
	}
	return value
}

// countIndent 统计行首的空格和制表符数量。
func countIndent(line string) int {
	indent := 0
	for _, char := range line {
		if char != ' ' && char != '\t' {
			break
		}
		indent++
	}
	return indent
}

// unquoteScalar 去掉标量值的成对引号。
func unquoteScalar(raw string) string {
	if len(raw) < 2 {
		return raw
	}
	first := raw[0]
	last := raw[len(raw)-1]
	if first != last || (first != '"' && first != '\'') {
		return raw
	}
	inner := raw[1 : len(raw)-1]
	if first == '\'' {
		return strings.ReplaceAll(inner, "''", "'")
	}
	return strings.ReplaceAll(inner, `\"`, `"`)
}
