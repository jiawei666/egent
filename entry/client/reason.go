package client

import (
	"errors"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// ReasonOf 取出内核在协议错误详情里给出的原因码。
//
// 协议错误是客户端能看到的唯一失败语义：内核的哨兵错误在 server 层已经映射成
// 原因码或标准连接错误码，客户端只按原因码判断，不引用内核的错误类型。
func ReasonOf(err error) egentv2.Reason {
	if err == nil {
		return egentv2.Reason_REASON_UNSPECIFIED
	}
	var failure *connect.Error
	if !errors.As(err, &failure) {
		return egentv2.Reason_REASON_UNSPECIFIED
	}
	for _, detail := range failure.Details() {
		value, _ := detail.Value()
		if reason, ok := value.(*egentv2.Failure); ok &&
			reason.GetReason() != egentv2.Reason_REASON_UNSPECIFIED {
			return reason.GetReason()
		}
	}
	switch failure.Code() {
	case connect.CodeNotFound:
		return egentv2.Reason_REASON_NOT_FOUND
	case connect.CodeAlreadyExists:
		return egentv2.Reason_REASON_GOAL_EXISTS
	case connect.CodeAborted:
		return egentv2.Reason_REASON_VERSION_CONFLICT
	case connect.CodePermissionDenied:
		return egentv2.Reason_REASON_FORBIDDEN
	case connect.CodeInvalidArgument:
		return egentv2.Reason_REASON_INVALID_INPUT
	case connect.CodeResourceExhausted:
		return egentv2.Reason_REASON_SUBSCRIBER_LAGGED
	case connect.CodeInternal:
		return egentv2.Reason_REASON_INTERNAL
	default:
		return egentv2.Reason_REASON_UNSPECIFIED
	}
}
