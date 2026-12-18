package validate

import (
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/naming"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

// podTemplateLabels returns the pod labels of a workload kind, or nil.
func podTemplateLabels(r *manifests.Resource) map[string]string {
	var path []string
	switch r.Kind() {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
		path = []string{"spec", "template", "metadata", "labels"}
	case "CronJob":
		path = []string{"spec", "jobTemplate", "spec", "template", "metadata", "labels"}
	case "Pod":
		path = []string{"metadata", "labels"}
	default:
		return nil
	}
	return manifests.StringMap(r.Get(path...))
}

func checkServices(resources []*manifests.Resource, rep *Report) {
	type workload struct {
		r      *manifests.Resource
		labels map[string]string
	}
	var workloads []workload
	for _, r := range resources {
		if labels := podTemplateLabels(r); labels != nil {
			workloads = append(workloads, workload{r, labels})
		}
	}

	for _, svc := range resources {
		if svc.Kind() != "Service" || svc.Group() != "" {
			continue
		}
		selNode := svc.Get("spec", "selector")
		if selNode == nil {
			continue
		}
		if selNode.Kind != yaml.MappingNode {
			rep.Errorf(svc.String(), "spec.selector must be a mapping")
			continue
		}
		sel := manifests.StringMap(selNode)
		if len(sel) == 0 {
			continue // selectorless Service: endpoints are managed externally
		}
		for _, k := range sortedKeys(sel) {
			if strings.HasPrefix(k, naming.LabelPrefix) {
				rep.Errorf(svc.String(), "selector uses reserved label %q", k)
			}
		}

		var matches []workload
		for _, w := range workloads {
			if subset(sel, w.labels) {
				matches = append(matches, w)
			}
		}
		switch len(matches) {
		case 0:
			rep.Warnf(svc.String(), "selector matches no rendered workload pod template")
		case 1:
		default:
			names := make([]string, len(matches))
			for i, w := range matches {
				names[i] = w.r.String()
			}
			rep.Warnf(svc.String(), "selector matches %d workloads (%s); endpoints will be shared", len(matches), strings.Join(names, ", "))
		}
	}
}

func checkHPAs(idx *index, targets *targetSet, p *policy.Policy, rep *Report) map[string]bool {
	managed := map[string]bool{}
	seen := map[string]*manifests.Resource{}

	for _, h := range idx.ofKind("HorizontalPodAutoscaler") {
		var ref struct {
			APIVersion string `yaml:"apiVersion"`
			Kind       string `yaml:"kind"`
			Name       string `yaml:"name"`
		}
		n := h.Get("spec", "scaleTargetRef")
		if n == nil {
			rep.Errorf(h.String(), "missing spec.scaleTargetRef")
			continue
		}
		if err := n.Decode(&ref); err != nil {
			rep.Errorf(h.String(), "cannot parse scaleTargetRef: %v", err)
			continue
		}
		if ref.Kind != "Deployment" {
			continue
		}

		key := h.Namespace() + "/Deployment/" + ref.Name
		if prev, ok := seen[key]; ok {
			rep.Errorf(h.String(), "duplicate HPA target %s (also targeted by %s)", key, prev.String())
		} else {
			seen[key] = h
		}

		matches := idx.find("Deployment", h.Namespace(), ref.Name)
		if len(matches) == 0 {
			rep.Warnf(h.String(), "scaleTargetRef points to Deployment %s/%s, which is not in the rendered manifests", h.Namespace(), ref.Name)
			continue
		}
		target := matches[0]
		managed[target.ID()] = true

		min := intValue(h.Get("spec", "minReplicas"))
		max := intValue(h.Get("spec", "maxReplicas"))
		if min != nil && max != nil && *min > *max {
			rep.Errorf(h.String(), "minReplicas (%d) must be <= maxReplicas (%d)", *min, *max)
		}
		if targets.contains(target) && p.Spec.Replicas == nil {
			rep.Errorf(h.String(), "target %s is HPA-managed; policy spec.replicas is required", target.String())
		}
	}
	return managed
}

func checkReplicaSafety(targets *targetSet, hpaManaged map[string]bool, rep *Report) {
	for _, t := range targets.list {
		replicas := intValue(t.Get("spec", "replicas"))
		if replicas != nil && *replicas == 0 {
			rep.Warnf(t.String(), "target has spec.replicas 0; there is no serving capacity to preserve")
		}
		if replicas != nil && *replicas == 1 && !hpaManaged[t.ID()] {
			rep.Warnf(t.String(), "target runs a single replica; zero-downtime depends on surge capacity and readiness")
		}

		containers := t.Get("spec", "template", "spec", "containers")
		if containers == nil || containers.Kind != yaml.SequenceNode {
			continue
		}
		for _, c := range containers.Content {
			name := ""
			if n := manifests.MappingValue(c, "name"); n != nil {
				name = n.Value
			}
			if manifests.MappingValue(c, "readinessProbe") == nil {
				rep.Warnf(t.String(), "container %q has no readinessProbe; rollout readiness cannot be verified", name)
			}
		}
	}
}

func checkPDBs(resources []*manifests.Resource, targets *targetSet, p *policy.Policy, rep *Report) {
	for _, r := range resources {
		if r.Kind() != "PodDisruptionBudget" {
			continue
		}
		var sel labelSelector
		if n := r.Get("spec", "selector"); n != nil {
			if err := n.Decode(&sel); err != nil {
				rep.Errorf(r.String(), "cannot parse selector: %v", err)
				continue
			}
		}
		empty := sel.isEmpty()
		if empty {
			rep.Warnf(r.String(), "empty selector matches all pods in the namespace")
		}

		var matched []string
		for _, t := range targets.list {
			if empty || sel.matches(podTemplateLabels(t)) {
				matched = append(matched, t.String())
			}
		}

		matchesAny := empty
		if !matchesAny {
			for _, other := range resources {
				if labels := podTemplateLabels(other); labels != nil && sel.matches(labels) {
					matchesAny = true
					break
				}
			}
		}
		if !matchesAny {
			rep.Warnf(r.String(), "selector matches no rendered workload")
		}
		if len(matched) == 0 {
			continue
		}

		rep.Warnf(r.String(), "PDB spans all zonal Deployments (%s); protection remains global, not per zone", strings.Join(matched, ", "))

		if v := intOrString(r.Get("spec", "minAvailable")); v != nil && v.IsPercent && v.Value >= 100 {
			rep.Warnf(r.String(), "minAvailable %s may block all voluntary disruptions", v)
		}
		if v := intOrString(r.Get("spec", "maxUnavailable")); v != nil && v.Value == 0 {
			rep.Warnf(r.String(), "maxUnavailable 0 blocks all evictions, including node drains")
		}
		if p.Spec.Replicas != nil && p.Spec.Replicas.MinPerZone != nil {
			total := *p.Spec.Replicas.MinPerZone * len(p.Spec.Zones)
			if v := intOrString(r.Get("spec", "minAvailable")); v != nil && !v.IsPercent && v.Value >= total {
				rep.Warnf(r.String(), "minAvailable %d >= total zonal minimum %d; evictions may be blocked", v.Value, total)
			}
		}
	}
}

func intValue(n *yaml.Node) *int {
	if n == nil || n.Kind != yaml.ScalarNode {
		return nil
	}
	i, err := strconv.Atoi(n.Value)
	if err != nil {
		return nil
	}
	return &i
}

func intOrString(n *yaml.Node) *policy.IntOrString {
	if n == nil {
		return nil
	}
	var v policy.IntOrString
	if err := n.Decode(&v); err != nil {
		return nil
	}
	return &v
}
