package tool

import (
	"reflect"
	"testing"
)

func Test独占调用隔开并发批次(t *testing.T) {
	if got := Batches([]bool{true, true, false, true, false}); !reflect.DeepEqual(got, [][]int{{0, 1}, {2}, {3}, {4}}) {
		t.Fatal(got)
	}
}
