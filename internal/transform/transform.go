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

	targetDeployments := make(map[string]bool, len(p.Spec.Targets))
	for _, t := range p.Spec.Targets {
		if t.Kind == "Deployment" {
			targetDeployments[t.Namespace+"/"+t.Name] = true
		}
	}
	hpaByDeployment, targetedHPAs := indexHPAs(resources, targetDeployments)

	var out []*manifests.Resource
	for _, r := range resources {
		switch {
		case r.Kind() == "Deployment" && targetDeployments[r.Namespace()+"/"+r.Name()]:
			children, childNotes, err := zonalDeployments(r, p)
			if err != nil {
				return Result{}, fmt.Errorf("transform %s: %w", r.String(), err)
			}
			notes = append(notes, childNotes...)

			hpa := hpaByDeployment[r.Namespace()+"/"+r.Name()]
			if hpa != nil {
				notes = append(notes, argoReplicaNote(r)...)
			}
			notes = append(notes, coexistCapacityNotes(r, hpa, p)...)

			if p.MigrationMode() == policy.MigrationCoexist {
				out = append(out, r)
			}
			out = append(out, children...)

		case targetedHPAs[r.ID()]:
			if p.MigrationMode() == policy.MigrationCoexist {
				out = append(out, r)
			}
			for _, zone := range p.Spec.Zones {
				child, err := fanOutHPA(r, zone, p)
				if err != nil {
					return Result{}, fmt.Errorf("transform %s: %w", r.String(), err)
				}
				out = append(out, child)
			}

		default:
			out = append(out, r)
		}
	}

	return Result{Resources: out, Notes: notes}, nil
}

// indexHPAs maps "<namespace>/<deployment>" to its HPA and records the IDs of
// HPAs that target a policy target. Duplicate targets are rejected earlier by
// validation.
func indexHPAs(resources []*manifests.Resource, targetDeployments map[string]bool) (map[string]*manifests.Resource, map[string]bool) {
	byDeployment := map[string]*manifests.Resource{}
	targeted := map[string]bool{}

	for _, r := range resources {
		if r.Kind() != "HorizontalPodAutoscaler" {
			continue
		}
		ref := r.Get("spec", "scaleTargetRef")
		if ref == nil || nodeString(ref, "kind") != "Deployment" {
			continue
		}
		key := r.Namespace() + "/" + nodeString(ref, "name")
		if !targetDeployments[key] {
			continue
		}
		byDeployment[key] = r
		targeted[r.ID()] = true
	}
	return byDeployment, targeted
}

// argoReplicaNote records the Argo CD ownership requirement for HPA-managed
// zonal Deployments.
func argoReplicaNote(dep *manifests.Resource) []string {
	return []string{fmt.Sprintf(
		"%s: HPA-managed zonal Deployments are initialized at the per-zone minimum; "+
			"configure Argo CD ignoreDifferences for /spec/replicas with RespectIgnoreDifferences=true, "+
			"otherwise sync overwrites HPA scaling", dep.String())}
}

// coexistCapacityNotes reports declared replica ranges during coexistence.
// These are declarations from manifests, not health or capacity checks.
func coexistCapacityNotes(dep, hpa *manifests.Resource, p *policy.Policy) []string {
	if p.MigrationMode() != policy.MigrationCoexist || p.Spec.Replicas == nil {
		return nil
	}
	n := len(p.Spec.Zones)
	zonalMin, err := p.Spec.Replicas.PerZoneMin(n)
	if err != nil {
		return nil
	}
	zonalMax, err := p.Spec.Replicas.PerZoneMax(n)
	if err != nil {
		return nil
	}
	aggMin, aggMax := zonalMin*n, zonalMax*n

	srcMin, srcMax := 0, 0
	if hpa != nil {
		srcMin = 1
		if v := intValue(hpa.Get("spec", "minReplicas")); v != nil {
			srcMin = *v
		}
		if v := intValue(hpa.Get("spec", "maxReplicas")); v != nil {
			srcMax = *v
		}
	} else if v := intValue(dep.Get("spec", "replicas")); v != nil {
		srcMin, srcMax = *v, *v
	}

	if srcMax == 0 {
		return []string{fmt.Sprintf(
			"%s: coexist zonal aggregate declares %d-%d replicas (%d-%d x %d); source capacity is unknown; declarations are not a health check",
			dep.String(), aggMin, aggMax, zonalMin, zonalMax, n)}
	}
	return []string{fmt.Sprintf(
		"%s: coexist source declares %d-%d replicas and zonal aggregate declares %d-%d (%d-%d x %d), combined %d-%d; declarations only, not a health check",
		dep.String(), srcMin, srcMax, aggMin, aggMax, zonalMin, zonalMax, n, srcMin+aggMin, srcMax+aggMax)}
}
