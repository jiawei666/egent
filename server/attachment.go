package server

import (
	"encoding/base64"
	"strings"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// encodeAttachment 保留图片原地址和替代文本，内嵌 PDF 用协议字节传输。
func encodeAttachment(part convmessage.ContentPart) (*egentv2.Attachment, bool) {
	switch value := part.(type) {
	case convmessage.ImagePart:
		if value.URL == "" {
			return nil, false
		}
		media := "image/*"
		if strings.HasPrefix(value.URL, "data:image/") {
			if end := strings.IndexAny(value.URL, ";,"); end > len("data:image/") {
				media = value.URL[len("data:"):end]
			}
		}
		return &egentv2.Attachment{MediaType: media, AltText: value.AltText,
			Data: &egentv2.Attachment_Url{Url: value.URL}}, true
	case convmessage.DocumentPart:
		if value.MediaType != "application/pdf" || (value.URL == "") == (value.Base64Data == "") {
			return nil, false
		}
		file := &egentv2.Attachment{MediaType: value.MediaType, FileName: value.FileName}
		if value.URL != "" {
			file.Data = &egentv2.Attachment_Url{Url: value.URL}
		} else {
			data, err := base64.StdEncoding.DecodeString(value.Base64Data)
			if err != nil || len(data) == 0 {
				return nil, false
			}
			file.Data = &egentv2.Attachment_Content{Content: data}
		}
		return file, true
	default:
		return nil, false
	}
}

// decodeAttachment 将内嵌图片还原为 data URL，远程地址只透传。
func decodeAttachment(file *egentv2.Attachment) (convmessage.ContentPart, bool) {
	media, url := file.GetMediaType(), file.GetUrl()
	if url == "" && len(file.GetContent()) == 0 {
		return nil, false
	}
	switch {
	case media == "application/pdf":
		return convmessage.DocumentPart{FileName: file.GetFileName(), MediaType: media, URL: url,
			Base64Data: base64.StdEncoding.EncodeToString(file.GetContent())}, true
	case strings.HasPrefix(media, "image/") && media != "image/":
		if url == "" {
			url = "data:" + media + ";base64," + base64.StdEncoding.EncodeToString(file.GetContent())
		}
		return convmessage.ImagePart{URL: url, AltText: file.GetAltText()}, true
	default:
		return nil, false
	}
}
