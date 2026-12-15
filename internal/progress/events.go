package progress

import "time"

type StepStartMsg struct {
	Name  string
	Total int
	At    time.Time
}

type AdvanceMsg struct{}

type StepDoneMsg struct{}

type FailMsg struct {
	Err error
}

type FinishedMsg struct {
	Elapsed time.Duration
}
