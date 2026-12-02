package skills

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/jiawei666/egent/domain"
)

const (
	// maxInjectBytes 是单条技能正文注入请求时的字节上限。
	//
	// 与 Codex 的 MAX_SKILL_PROMPT_BYTES 保持一致；超出部分截断并留下说明，
	// 避免一个超长 SKILL.md 挤占整轮上下文。
	maxInjectBytes = 8_000
	// skillMentionSigil 是用户点名技能的前缀字符。
	skillMentionSigil = '$'
)

// Expand 把用户输入里以 $技能名 点名的技能展开成注入消息。
//
// 返回的消息在原消息之后逐条追加，角色为 user、来源为 MessageSourceSkill，
// 正文按「名称 + 路径 + SKILL.md 内容」包装。未配置技能、没有点名或名称未知
// 时原样返回，不报错也不产生空消息。
func (c *Catalog) Expand(messages []domain.Message) []domain.Message {
	if c.Empty() {
		return messages
	}

	expanded := make([]domain.Message, 0, len(messages))
	seen := make(map[string]struct{}, len(c.skills))
	for _, message := range messages {
		expanded = append(expanded, message)
		if message.Role != domain.RoleUser {
			continue
		}
		for _, name := range c.mentionedSkills(messageText(message)) {
			if _, exists := seen[name]; exists {
				continue
			}
			injected, ok := c.injectedMessage(name)
			if !ok {
				continue
			}
			seen[name] = struct{}{}
			expanded = append(expanded, injected)
		}
	}
	return expanded
}

// mentionedSkills 按出现顺序返回消息里点名且已发现的技能名，重复只保留一次。
func (c *Catalog) mentionedSkills(text string) []string {
	names := make([]string, 0, 2)
	found := make(map[string]struct{}, 2)
	for index := 0; index < len(text); index++ {
		if text[index] != skillMentionSigil {
			continue
		}
		name, next := readMentionName(text, index+1)
		index = next - 1
		if name == "" {
			continue
		}
		if _, exists := c.Lookup(name); !exists {
			continue
		}
		if _, exists := found[name]; exists {
			continue
		}
		found[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

// readMentionName 从 sigil 之后读出技能名，返回名称和扫描结束位置。
func readMentionName(text string, start int) (string, int) {
	end := start
	for end < len(text) {
		char := text[end]
		switch {
		case char >= 'a' && char <= 'z':
		case char >= '0' && char <= '9':
		case char == '-':
		default:
			return text[start:end], end
		}
		end++
	}
	return text[start:end], end
}

// injectedMessage 读取技能正文并构造注入消息。
func (c *Catalog) injectedMessage(name string) (domain.Message, bool) {
	skill, exists := c.Lookup(name)
	if !exists {
		return domain.Message{}, false
	}
	data, err := os.ReadFile(skill.Path)
	if err != nil {
		return domain.Message{}, false
	}
	_, body, err := parseSkillFile(string(data))
	if err != nil || strings.TrimSpace(body) == "" {
		return domain.Message{}, false
	}

	return domain.Message{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{domain.TextPart{
			Text: renderInjectedSkill(skill, body),
		}},
		Source: domain.MessageSource{
			Kind:      domain.MessageSourceSkill,
			SkillName: skill.Name,
		},
	}, true
}

// renderInjectedSkill 把技能正文包装成注入消息的文本。
func renderInjectedSkill(skill Skill, body string) string {
	body, truncated := truncateUTF8Bytes(body, maxInjectBytes)
	if truncated {
		body += fmt.Sprintf(
			"\n\n[技能正文超过 %d 字节，已截断；需要全文时请读取 %s]",
			maxInjectBytes,
			skill.Path,
		)
	}
	return fmt.Sprintf(
		"<skill>\n<name>%s</name>\n<path>%s</path>\n%s\n</skill>",
		skill.Name,
		skill.Path,
		body,
	)
}

// messageText 拼接消息中的文本分段。
func messageText(message domain.Message) string {
	var builder strings.Builder
	for _, part := range message.Parts {
		switch value := part.(type) {
		case domain.TextPart:
			builder.WriteString(value.Text)
		case *domain.TextPart:
			if value != nil {
				builder.WriteString(value.Text)
			}
		}
	}
	return builder.String()
}

// truncateUTF8Bytes 在字节上限内截断文本并保持 UTF-8 边界。
func truncateUTF8Bytes(value string, limit int) (string, bool) {
	if limit <= 0 || len(value) <= limit {
		return value, false
	}
	truncated := value[:limit]
	for len(truncated) > 0 && !utf8.ValidString(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return truncated, true
}
