package client

import (
	"errors"
	"testing"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

func TestReasonOf读取协议原因码与连接错误码(t *testing.T) {
	if got := ReasonOf(nil); got != egentv2.Reason_REASON_UNSPECIFIED {
		t.Fatalf("nil 错误得到 %v", got)
	}
	// 内核在协议错误详情里给出原因码。
	failure := connect.NewError(connect.CodeFailedPrecondition, errors.New("session occupied"))
	detail, err := connect.NewErrorDetail(&egentv2.Failure{Reason: egentv2.Reason_REASON_SESSION_OCCUPIED, Message: "session occupied"})
	if err != nil {
		t.Fatal(err)
	}
	failure.AddDetail(detail)
	if got := ReasonOf(failure); got != egentv2.Reason_REASON_SESSION_OCCUPIED {
		t.Fatalf("带详情的原因码得到 %v", got)
	}
	// 没有详情时按连接错误码归类。
	notFound := connect.NewError(connect.CodeNotFound, errors.New("missing"))
	if got := ReasonOf(notFound); got != egentv2.Reason_REASON_NOT_FOUND {
		t.Fatalf("not found 归类得到 %v", got)
	}
	if got := ReasonOf(errors.New("plain")); got != egentv2.Reason_REASON_UNSPECIFIED {
		t.Fatalf("普通错误得到 %v", got)
	}
}
