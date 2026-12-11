package tools

import "encoding/json"

// objectSchema 构造禁止额外属性的 JSON 对象 schema。
func objectSchema(properties map[string]any, required ...string) json.RawMessage {
	schema := map[string]any{
		"type":                 "object",
		"properties":           properties,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}

	data, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	return data
}

// stringProperty 构造字符串类型的属性 schema。
func stringProperty(description string) map[string]any {
	return map[string]any{
		"type":        "string",
		"description": description,
	}
}

// integerProperty 构造带最小值的整数属性 schema。
func integerProperty(description string, minimum int) map[string]any {
	return map[string]any{
		"type":        "integer",
		"description": description,
		"minimum":     minimum,
	}
}

// booleanProperty 构造布尔类型的属性 schema。
func booleanProperty(description string) map[string]any {
	return map[string]any{
		"type":        "boolean",
		"description": description,
	}
}
