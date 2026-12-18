// Package cli implements the zonal-transformer command line interface.
package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/version"
)

// Exit codes.
const (
	ExitOK          = 0
	ExitInternal    = 1
	ExitInvalid     = 2
	ExitUnsupported = 3
)

// Run executes the CLI with the given arguments and streams. It returns the
// process exit code.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("zonal-transformer", flag.ContinueOnError)
	fs.SetOutput(stderr)
	showVersion := fs.Bool("version", false, "print version and exit")

	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if *showVersion {
		fmt.Fprintf(stdout, "zonal-transformer %s\n", version.Version)
		return ExitOK
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error: unexpected arguments: %v\n", fs.Args())
		return ExitInvalid
	}

	in, err := io.ReadAll(stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error: read stdin: %v\n", err)
		return ExitInternal
	}

	out, err := manifests.NormalizeStream(in)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitInvalid
	}
	if _, err := stdout.Write(out); err != nil {
		fmt.Fprintf(stderr, "error: write stdout: %v\n", err)
		return ExitInternal
	}
	return ExitOK
}
