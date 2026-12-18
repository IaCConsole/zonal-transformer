package validate

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/naming"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

// PreTransform validates rendered resources against a policy. It never
// mutates the resources. When the policy is disabled it returns an empty
// report.
func PreTransform(resources []*manifests.Resource, p *policy.Policy) Report {
	var rep Report
	if p == nil || !p.Enabled() {
		return rep
	}

	idx := newIndex(resources, &rep)
	targets := resolveTargets(idx, p, &rep)

	checkReservedLabels(targets, &rep)
	checkDuplicateSelectors(idx, targets, &rep)
	checkTargetDeployments(targets, &rep)
	checkZoneScheduling(targets, p, &rep)
	hpaManaged := checkHPAs(idx, targets, p, &rep)
	checkReplicaSafety(targets, hpaManaged, &rep)
	checkServices(resources, &rep)
	checkPDBs(resources, targets, p, &rep)
	checkGeneratedNames(targets, p, idx, &rep)

	return rep
}

// targetSet is the resolved list of Deployments selected by the policy.
type targetSet struct {
	list []*manifests.Resource
	has  map[string]bool
}

func (t *targetSet) contains(r *manifests.Resource) bool {
	return t != nil && t.has[r.ID()]
}

func resolveTargets(idx *index, p *policy.Policy, rep *Report) *targetSet {
	ts := &targetSet{has: map[string]bool{}}
	for _, target := range p.Spec.Targets {
		label := fmt.Sprintf("%s/%s/%s", target.Kind, target.Namespace, target.Name)
		if target.Kind != "Deployment" {
			rep.Unsupportedf(label, "unsupported target kind %q: the MVP transforms Deployments only", target.Kind)
			continue
		}
		matches := idx.find(target.Kind, target.Namespace, target.Name)
		if len(matches) == 0 {
			msg := "target not found in rendered manifests"
			if others := namespacesFor(idx, target.Kind, target.Name); len(others) > 0 {
				msg += fmt.Sprintf(" (same name exists in namespace(s): %s)", strings.Join(others, ", "))
			}
			rep.Errorf(label, "%s", msg)
			continue
		}
		if len(matches) > 1 {
			rep.Errorf(label, "target is ambiguous: %d resources match", len(matches))
			continue
		}
		r := matches[0]
		if ts.has[r.ID()] {
			continue
		}
		ts.has[r.ID()] = true
		ts.list = append(ts.list, r)
	}
	return ts
}

func namespacesFor(idx *index, kind, name string) []string {
	var out []string
	for _, r := range idx.all {
		if r.Kind() == kind && r.Name() == name && r.Namespace() != "" {
			out = append(out, r.Namespace())
		}
	}
	return out
}

func checkReservedLabels(targets *targetSet, rep *Report) {
	for _, t := range targets.list {
		checkReservedKeys(rep, t, "metadata.labels", manifests.StringMap(t.Get("metadata", "labels")))
		checkReservedKeys(rep, t, "pod template labels", manifests.StringMap(t.Get("spec", "template", "metadata", "labels")))
		checkReservedKeys(rep, t, "spec.selector.matchLabels", manifests.StringMap(t.Get("spec", "selector", "matchLabels")))

		exprs := t.Get("spec", "selector", "matchExpressions")
		if exprs == nil || exprs.Kind != yaml.SequenceNode {
			continue
		}
		for _, e := range exprs.Content {
			if k := manifests.MappingValue(e, "key"); k != nil && strings.HasPrefix(k.Value, naming.LabelPrefix) {
				rep.Errorf(t.String(), "spec.selector.matchExpressions references reserved label %q", k.Value)
			}
		}
	}
}

func checkReservedKeys(rep *Report, t *manifests.Resource, location string, values map[string]string) {
	for _, k := range sortedKeys(values) {
		if strings.HasPrefix(k, naming.LabelPrefix) {
			rep.Errorf(t.String(), "%s contains reserved label %q", location, k)
		}
	}
}

func checkDuplicateSelectors(idx *index, targets *targetSet, rep *Report) {
	seen := map[string]*manifests.Resource{}
	for _, d := range idx.ofKind("Deployment") {
		n := d.Get("spec", "selector")
		if n == nil {
			rep.Errorf(d.String(), "missing spec.selector")
			continue
		}
		var sel labelSelector
		if err := n.Decode(&sel); err != nil {
			rep.Errorf(d.String(), "cannot parse spec.selector: %v", err)
			continue
		}
		key := d.Namespace() + "|" + sel.canonical()
		prev, ok := seen[key]
		if !ok {
			seen[key] = d
			continue
		}
		if targets.contains(d) || targets.contains(prev) {
			rep.Errorf(d.String(), "selector is identical to %s; the Deployments would adopt each other's pods", prev.String())
		} else {
			rep.Warnf(d.String(), "selector is identical to %s; the Deployments may adopt each other's pods", prev.String())
		}
	}
}

func checkGeneratedNames(targets *targetSet, p *policy.Policy, idx *index, rep *Report) {
	deploymentNames := map[string]string{}
	hpaNames := map[string]string{}

	for _, t := range targets.list {
		for _, zone := range p.Spec.Zones {
			name := naming.ZonalName(t.Name(), zone)
			checkGeneratedName(rep, idx, t, "apps", "Deployment", name, deploymentNames)
			checkGeneratedName(rep, idx, t, "autoscaling", "HorizontalPodAutoscaler", name, hpaNames)
		}
	}
}

func checkGeneratedName(rep *Report, idx *index, src *manifests.Resource, group, kind, name string, produced map[string]string) {
	key := src.Namespace() + "/" + name
	if prev, ok := produced[key]; ok && prev != src.ID() {
		rep.Errorf(src.String(), "generated %s name %s collides with output for %s", kind, key, prev)
	}
	produced[key] = src.ID()

	for _, existing := range idx.find(kind, src.Namespace(), name) {
		if existing.Group() != group {
			continue
		}
		if existing.ID() == src.ID() {
			continue
		}
		if isManaged(existing) {
			rep.Warnf(src.String(), "input already contains generated %s %s; it will be regenerated", kind, existing.String())
			continue
		}
		rep.Errorf(src.String(), "generated %s %s collides with existing %s", kind, existing.String(), existing.ID())
	}
}

func isManaged(r *manifests.Resource) bool {
	labels := manifests.StringMap(r.Get("metadata", "labels"))
	return labels[naming.LabelManagedBy] == naming.ManagedByValue
}
