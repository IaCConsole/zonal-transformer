package validate

import (
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

type nodeAffinityBlock struct {
	Required *struct {
		NodeSelectorTerms []nodeSelectorTerm `yaml:"nodeSelectorTerms"`
	} `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
	Preferred []struct {
		Weight     int32            `yaml:"weight"`
		Preference nodeSelectorTerm `yaml:"preference"`
	} `yaml:"preferredDuringSchedulingIgnoredDuringExecution"`
}

type nodeSelectorTerm struct {
	MatchExpressions []nodeRequirement `yaml:"matchExpressions"`
	MatchFields      []nodeRequirement `yaml:"matchFields"`
}

type nodeRequirement struct {
	Key      string   `yaml:"key"`
	Operator string   `yaml:"operator"`
	Values   []string `yaml:"values"`
}

type podAffinityBlock struct {
	Required  []podAffinityTerm         `yaml:"requiredDuringSchedulingIgnoredDuringExecution"`
	Preferred []weightedPodAffinityTerm `yaml:"preferredDuringSchedulingIgnoredDuringExecution"`
}

type weightedPodAffinityTerm struct {
	Weight          int32           `yaml:"weight"`
	PodAffinityTerm podAffinityTerm `yaml:"podAffinityTerm"`
}

type podAffinityTerm struct {
	TopologyKey       string         `yaml:"topologyKey"`
	LabelSelector     *labelSelector `yaml:"labelSelector"`
	Namespaces        []string       `yaml:"namespaces"`
	NamespaceSelector *labelSelector `yaml:"namespaceSelector"`
}

func checkZoneScheduling(targets *targetSet, p *policy.Policy, rep *Report) {
	for _, t := range targets.list {
		checkTargetZoneScheduling(t, p.Spec.Zones, rep)
	}
}

func checkTargetZoneScheduling(t *manifests.Resource, zones []string, rep *Report) {
	allowed := make(map[string]bool, len(zones))
	for _, z := range zones {
		allowed[z] = true
	}

	if n := t.Get("spec", "template", "spec", "nodeSelector"); n != nil {
		if n.Kind != yaml.MappingNode {
			rep.Errorf(t.String(), "nodeSelector must be a mapping")
		} else if v, ok := manifests.StringMap(n)[policy.ZoneTopologyKey]; ok {
			if !contains(zones, v) {
				rep.Errorf(t.String(), "nodeSelector pins pods to zone %q, which is not in spec.zones", v)
			} else {
				for z := range allowed {
					if z != v {
						delete(allowed, z)
					}
				}
			}
		}
	}

	var aff nodeAffinityBlock
	if n := t.Get("spec", "template", "spec", "affinity", "nodeAffinity"); n != nil {
		if err := n.Decode(&aff); err != nil {
			rep.Errorf(t.String(), "cannot parse nodeAffinity: %v", err)
			return
		}
	}

	reachable := map[string]bool{}
	if aff.Required == nil || len(aff.Required.NodeSelectorTerms) == 0 {
		for z := range allowed {
			reachable[z] = true
		}
	} else {
		for _, term := range aff.Required.NodeSelectorTerms {
			termAllowed := cloneSet(allowed)
			for _, expr := range term.MatchExpressions {
				if expr.Key != policy.ZoneTopologyKey {
					continue
				}
				for z := range termAllowed {
					if !nodeRequirementAllows(expr, z) {
						delete(termAllowed, z)
					}
				}
			}
			for z := range termAllowed {
				reachable[z] = true
			}
		}
	}

	var missing []string
	for _, z := range zones {
		if !reachable[z] {
			missing = append(missing, z)
		}
	}
	if len(missing) > 0 {
		rep.Errorf(t.String(), "scheduling constraints exclude zone(s) %s: generated Deployments there would be unschedulable", strings.Join(missing, ", "))
	}

	for _, pref := range aff.Preferred {
		for _, expr := range pref.Preference.MatchExpressions {
			if expr.Key == policy.ZoneTopologyKey {
				rep.Warnf(t.String(), "preferred node affinity references zone %s; every zonal Deployment will prefer the same zone", strings.Join(expr.Values, ","))
				break
			}
		}
	}

	podLabels := podTemplateLabels(t)
	checkPodAffinity(t, "podAffinity", podLabels, rep)
	checkPodAffinity(t, "podAntiAffinity", podLabels, rep)
}

func checkPodAffinity(t *manifests.Resource, field string, podLabels map[string]string, rep *Report) {
	n := t.Get("spec", "template", "spec", "affinity", field)
	if n == nil {
		return
	}
	var block podAffinityBlock
	if err := n.Decode(&block); err != nil {
		rep.Errorf(t.String(), "cannot parse %s: %v", field, err)
		return
	}

	kind := "affinity"
	if field == "podAntiAffinity" {
		kind = "anti-affinity"
	}

	for _, term := range block.Required {
		if !termRelevant(term, t.Namespace(), podLabels) {
			continue
		}
		rep.Errorf(t.String(), "required pod %s on zone topology matches this workload's pods; zonal Deployments sharing labels would not be schedulable", kind)
	}
	for _, pref := range block.Preferred {
		if !termRelevant(pref.PodAffinityTerm, t.Namespace(), podLabels) {
			continue
		}
		rep.Warnf(t.String(), "preferred pod %s on zone topology matches this workload's pods; review its effect on zonal scheduling", kind)
	}
}

func termRelevant(term podAffinityTerm, namespace string, podLabels map[string]string) bool {
	if term.TopologyKey != policy.ZoneTopologyKey {
		return false
	}
	if !termAppliesToNamespace(term, namespace) {
		return false
	}
	// A null or empty labelSelector in a pod affinity term matches no objects.
	if term.LabelSelector == nil || term.LabelSelector.isEmpty() {
		return false
	}
	return term.LabelSelector.matches(podLabels)
}

func termAppliesToNamespace(term podAffinityTerm, namespace string) bool {
	if term.NamespaceSelector != nil {
		// Conservative: it may select this namespace.
		return true
	}
	if len(term.Namespaces) == 0 {
		return true // own namespace
	}
	return contains(term.Namespaces, namespace)
}

func nodeRequirementAllows(e nodeRequirement, zone string) bool {
	switch e.Operator {
	case "In":
		return contains(e.Values, zone)
	case "NotIn":
		return !contains(e.Values, zone)
	case "Exists":
		return true
	case "DoesNotExist":
		return false
	default:
		return false
	}
}

func cloneSet(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
