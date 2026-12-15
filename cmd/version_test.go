package cmd

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteVersion_IncludesInjectedMetadata(t *testing.T) {
	// Override the ldflags-injected vars for the duration of the test.
	origV, origC, origD := version, commit, date
	version, commit, date = "v9.9.9", "deadbeef", "2024-06-23T00:00:00Z"
	t.Cleanup(func() { version, commit, date = origV, origC, origD })

	var buf bytes.Buffer
	require.NoError(t, writeVersion(&buf))

	out := buf.String()
	assert.Contains(t, out, "v9.9.9")
	assert.Contains(t, out, "deadbeef")
	assert.Contains(t, out, "2024-06-23T00:00:00Z")
	assert.Contains(t, out, "os/arch:")
}

func TestVersionCmd_RunWritesToOutput(t *testing.T) {
	var buf bytes.Buffer
	versionCmd.SetOut(&buf)
	t.Cleanup(func() { versionCmd.SetOut(nil) })

	require.NoError(t, versionCmd.RunE(versionCmd, nil))
	assert.Contains(t, buf.String(), "version:")
}
