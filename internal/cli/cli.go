// Package cli implements the zonal-transformer command line interface.
package cli

import (
	"flag"
	"fmt"
	"io"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
	"github.com/IaCConsole/zonal-transformer/internal/report"
	"github.com/IaCConsole/zonal-transformer/internal/transform"
	"github.com/IaCConsole/zonal-transformer/internal/validate"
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
	policyPath := fs.String("policy", "", "path to a ZonalPolicy YAML file")
	dryRun := fs.Bool("dry-run", false, "validate and report without writing manifests")
	strict := fs.Bool("strict", false, "treat availability warnings as errors")

	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if *showVersion {
		if _, err := fmt.Fprintf(stdout, "zonal-transformer %s\n", version.Version); err != nil {
			return ExitInternal
		}
		return ExitOK
	}
	if fs.NArg() > 0 {
		_, _ = fmt.Fprintf(stderr, "error: unexpected arguments: %v\n", fs.Args())
		return ExitInvalid
	}

	in, err := io.ReadAll(stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: read stdin: %v\n", err)
		return ExitInternal
	}
	resources, err := manifests.DecodeStream(in)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitInvalid
	}

	if *policyPath == "" {
		if *dryRun || *strict {
			_, _ = fmt.Fprintln(stderr, "error: --policy is required with --dry-run or --strict")
			return ExitInvalid
		}
		return writeManifests(stdout, stderr, resources)
	}

	pol, err := policy.Load(*policyPath)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitInvalid
	}
	if err := pol.Validate(); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: invalid policy %s:\n%v\n", *policyPath, err)
		return ExitInvalid
	}

	rep := validate.PreTransform(resources, pol)
	if rep.HasErrors() {
		if code := renderReport(stderr, report.Input{
			Policy:   pol,
			Before:   resources,
			Findings: rep.Findings,
			DryRun:   *dryRun,
		}); code != ExitOK {
			return code
		}
		if rep.HasUnsupported() {
			return ExitUnsupported
		}
		return ExitInvalid
	}

	result, err := transform.Transform(resources, pol)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitInvalid
	}

	if code := renderReport(stderr, report.Input{
		Policy:   pol,
		Before:   resources,
		After:    result.Resources,
		Findings: rep.Findings,
		Notes:    result.Notes,
		DryRun:   *dryRun,
	}); code != ExitOK {
		return code
	}

	if *strict && len(rep.Warnings()) > 0 {
		return ExitInvalid
	}
	if *dryRun {
		return ExitOK
	}
	return writeManifests(stdout, stderr, result.Resources)
}

func writeManifests(stdout, stderr io.Writer, resources []*manifests.Resource) int {
	out, err := manifests.EncodeStream(resources)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
		return ExitInvalid
	}
	if _, err := stdout.Write(out); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: write stdout: %v\n", err)
		return ExitInternal
	}
	return ExitOK
}

func renderReport(stderr io.Writer, in report.Input) int {
	if err := report.Render(stderr, in); err != nil {
		_, _ = fmt.Fprintf(stderr, "error: render report: %v\n", err)
		return ExitInternal
	}
	return ExitOK
}
