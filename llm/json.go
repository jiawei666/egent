package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// decodeJSONObject 解码 JSON 对象，并把空值或 null 视为空对象。
func decodeJSONObject(raw json.RawMessage) (map[string]any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return map[string]any{}, nil
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid JSON: %s", raw)
	}

	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("JSON value must be an object: %w", err)
	}
	if object == nil {
		return map[string]any{}, nil
	}
	return object, nil
}

// decodeJSONValue 解码任意 JSON 值，并把空值或 null 视为空对象。
func decodeJSONValue(raw json.RawMessage) (any, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return map[string]any{}, nil
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("invalid JSON: %s", raw)
	}

	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	return value, nil
}
