package turn

import (
	"testing"
)

func Test轮次清单只允许一项进行中(t *testing.T) {
	a := TodoItem{Text: " 检查 ", Status: TodoInProgress}
	got, err := NormalizeTodos([]TodoItem{a})
	if err != nil || got[0].Text != "检查" {
		t.Fatal(got, err)
	}
	for _, items := range [][]TodoItem{{a, {Text: "运行", Status: TodoInProgress}}, {a, {Text: "检查", Status: TodoDone}}, {{Text: "", Status: TodoPending}}, {{Text: "检查", Status: "unknown"}}, make([]TodoItem, MaxTodoItems+1)} {
		if _, err := NormalizeTodos(items); err == nil {
			t.Fatalf("意外接受清单 %+v", items)
		}
	}
}
