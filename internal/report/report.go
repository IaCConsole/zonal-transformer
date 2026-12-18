// Package report renders a human-readable transformation report.
package report

import (
	"fmt"
	"io"
	"strings"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
	"github.com/IaCConsole/zonal-transformer/internal/validate"
)

// Input is everything needed to render a report.
type Input struct {
	Policy   *policy.Policy
	Before   []*manifests.Resource
	After    []*manifests.Resource
	Findings []validate.Finding
	Notes    []string
	DryRun   bool
}

// Render writes the report to w.
func Render(w io.Writer, in Input) error {
	var b strings.Builder
	if in.Policy != nil {
		b.WriteString("Policy: " + in.Policy.Metadata.Name + "\n")
		b.WriteString("Strategy: " + string(in.Policy.Spec.Strategy) + " (" + string(in.Policy.MigrationMode()) + ")\n")
		b.WriteString("Zones: " + strings.Join(in.Policy.Spec.Zones, ", ") + "\n")
	}
	if in.DryRun {
		b.WriteString("Mode: dry-run\n")
	}
	b.WriteString("\n")

	if in.After != nil {
		changes, err := classify(in.Before, in.After)
		if err != nil {
			return err
		}
		writeList(&b, "Generated", changes.generated)
		writeList(&b, "Preserved", changes.preserved)
		writeList(&b, "Removed", changes.removed)
		writeList(&b, "Modified", changes.modified)
	}

	errs := findingsBySeverity(in.Findings, validate.SeverityError)
	warns := findingsBySeverity(in.Findings, validate.SeverityWarning)

	if len(in.Notes) > 0 {
		b.WriteString("\nAvailability notes:\n")
		warnText := map[string]bool{}
		for _, f := range warns {
			warnText[f.String()] = true
		}
		for _, n := range in.Notes {
			if warnText[n] {
				continue // already printed as a warning
			}
			b.WriteString("  " + n + "\n")
		}
	}

	b.WriteString("\nValidation:\n")
	if len(errs) == 0 {
		_, _ = fmt.Fprintf(&b, "  PASS: 0 errors, %d warning(s)\n", len(warns))
	} else {
		_, _ = fmt.Fprintf(&b, "  FAIL: %d error(s), %d warning(s)\n", len(errs), len(warns))
	}
	if len(errs) > 0 {
		b.WriteString("\nErrors:\n")
		for _, f := range errs {
			b.WriteString("  " + f.String() + "\n")
		}
	}
	if len(warns) > 0 {
		b.WriteString("\nWarnings:\n")
		for _, f := range warns {
			b.WriteString("  " + f.String() + "\n")
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func writeList(b *strings.Builder, title string, items []string) {
	_, _ = fmt.Fprintf(b, "%s (%d):\n", title, len(items))
	for _, item := range items {
		b.WriteString("  " + item + "\n")
	}
}

func findingsBySeverity(findings []validate.Finding, s validate.Severity) []validate.Finding {
	var out []validate.Finding
	for _, f := range findings {
		if f.Severity == s {
			out = append(out, f)
		}
	}
	return out
}

type changeSet struct {
	generated []string
	preserved []string
	removed   []string
	modified  []string
}

func classify(before, after []*manifests.Resource) (changeSet, error) {
	var out changeSet

	beforeByID := make(map[string]*manifests.Resource, len(before))
	for _, r := range before {
		beforeByID[r.ID()] = r
	}
	afterByID := make(map[string]*manifests.Resource, len(after))
	for _, r := range after {
		afterByID[r.ID()] = r
	}

	for _, r := range after {
		prev, ok := beforeByID[r.ID()]
		if !ok {
			out.generated = append(out.generated, r.String())
			continue
		}
		same, err := equal(prev, r)
		if err != nil {
			return changeSet{}, err
		}
		if same {
			out.preserved = append(out.preserved, r.String())
		} else {
			out.modified = append(out.modified, r.String())
		}
	}
	for _, r := range before {
		if _, ok := afterByID[r.ID()]; !ok {
			out.removed = append(out.removed, r.String())
		}
	}
	return out, nil
}

func equal(a, b *manifests.Resource) (bool, error) {
	left, err := manifests.EncodeStream([]*manifests.Resource{a})
	if err != nil {
		return false, err
	}
	right, err := manifests.EncodeStream([]*manifests.Resource{b})
	if err != nil {
		return false, err
	}
	return string(left) == string(right), nil
}
