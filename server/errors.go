package server

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"

	apperrors "github.com/jiawei666/egent/pkg/errors"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// errNotImplemented 返回统一措辞的未实现错误，便于客户端区分"未支持"与"失败"。
func errNotImplemented(name string) error {
	return fmt.Errorf("egent: %s is not implemented in this build", name)
}

// precondition 附带机器可读的原因，客户端无需匹配错误文案。
func precondition(err error, reason egentv2.Reason) error {
	failure := connect.NewError(connect.CodeFailedPrecondition, err)
	detail, detailErr := connect.NewErrorDetail(&egentv2.Failure{Reason: reason, Message: err.Error()})
	if detailErr == nil {
		failure.AddDetail(detail)
	}
	return failure
}

// toConnectError 把内核错误映射成协议错误码。
//
// 映射按客户端的处理方式设计：状态冲突可重试、参数与授权不需要重试、未知错误
// 暴露为内部错误且不含内部路径。
func toConnectError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, apperrors.ErrRuntimeSessionOccupied):
		return precondition(err, egentv2.Reason_REASON_SESSION_OCCUPIED)
	case errors.Is(err, apperrors.ErrRuntimeSessionBusy),
		errors.Is(err, apperrors.ErrRuntimeGoalInProgress):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, apperrors.ErrRuntimeGoalForbidden):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, apperrors.ErrRuntimeToolsLoading):
		return precondition(err, egentv2.Reason_REASON_MCP_LOADING)
	case errors.Is(err, apperrors.ErrRuntimeSessionClosed):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, apperrors.ErrRuntimeTurnNotRunning):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, apperrors.ErrStorageNotFound),
		errors.Is(err, apperrors.ErrRuntimeTurnNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, apperrors.ErrStorageGoalExists),
		errors.Is(err, apperrors.ErrStorageRequestConflict):
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errors.Is(err, apperrors.ErrStorageGoalStale):
		return connect.NewError(connect.CodeAborted, err)
	case errors.Is(err, apperrors.ErrContextCompactNoGain):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, apperrors.ErrRuntimeSubscriberLagged):
		// 订阅者积压是可重试的资源问题，不是内核内部错误。
		return connect.NewError(connect.CodeResourceExhausted, err)
	default:
		return connect.NewError(connect.CodeInternal, err)
	}
}

// errInstanceMismatch 描述关机请求的实例标识不匹配。
func errInstanceMismatch(got, want string) error {
	return fmt.Errorf("egent: shutdown target %q does not match instance %q", got, want)
}
