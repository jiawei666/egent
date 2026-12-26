package skills

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// maxInjectBytes 是单条技能正文注入请求时的字节上限。
//
// 与 Codex 的 MAX_SKILL_PROMPT_BYTES 保持一致；超出部分截断并留下说明，
// 避免一个超长 SKILL.md 挤占整轮上下文。
const maxInjectBytes = 8_000

// Expand 读取技能正文并构造注入消息。
func (c *Catalog) Expand(name string) (convmessage.Message, bool) {
	skill, exists := c.Lookup(name)
	if !exists {
		return convmessage.Message{}, false
	}
	data, err := os.ReadFile(skill.Path)
	if err != nil {
		return convmessage.Message{}, false
	}
	_, body, err := parseSkillFile(string(data))
	if err != nil || strings.TrimSpace(body) == "" {
		return convmessage.Message{}, false
	}

	return convmessage.Message{
		Role: convmessage.RoleUser,
		Parts: []convmessage.ContentPart{convmessage.TextPart{
			Text: renderInjectedSkill(skill, body),
		}},
		Source: convmessage.MessageSource{
			Kind:      convmessage.MessageSourceSkill,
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
func messageText(message convmessage.Message) string {
	var builder strings.Builder
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			builder.WriteString(value.Text)
		case *convmessage.TextPart:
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
