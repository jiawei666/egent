// Package collaboration 维护多智能体协作规则：委派、消息寻址与子会话回收。
package collaboration

import (
	"fmt"
	"strings"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// CheckChildClose 校验调用方对直接子会话的管理权限。
func CheckChildClose(callerID, targetID, parentID, turnID string) error {
	if callerID == "" || callerID == targetID || callerID != parentID {
		return fmt.Errorf("%w: child session %s caller turn %s", apperrors.ErrRuntimeSubagentUnauthorized, targetID, turnID)
	}
	return nil
}

// IsParentTarget 报告消息地址是否指向父 Agent 会话。
//
// 只有 parent 与 main 两个写法指向父会话，忽略大小写与首尾空白；其余地址一律
// 按轮次标识处理，避免把拼写相近的词当成父会话。
func IsParentTarget(target string) bool {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "parent", "main":
		return true
	default:
		return false
	}
}

// MessageSource 返回一条 Agent 之间消息的来源。
//
// 方向决定父子标识的位置：子方回报时父标识是目标轮次、子标识是发送轮次；
// 其他情况（父发指令、跨委派发送）父标识是发送轮次、子标识是目标轮次。
// 判断“是不是回报”只看发送轮次自己的父轮次是否等于目标，不看会话关系：
// 会话关系属于会话管理，消息来源只描述这一条消息的走向。
func MessageSource(
	senderParentTurnID string,
	senderTurnID string,
	targetTurnID string,
) convmessage.MessageSource {
	if strings.TrimSpace(senderParentTurnID) == targetTurnID && targetTurnID != "" {
		return convmessage.MessageSource{
			Kind:         convmessage.MessageSourceSubagent,
			ParentTurnID: targetTurnID,
			ChildTurnID:  senderTurnID,
		}
	}
	return convmessage.MessageSource{
		Kind:         convmessage.MessageSourceAgent,
		ParentTurnID: senderTurnID,
		ChildTurnID:  targetTurnID,
	}
}

// ClosesAll 报告关闭目标是否表示“全部子会话”。
func ClosesAll(target string) bool {
	return strings.EqualFold(strings.TrimSpace(target), "all")
}
