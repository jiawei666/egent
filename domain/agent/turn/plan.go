package turn

import (
	"fmt"
	"strings"
	"time"
)

// TodoStatus 是清单条目的完成状态。
type TodoStatus string

const (
	// TodoPending 表示步骤尚未开始。
	TodoPending TodoStatus = "pending"
	// TodoInProgress 表示步骤正在进行。
	TodoInProgress TodoStatus = "in_progress"
	// TodoDone 表示步骤已经完成。
	TodoDone TodoStatus = "done"
)

// TodoItem 是会话清单里的一条任务。
//
// 清单只描述"这一轮打算做什么"：每轮开始时清空，不跨轮继承。任务是单层的，
// 分组需求写进文字本身，不再引入第二个层级。
type TodoItem struct {
	// Text 是面向人的任务描述。
	Text string `json:"text"`
	// Status 是任务状态：pending、in_progress 或 done。
	Status TodoStatus `json:"status"`
}

// TurnPlan 是当前轮次的清单，按会话寻址，新轮次开始时清空。
type TurnPlan struct {
	// SessionID 是清单所属的会话。
	SessionID string
	// Items 是清单内容，按展示顺序排列。
	Items []TodoItem
	// UpdatedAt 是最后一次整表替换的时间。
	UpdatedAt time.Time
}

// MaxTodoItems 是一个轮次清单的条目上限。
const MaxTodoItems = 8

// TodoStatusChoices 返回状态取值的人话列表。
//
// schema 的 enum、属性描述和错误文案共用它：状态名改一处就全跟着改，否则
// 模型看到的取值和拒绝提示会互相矛盾。
func TodoStatusChoices() string {
	return fmt.Sprintf(
		"%s, %s or %s",
		TodoPending,
		TodoInProgress,
		TodoDone,
	)
}

// NormalizeTodos 校验并转换模型提交的清单。
//
// 空文本、重复内容和超过一个 in_progress 都会被拒：清单要能当作"这一步在做什么"
// 的唯一答案，两个进行中等于没有答案。
func NormalizeTodos(inputs []TodoItem) ([]TodoItem, error) {
	if len(inputs) > MaxTodoItems {
		return nil, fmt.Errorf("at most %d items are allowed, got %d", MaxTodoItems, len(inputs))
	}
	items := make([]TodoItem, 0, len(inputs))
	seen := make(map[string]struct{}, len(inputs))
	inProgress := 0
	for _, input := range inputs {
		text := strings.TrimSpace(input.Text)
		if text == "" {
			return nil, fmt.Errorf("every item needs non-empty text")
		}
		if _, ok := seen[text]; ok {
			return nil, fmt.Errorf("duplicate item %q", text)
		}
		seen[text] = struct{}{}
		status := TodoStatus(strings.TrimSpace(string(input.Status)))
		switch status {
		case TodoPending, TodoInProgress, TodoDone:
		default:
			return nil, fmt.Errorf(
				"item %q has unknown status %q; use %s",
				text,
				input.Status,
				TodoStatusChoices(),
			)
		}
		if status == TodoInProgress {
			inProgress++
		}
		items = append(items, TodoItem{Text: text, Status: status})
	}
	if inProgress > 1 {
		return nil, fmt.Errorf(
			"at most one item may be %s, got %d",
			TodoInProgress,
			inProgress,
		)
	}
	return items, nil
}
