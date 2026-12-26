package tui

import (
	"encoding/base64"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// messageText 拼接一条消息中的文本分段。
//
// 附件、工具调用与推理不在正文里重复展示：它们各有自己的显示位置。
func messageText(message *egentv2.Message) string {
	var text strings.Builder
	for _, part := range message.GetParts() {
		text.WriteString(part.GetText())
	}
	return text.String()
}

// isImageAttachment 报告附件是否为图片。
func isImageAttachment(attachment *egentv2.Attachment) bool {
	media := attachment.GetMediaType()
	return strings.HasPrefix(media, "image/") && media != "image/"
}

// isDocumentAttachment 报告附件是否为 PDF 文档。
func isDocumentAttachment(attachment *egentv2.Attachment) bool {
	return attachment.GetMediaType() == "application/pdf"
}

// imagePartCount 统计消息中的图片附件数量。
func imagePartCount(parts []*egentv2.Part) int {
	count := 0
	for _, part := range parts {
		if isImageAttachment(part.GetAttachment()) {
			count++
		}
	}
	return count
}

// documentPartCount 统计消息中的文档附件数量。
func documentPartCount(parts []*egentv2.Part) int {
	count := 0
	for _, part := range parts {
		if isDocumentAttachment(part.GetAttachment()) {
			count++
		}
	}
	return count
}

// newImageAttachment 由预处理好的 data URL 构造协议图片附件。
func newImageAttachment(dataURL string, altText string) *egentv2.Attachment {
	media := "image/*"
	if strings.HasPrefix(dataURL, "data:image/") {
		if end := strings.IndexAny(dataURL, ";,"); end > len("data:image/") {
			media = dataURL[len("data:"):end]
		}
	}
	return &egentv2.Attachment{
		MediaType: media,
		AltText:   altText,
		Data:      &egentv2.Attachment_Url{Url: dataURL},
	}
}

// attachmentURL 返回附件可展示的地址：远程地址原样，内嵌内容还原成 data URL。
func attachmentURL(attachment *egentv2.Attachment) string {
	if url := attachment.GetUrl(); url != "" {
		return url
	}
	content := attachment.GetContent()
	if len(content) == 0 {
		return ""
	}
	media := attachment.GetMediaType()
	if media == "" {
		media = "application/octet-stream"
	}
	return "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(content)
}

// timeValue 把协议时间戳转成时间；缺失返回零值。
func timeValue(value *timestamppb.Timestamp) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.AsTime()
}

// contextUsageTokens 返回一次模型调用用于展示上下文占用的 token 数。
//
// 占用按「输入 + 输出」算：输入是完整输入（含命中缓存的前缀），而 total_tokens
// 在部分兼容网关上只含未缓存的输入，命中缓存时会把十几万 token 的上下文显示成
// 几百个 token。
func contextUsageTokens(usage *egentv2.Usage) int {
	if tokens := int(usage.GetInputTokens() + usage.GetOutputTokens()); tokens > 0 {
		return tokens
	}
	return int(usage.GetTotalTokens())
}

// summaryStatus 返回会话摘要里最近轮次的状态。
func summaryStatus(summary *egentv2.SessionSummary) egentv2.TurnStatus {
	return summary.GetLatestTurn().GetStatus()
}

// summaryTurnID 返回会话摘要里最近轮次的标识。
func summaryTurnID(summary *egentv2.SessionSummary) string {
	return summary.GetLatestTurn().GetId()
}

// summaryStartedAt 返回会话摘要里最近轮次的开始时间。
func summaryStartedAt(summary *egentv2.SessionSummary) time.Time {
	return timeValue(summary.GetLatestTurn().GetStartedAt())
}
