package skillmention

import (
	"reflect"
	"testing"
)

func TestNames按出现顺序去重并跳过路径(t *testing.T) {
	known := map[string]bool{"review": true, "deploy": true}
	got := Names("/review docs/egolite.md /Users/foo /deploy /review /missing", func(name string) bool { return known[name] })
	want := []string{"review", "deploy"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("得到 %v，期望 %v", got, want)
	}
	if Names("没有点名", nil) != nil {
		t.Fatal("没有点名时应返回 nil")
	}
}
