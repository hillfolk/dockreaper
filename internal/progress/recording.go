package progress

import "sync"

// Event is a single Reporter call captured by RecordingReporter.
type Event struct {
	Kind  EventKind
	Name  string // set for KindStart
	Total int    // set for KindStart
	Err   error  // set for KindFail
}

// EventKind identifies which Reporter method produced an Event.
type EventKind string

const (
	KindStart    EventKind = "start"
	KindAdvance  EventKind = "advance"
	KindComplete EventKind = "complete"
	KindFail     EventKind = "fail"
	KindDone     EventKind = "done"
)

// RecordingReporter is a Reporter that records every call it receives instead
// of rendering anything. It is safe for concurrent use and lets you assert on
// a Handler's progress events without a terminal or TUI.
type RecordingReporter struct {
	mu     sync.Mutex
	events []Event
}

// NewRecordingReporter returns an empty RecordingReporter.
func NewRecordingReporter() *RecordingReporter { return &RecordingReporter{} }

var _ Reporter = (*RecordingReporter)(nil)

func (r *RecordingReporter) record(e Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *RecordingReporter) StartStep(name string, total int) {
	r.record(Event{Kind: KindStart, Name: name, Total: total})
}

func (r *RecordingReporter) Advance()       { r.record(Event{Kind: KindAdvance}) }
func (r *RecordingReporter) CompleteStep()  { r.record(Event{Kind: KindComplete}) }
func (r *RecordingReporter) Fail(err error) { r.record(Event{Kind: KindFail, Err: err}) }
func (r *RecordingReporter) Done()          { r.record(Event{Kind: KindDone}) }

// Events returns a copy of the recorded events.
func (r *RecordingReporter) Events() []Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Event, len(r.events))
	copy(out, r.events)
	return out
}

// Count returns how many recorded events have the given kind.
func (r *RecordingReporter) Count(kind EventKind) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, e := range r.events {
		if e.Kind == kind {
			n++
		}
	}
	return n
}
