package reaper

import (
	"context"

	"github.com/hillfolk/dockreaper/internal/progress"
)

// CleanHandler adapts Service.Scan + Service.Execute to progress.Handler so
// CLI commands can render live Bubble Tea TUI or plain-text progress output.
type CleanHandler struct {
	service *Service
	dryRun  bool

	ScanReport  *ScanReport
	CleanReport *CleanReport
}

// NewCleanHandler creates a progress.Handler for one-shot cleanup.
func NewCleanHandler(svc *Service, dryRun bool) *CleanHandler {
	return &CleanHandler{
		service: svc,
		dryRun:  dryRun,
	}
}

// Handle runs Scan followed by Execute and reports step progress via r.
func (h *CleanHandler) Handle(ctx context.Context, r progress.Reporter) error {
	r.StartStep("Scan Docker resources", 1)
	scan, err := h.service.Scan(ctx)
	if err != nil {
		r.Fail(err)
		return err
	}
	h.ScanReport = scan
	r.Advance()
	r.CompleteStep()

	clean, err := h.service.Execute(ctx, scan, h.dryRun, r)
	if err != nil {
		r.Fail(err)
		return err
	}
	h.CleanReport = clean
	r.Done()
	return nil
}
