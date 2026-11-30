//go:build ignore

// 该命令从 models.dev 的本地快照生成内置模型窗口表。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"os"
	"sort"
	"strconv"
	"strings"
)

// providerCatalog 描述 models.dev 中的单个提供商。
type providerCatalog struct {
	// Models 是提供商下的模型集合。
	Models map[string]modelCatalog `json:"models"`
}

// modelCatalog 描述 models.dev 中的单个模型。
type modelCatalog struct {
	// CanonicalModelID 是模型跨提供商使用的规范 ID。
	CanonicalModelID string `json:"canonical_model_id"`
	// Modalities 描述模型支持的输入输出模态。
	Modalities modalitiesCatalog `json:"modalities"`
	// Limit 描述模型能力上限。
	Limit limitCatalog `json:"limit"`
}

// modalitiesCatalog 描述模型支持的输入输出模态。
type modalitiesCatalog struct {
	// Output 是模型支持的输出模态。
	Output []string `json:"output"`
}

// limitCatalog 描述模型能力上限。
type limitCatalog struct {
	// Context 是模型上下文窗口 token 数。
	Context int `json:"context"`
}

// main 读取模型快照并生成 Go 文件。
func main() {
	input := flag.String("input", "", "models.dev 快照路径")
	output := flag.String("output", "", "生成的 Go 文件路径")
	snapshot := flag.String("snapshot", "", "模型快照日期")
	flag.Parse()
	if *input == "" || *output == "" || *snapshot == "" {
		fatalf("-input、-output 和 -snapshot 都必须提供")
	}

	content, err := os.ReadFile(*input)
	if err != nil {
		fatalf("读取模型快照失败：%v", err)
	}

	var providers map[string]providerCatalog
	if err := json.Unmarshal(content, &providers); err != nil {
		fatalf("解析模型快照失败：%v", err)
	}

	windows := collectModelWindows(providers)
	if len(windows) == 0 {
		fatalf("模型快照中没有可用的文本模型")
	}

	generated := renderModelWindows(windows, *snapshot)
	formatted, err := format.Source([]byte(generated))
	if err != nil {
		fatalf("格式化生成文件失败：%v", err)
	}
	if err := os.WriteFile(*output, formatted, 0o644); err != nil {
		fatalf("写入生成文件失败：%v", err)
	}
}

// collectModelWindows 汇总所有文本模型的保守上下文窗口。
func collectModelWindows(providers map[string]providerCatalog) map[string]int {
	windows := make(map[string]int)
	for _, provider := range providers {
		for modelID, model := range provider.Models {
			if model.Limit.Context <= 0 || !supportsTextOutput(model.Modalities.Output) {
				continue
			}
			addModelWindow(windows, modelID, model.Limit.Context)
			if model.CanonicalModelID != "" {
				addModelWindow(windows, model.CanonicalModelID, model.Limit.Context)
			}
		}
	}
	return windows
}

// supportsTextOutput 判断模型是否支持文本输出。
func supportsTextOutput(modalities []string) bool {
	for _, modality := range modalities {
		if modality == "text" {
			return true
		}
	}
	return false
}

// addModelWindow 写入模型窗口；同一模型存在多个提供商时保留较小值。
func addModelWindow(windows map[string]int, modelID string, contextWindow int) {
	modelID = strings.ToLower(strings.TrimSpace(modelID))
	if modelID == "" {
		return
	}
	current, ok := windows[modelID]
	if !ok || contextWindow < current {
		windows[modelID] = contextWindow
	}
}

// renderModelWindows 生成确定性的 Go 表。
func renderModelWindows(windows map[string]int, snapshot string) string {
	modelIDs := make([]string, 0, len(windows))
	for modelID := range windows {
		modelIDs = append(modelIDs, modelID)
	}
	sort.Strings(modelIDs)

	var builder strings.Builder
	builder.WriteString("// 本文件由 cataloggen 从 models.dev 快照生成，请勿手工编辑。\n")
	builder.WriteString("// 快照日期：")
	builder.WriteString(snapshot)
	builder.WriteString("；同一模型存在多个提供商时取最小上下文窗口。\n")
	builder.WriteString("package config\n\n")
	builder.WriteString("// builtinModelWindowByID 是随程序发布的精确模型上下文窗口表。\n")
	builder.WriteString("var builtinModelWindowByID = map[string]int{\n")
	for _, modelID := range modelIDs {
		builder.WriteString("\t")
		builder.WriteString(strconv.Quote(modelID))
		builder.WriteString(": ")
		builder.WriteString(formatInteger(windows[modelID]))
		builder.WriteString(",\n")
	}
	builder.WriteString("}\n")
	return builder.String()
}

// formatInteger 使用下划线分隔大整数，便于阅读。
func formatInteger(value int) string {
	raw := strconv.Itoa(value)
	if len(raw) <= 3 {
		return raw
	}

	first := len(raw) % 3
	if first == 0 {
		first = 3
	}
	var builder strings.Builder
	builder.WriteString(raw[:first])
	for index := first; index < len(raw); index += 3 {
		builder.WriteByte('_')
		builder.WriteString(raw[index : index+3])
	}
	return builder.String()
}

// fatalf 输出错误并退出。
func fatalf(format string, arguments ...any) {
	_, _ = fmt.Fprintf(os.Stderr, format+"\n", arguments...)
	os.Exit(1)
}
