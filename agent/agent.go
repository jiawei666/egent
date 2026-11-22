package agent

import (
	"context"

	"github.com/jiawei666/egent/domain"
)

// Agent is a reusable agent definition that can execute isolated turns.
type Agent interface {
	Name() string
	Description() string
	Turn(ctx context.Context, input domain.TurnInput) (*EventStream, error)
}
