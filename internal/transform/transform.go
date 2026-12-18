// Package transform applies a ZonalPolicy to rendered Kubernetes resources.
package transform

import (
	"fmt"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
	"github.com/IaCConsole/zonal-transformer/internal/validate"
)

// Result is the transformed resource set plus informational notes.
type Result struct {
	Resources []*manifests.Resource
	Notes     []string
}

// Transform validates the input and applies the policy. It fails closed: on
// any validation error no transformed resources are returned.
func Transform(resources []*manifests.Resource, p *policy.Policy) (Result, error) {
	if p == nil || !p.Enabled() {
		return Result{Resources: resources}, nil
	}

	rep := validate.PreTransform(resources, p)
	if rep.HasErrors() {
		return Result{}, rep.Err()
	}
	notes := make([]string, 0, len(rep.Warnings()))
	for _, f := range rep.Warnings() {
		notes = append(notes, f.String())
	}

	hpaTargets := hpaTargetKeys(resources)
	targets := make(map[string]bool, len(p.Spec.Targets))
	for _, t := range p.Spec.Targets {
		targets[t.Kind+"|"+t.Namespace+"|"+t.Name] = true
	}

	var out []*manifests.Resource
	for _, r := range resources {
		if !targets[r.Kind()+"|"+r.Namespace()+"|"+r.Name()] {
			out = append(out, r)
			continue
		}

		hpaKey := r.Namespace() + "/" + r.Name()
		if hpaTargets[hpaKey] {
			if p.MigrationMode() == policy.MigrationZonal {
				return Result{}, fmt.Errorf("transform %s: HPA fan-out is not implemented yet; use migrationMode %q", r.String(), policy.MigrationCoexist)
			}
			notes = append(notes, fmt.Sprintf("%s: source HPA still targets the source Deployment; per-zone HPAs are not generated yet", r.String()))
		}

		children, childNotes, err := zonalDeployments(r, p)
		if err != nil {
			return Result{}, fmt.Errorf("transform %s: %w", r.String(), err)
		}
		notes = append(notes, childNotes...)

		if p.MigrationMode() == policy.MigrationCoexist {
			out = append(out, r)
		}
		out = append(out, children...)
	}

	return Result{Resources: out, Notes: notes}, nil
}

func hpaTargetKeys(resources []*manifests.Resource) map[string]bool {
	out := map[string]bool{}
	for _, r := range resources {
		if r.Kind() != "HorizontalPodAutoscaler" {
			continue
		}
		ref := r.Get("spec", "scaleTargetRef")
		if ref == nil {
			continue
		}
		if nodeString(ref, "kind") == "Deployment" {
			if name := nodeString(ref, "name"); name != "" {
				out[r.Namespace()+"/"+name] = true
			}
		}
	}
	return out
}
