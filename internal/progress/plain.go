package progress

import (
	"fmt"
	"io"
	"sync"
	"time"
)

type PlainReporter struct {
	w     io.Writer
	mu    sync.Mutex
	start time.Time
	cur   *plainStep
}

type plainStep struct {
	name  string
	total int
	done  int
	start time.Time
}

func NewPlainReporter(w io.Writer) *PlainReporter {
	return &PlainReporter{w: w, start: time.Now()}
}

func (p *PlainReporter) StartStep(name string, total int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cur = &plainStep{name: name, total: total, start: time.Now()}
	fmt.Fprintf(p.w, "[%-14s] start, %d items\n", name, total)
}

func (p *PlainReporter) Advance() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur != nil {
		p.cur.done++
	}
}

func (p *PlainReporter) CompleteStep() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		return
	}
	elapsed := time.Since(p.cur.start).Round(100 * time.Millisecond)
	fmt.Fprintf(p.w, "[%-14s] done  (%s)\n", p.cur.name, elapsed)
	p.cur = nil
}

func (p *PlainReporter) Fail(err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cur == nil {
		fmt.Fprintf(p.w, "[error] %v\n", err)
		return
	}
	elapsed := time.Since(p.cur.start).Round(100 * time.Millisecond)
	fmt.Fprintf(p.w, "[%-14s] FAIL  (%s): %v\n", p.cur.name, elapsed, err)
	p.cur = nil
}

func (p *PlainReporter) Done() {
	p.mu.Lock()
	defer p.mu.Unlock()
	elapsed := time.Since(p.start).Round(100 * time.Millisecond)
	fmt.Fprintf(p.w, "done in %s\n", elapsed)
}
