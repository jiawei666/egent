package domain

import "time"

type Session struct {
	ID                 string
	Title              string
	InitialInstruction string
	Messages           []Message
	CreatedAt          time.Time
	UpdatedAt          time.Time
}
