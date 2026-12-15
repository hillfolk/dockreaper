package progress

import "context"

type StepState int

const (
	StateWaiting StepState = iota
	StateRunning
	StateDone
	StateFailed
)

type Step struct {
	Name  string
	Total int
	Done  int
	State StepState
	Err   error
}

type Reporter interface {
	StartStep(name string, total int)
	Advance()
	CompleteStep()
	Fail(err error)
	Done()
}

type Handler interface {
	Handle(ctx context.Context, r Reporter) error
}
