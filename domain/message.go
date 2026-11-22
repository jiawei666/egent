package domain

import "time"

type Message struct {
	ID        string
	SessionID string
	Sequence  int64
	Role      Role
	Parts     []ContentPart
	CreatedAt time.Time
}
