package report

import (
	"bytes"
	"strings"
	"testing"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
	"github.com/IaCConsole/zonal-transformer/internal/validate"
)

const (
	cmA = `apiVersion: v1
kind: ConfigMap
metadata:
  name: a
  namespace: ns
data:
  k: v
`
	cmC = `apiVersion: v1
kind: ConfigMap
metadata:
  name: c
  namespace: ns
data:
  k: v
`
	svcB = `apiVersion: v1
kind: Service
metadata:
  name: b
  namespace: ns
spec:
  selector:
    app: b
  ports:
    - port: 80
`
)

func resources(t *testing.T, docs ...string) []*manifests.Resource {
	t.Helper()
	res, err := manifests.DecodeStream([]byte(strings.Join(docs, "\n---\n")))
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	return res
}

func testPolicy(t *testing.T) *policy.Policy {
	t.Helper()
	p, err := policy.Parse([]byte(`apiVersion: zonal-transformer.io/v1alpha1
kind: ZonalPolicy
metadata:
  name: payments
spec:
  enabled: true
  strategy: PerZone
  zones: [a, b]
  targets:
    - kind: Deployment
      namespace: ns
      name: app
  replicas:
    mode: perZone
    minPerZone: 1
    maxPerZone: 3
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return p
}

func render(t *testing.T, in Input) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, in); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestRenderChanges(t *testing.T) {
	modified := strings.Replace(svcB, "  name: b", "  name: b\n  labels:\n    changed: \"yes\"", 1)

	out := render(t, Input{
		Policy: testPolicy(t),
		Before: resources(t, cmA, svcB),
		After:  resources(t, cmA, cmC, modified),
	})

	for _, want := range []string{
		"Policy: payments",
		"Generated (1):\n  ConfigMap/ns/c",
		"Preserved (1):\n  ConfigMap/ns/a",
		"Removed (0):",
		"Modified (1):\n  Service/ns/b",
		"PASS: 0 errors, 0 warning(s)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("report missing %q:\n%s", want, out)
		}
	}
}

func TestRenderErrorsAndWarnings(t *testing.T) {
	out := render(t, Input{
		Policy: testPolicy(t),
		Before: resources(t, cmA),
		Findings: []validate.Finding{
			{Severity: validate.SeverityError, Resource: "Deployment/ns/x", Message: "boom"},
			{Severity: validate.SeverityWarning, Resource: "Deployment/ns/x", Message: "careful"},
		},
	})

	for _, want := range []string{
		"FAIL: 1 error(s), 1 warning(s)",
		"Errors:\n  ERROR: Deployment/ns/x: boom",
		"Warnings:\n  WARNING: Deployment/ns/x: careful",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("report missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Generated") {
		t.Fatalf("report without transformed resources must not list changes:\n%s", out)
	}
}

func TestRenderDoesNotDuplicateWarningsInNotes(t *testing.T) {
	warning := validate.Finding{Severity: validate.SeverityWarning, Resource: "Deployment/ns/x", Message: "careful"}
	out := render(t, Input{
		Policy:   testPolicy(t),
		Before:   resources(t, cmA),
		After:    resources(t, cmA),
		Findings: []validate.Finding{warning},
		Notes:    []string{warning.String(), "custom note"},
	})

	if got := strings.Count(out, "careful"); got != 1 {
		t.Fatalf("warning appears %d times, want 1:\n%s", got, out)
	}
	if !strings.Contains(out, "custom note") {
		t.Fatalf("custom note missing:\n%s", out)
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	in := Input{
		Policy: testPolicy(t),
		Before: resources(t, cmA, svcB),
		After:  resources(t, cmA, cmC),
	}
	first := render(t, in)
	second := render(t, in)
	if first != second {
		t.Fatalf("report is not deterministic:\n%s\n---\n%s", first, second)
	}
}
