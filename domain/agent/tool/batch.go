package tool

// Batches 把一次模型步骤提出的工具调用切成执行批次。
//
// 只有相邻的并发安全调用才能进同一批；独占调用各自成批。批次按原调用顺序给出
// 下标区间，调用方据此回填结果，保证模型看到的结果顺序与提出顺序一致，即使
// 同批调用的完成顺序不同。判定结果是模型能力事实，不在本函数里重复判断。
func Batches(safe []bool) [][]int {
	if len(safe) == 0 {
		return nil
	}
	batches := make([][]int, 0, len(safe))
	for start := 0; start < len(safe); {
		end := start + 1
		if safe[start] {
			for end < len(safe) && safe[end] {
				end++
			}
		}
		indexes := make([]int, 0, end-start)
		for index := start; index < end; index++ {
			indexes = append(indexes, index)
		}
		batches = append(batches, indexes)
		start = end
	}
	return batches
}
