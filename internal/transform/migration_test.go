package transform

import (
	"sort"
	"testing"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
)

func workloadNames(resources []*manifests.Resource, kind string) []string {
	var out []string
	for _, r := range resources {
		if r.Kind() == kind {
			out = append(out, r.Namespace()+"/"+r.Name())
		}
	}
	sort.Strings(out)
	return out
}

func assertWorkloads(t *testing.T, resources []*manifests.Resource, kind string, want ...string) {
	t.Helper()
	got := workloadNames(resources, kind)
	if len(got) != len(want) {
		t.Fatalf("%s count = %d, want %d: %v", kind, len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", kind, got, want)
		}
	}
}

// checkHPATargets asserts that every HPA targets an existing Deployment and
// that no two HPAs share a target. Two HPAs fighting over one Deployment would
// make scaling nondeterministic.
func checkHPATargets(t *testing.T, resources []*manifests.Resource) {
	t.Helper()
	deployments := map[string]bool{}
	for _, r := range resources {
		if r.Kind() == "Deployment" {
			deployments[r.Namespace()+"/"+r.Name()] = true
		}
	}
	byTarget := map[string]string{}
	for _, r := range resources {
		if r.Kind() != "HorizontalPodAutoscaler" {
			continue
		}
		ref := r.Get("spec", "scaleTargetRef")
		if ref == nil {
			t.Fatalf("HPA %s has no scaleTargetRef", r.String())
		}
		if kind := nodeString(ref, "kind"); kind != "Deployment" {
			t.Fatalf("HPA %s targets kind %q", r.String(), kind)
		}
		target := r.Namespace() + "/" + nodeString(ref, "name")
		if prev, ok := byTarget[target]; ok {
			t.Fatalf("HPAs %s and %s both target %s", prev, r.Name(), target)
		}
		byTarget[target] = r.Name()
		if !deployments[target] {
			t.Fatalf("HPA %s targets missing Deployment %s", r.String(), target)
		}
	}
}

func TestMigrationStages(t *testing.T) {
	coexist := run(t, transformPolicy, srcDeployment, srcHPA)
	checkHPATargets(t, coexist.Resources)
	assertWorkloads(t, coexist.Resources, "Deployment",
		"payments/payments",
		"payments/payments-eu-west-1a",
		"payments/payments-eu-west-1b",
		"payments/payments-eu-west-1c")
	assertWorkloads(t, coexist.Resources, "HorizontalPodAutoscaler",
		"payments/payments",
		"payments/payments-eu-west-1a",
		"payments/payments-eu-west-1b",
		"payments/payments-eu-west-1c")

	cutover := run(t, policyZonal(t), srcDeployment, srcHPA)
	checkHPATargets(t, cutover.Resources)
	assertWorkloads(t, cutover.Resources, "Deployment",
		"payments/payments-eu-west-1a",
		"payments/payments-eu-west-1b",
		"payments/payments-eu-west-1c")
	assertWorkloads(t, cutover.Resources, "HorizontalPodAutoscaler",
		"payments/payments-eu-west-1a",
		"payments/payments-eu-west-1b",
		"payments/payments-eu-west-1c")

	// A cutover applied on top of an already synced coexist stream must produce
	// the same manifests as a cutover rendered from the source.
	fromCoexist, err := Transform(decode(t, encodeResources(t, coexist.Resources)), parsePolicy(t, policyZonal(t)))
	if err != nil {
		t.Fatalf("cutover from coexist: %v", err)
	}
	checkHPATargets(t, fromCoexist.Resources)
	if got, want := encodeResources(t, fromCoexist.Resources), encodeResources(t, cutover.Resources); got != want {
		t.Fatalf("cutover from coexist differs from a fresh cutover\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}

	// Rollback is a Git revert: the source manifests are rendered again.
	rollback := run(t, transformPolicy, srcDeployment, srcHPA)
	checkHPATargets(t, rollback.Resources)
	if got, want := encodeResources(t, rollback.Resources), encodeResources(t, coexist.Resources); got != want {
		t.Fatalf("rollback differs from the coexist stage\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
