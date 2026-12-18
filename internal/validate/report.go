// Package validate checks a rendered manifest set against a ZonalPolicy
// before any transformation happens. It reports every problem it finds and
// distinguishes static errors from availability warnings.
package validate

import (
	"errors"
	"fmt"
	"strings"
)

// Severity of a finding.
type Severity string

const (
	// SeverityError means the transformation must not proceed.
	SeverityError Severity = "error"
	// SeverityWarning means the transformation can proceed but a human should
	// review the availability implications.
	SeverityWarning Severity = "warning"
)

// Finding is one validation result.
type Finding struct {
	Severity Severity
	Resource string
	Message  string
}

func (f Finding) String() string {
	return fmt.Sprintf("%s: %s: %s", strings.ToUpper(string(f.Severity)), f.Resource, f.Message)
}

// Report collects findings in deterministic order.
type Report struct {
	Findings []Finding
}

// Errorf records an error finding.
func (r *Report) Errorf(resource, format string, args ...any) {
	r.Findings = append(r.Findings, Finding{Severity: SeverityError, Resource: resource, Message: fmt.Sprintf(format, args...)})
}

// Warnf records a warning finding.
func (r *Report) Warnf(resource, format string, args ...any) {
	r.Findings = append(r.Findings, Finding{Severity: SeverityWarning, Resource: resource, Message: fmt.Sprintf(format, args...)})
}

// Errors returns the error findings.
func (r Report) Errors() []Finding { return r.filter(SeverityError) }

// Warnings returns the warning findings.
func (r Report) Warnings() []Finding { return r.filter(SeverityWarning) }

func (r Report) filter(s Severity) []Finding {
	var out []Finding
	for _, f := range r.Findings {
		if f.Severity == s {
			out = append(out, f)
		}
	}
	return out
}

// HasErrors reports whether any error finding exists.
func (r Report) HasErrors() bool { return len(r.Errors()) > 0 }

// Err joins the error findings into one error, or returns nil.
func (r Report) Err() error {
	var errs []error
	for _, f := range r.Errors() {
		errs = append(errs, fmt.Errorf("%s: %s", f.Resource, f.Message))
	}
	return errors.Join(errs...)
}

// String renders all findings, one per line.
func (r Report) String() string {
	var b strings.Builder
	for _, f := range r.Findings {
		b.WriteString(f.String())
		b.WriteByte('\n')
	}
	return b.String()
}
