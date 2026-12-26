package collaboration

import (
	"errors"
	"testing"

	apperrors "github.com/jiawei666/egent/pkg/errors"
)

func Test只有父会话能关闭子会话(t *testing.T) {
	if err := CheckChildClose("s", "child", "s", "turn"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "other", "child"} {
		if err := CheckChildClose(id, "child", "s", "turn"); !errors.Is(err, apperrors.ErrRuntimeSubagentUnauthorized) {
			t.Fatal(err)
		}
	}
}
