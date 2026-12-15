package progress

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlainReporter_HappyPath(t *testing.T) {
	var buf bytes.Buffer
	r := NewPlainReporter(&buf)

	r.StartStep("fetch", 3)
	r.Advance()
	r.Advance()
	r.Advance()
	r.CompleteStep()
	r.Done()

	out := buf.String()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	require.Len(t, lines, 3)

	assert.Contains(t, lines[0], "fetch")
	assert.Contains(t, lines[0], "start, 3 items")
	assert.Contains(t, lines[1], "done")
	assert.True(t, strings.HasPrefix(lines[2], "done in "), "got %q", lines[2])
}

func TestPlainReporter_Fail(t *testing.T) {
	var buf bytes.Buffer
	r := NewPlainReporter(&buf)

	r.StartStep("validate", 5)
	r.Advance()
	r.Fail(errors.New("boom"))

	out := buf.String()
	assert.Contains(t, out, "validate")
	assert.Contains(t, out, "FAIL")
	assert.Contains(t, out, "boom")
}

func TestPlainReporter_FailWithoutCurrentStep(t *testing.T) {
	var buf bytes.Buffer
	r := NewPlainReporter(&buf)

	r.Fail(errors.New("early failure"))

	assert.Contains(t, buf.String(), "[error] early failure")
}
