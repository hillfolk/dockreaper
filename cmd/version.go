package cmd

import (
	"fmt"
	"io"
	"runtime"

	"github.com/spf13/cobra"
)

// Build metadata. These are overridden at build time via -ldflags, e.g.
//
//	go build -ldflags "-X github.com/hillfolk/dockreaper/cmd.version=v1.2.3 \
//	  -X github.com/hillfolk/dockreaper/cmd.commit=abc1234 \
//	  -X github.com/hillfolk/dockreaper/cmd.date=2024-01-01T00:00:00Z"
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print version, build, and runtime information",
	RunE: func(cmd *cobra.Command, _ []string) error {
		return writeVersion(cmd.OutOrStdout())
	},
}

func init() {
	rootCmd.Version = version
	rootCmd.AddCommand(versionCmd)
}

// writeVersion prints the build and runtime details to w.
func writeVersion(w io.Writer) error {
	_, err := fmt.Fprintf(w,
		"version: %s\ncommit:  %s\nbuilt:   %s\ngo:      %s\nos/arch: %s/%s\n",
		version, commit, date, runtime.Version(), runtime.GOOS, runtime.GOARCH,
	)
	return err
}
