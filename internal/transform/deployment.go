package transform

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/naming"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

// zonalDeployments produces one Deployment per zone. Notes are deduplicated
// across zones.
func zonalDeployments(src *manifests.Resource, p *policy.Policy) ([]*manifests.Resource, []string, error) {
	var out []*manifests.Resource
	var notes []string
	seen := map[string]bool{}
	addNote := func(n string) {
		if !seen[n] {
			seen[n] = true
			notes = append(notes, n)
		}
	}

	for _, zone := range p.Spec.Zones {
		child := src.Clone()
		childNotes, err := applyZone(child, src, zone, p)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", src.String(), err)
		}
		for _, n := range childNotes {
			addNote(n)
		}
		out = append(out, child)
	}
	return out, notes, nil
}

func applyZone(child, src *manifests.Resource, zone string, p *policy.Policy) ([]string, error) {
	var notes []string
	zoneLabel := naming.LabelValue(zone)

	meta := child.Metadata()
	if meta == nil {
		return nil, fmt.Errorf("missing metadata")
	}
	setMapping(meta, "name", stringNode(naming.ZonalName(src.Name(), zone)))

	labels, err := ensureMapping(meta, "labels")
	if err != nil {
		return nil, err
	}
	setMapping(labels, naming.LabelZone, stringNode(zoneLabel))
	setMapping(labels, naming.LabelSource, stringNode(naming.LabelValue(src.Name())))
	setMapping(labels, naming.LabelPolicy, stringNode(naming.LabelValue(p.Metadata.Name)))
	setMapping(labels, naming.LabelManagedBy, stringNode(naming.ManagedByValue))

	spec, err := ensureMapping(child.Object(), "spec")
	if err != nil {
		return nil, err
	}

	// Unique selector: the original selector plus the zone label. Services keep
	// selecting all zonal pods because pod template labels only gain the zone.
	selector, err := ensureMapping(spec, "selector")
	if err != nil {
		return nil, err
	}
	if exprs := manifests.MappingValue(selector, "matchExpressions"); exprs != nil {
		if exprs.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("spec.selector.matchExpressions must be a sequence")
		}
		for _, e := range exprs.Content {
			if k := manifests.MappingValue(e, "key"); k != nil && strings.HasPrefix(k.Value, naming.LabelPrefix) {
				return nil, fmt.Errorf("spec.selector.matchExpressions references reserved label %q", k.Value)
			}
		}
	}
	matchLabels, err := ensureMapping(selector, "matchLabels")
	if err != nil {
		return nil, err
	}
	if manifests.MappingValue(matchLabels, naming.LabelZone) != nil {
		return nil, fmt.Errorf("spec.selector.matchLabels already contains reserved label %q", naming.LabelZone)
	}
	setMapping(matchLabels, naming.LabelZone, stringNode(zoneLabel))
	selectorLabels := manifests.StringMap(matchLabels)

	template, err := ensureMapping(spec, "template")
	if err != nil {
		return nil, err
	}
	templateMeta, err := ensureMapping(template, "metadata")
	if err != nil {
		return nil, err
	}
	templateLabels, err := ensureMapping(templateMeta, "labels")
	if err != nil {
		return nil, err
	}
	if manifests.MappingValue(templateLabels, naming.LabelZone) != nil {
		return nil, fmt.Errorf("pod template labels already contain reserved label %q", naming.LabelZone)
	}
	setMapping(templateLabels, naming.LabelZone, stringNode(zoneLabel))

	podLabels := manifests.StringMap(templateLabels)
	for _, k := range sortedKeys(selectorLabels) {
		if podLabels[k] != selectorLabels[k] {
			return nil, fmt.Errorf("pod template label %q = %q does not match selector value %q", k, podLabels[k], selectorLabels[k])
		}
	}

	templateSpec := manifests.MappingValue(template, "spec")
	if templateSpec == nil || templateSpec.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("spec.template.spec is missing or not a mapping")
	}

	if err := applyZoneAffinity(templateSpec, zone); err != nil {
		return nil, err
	}
	spreadNotes, err := applyTopologySpread(templateSpec, selectorLabels, p)
	if err != nil {
		return nil, err
	}
	notes = append(notes, spreadNotes...)

	if err := applyRollout(spec, p); err != nil {
		return nil, err
	}
	notes = append(notes, applyReplicas(spec, p)...)

	return notes, nil
}

// applyZoneAffinity appends a required zone expression to every existing
// nodeSelectorTerm. Appending to each term preserves the OR semantics between
// terms while adding the zone as an AND condition.
func applyZoneAffinity(templateSpec *yaml.Node, zone string) error {
	affinity, err := ensureMapping(templateSpec, "affinity")
	if err != nil {
		return err
	}
	nodeAffinity, err := ensureMapping(affinity, "nodeAffinity")
	if err != nil {
		return err
	}
	required, err := ensureMapping(nodeAffinity, "requiredDuringSchedulingIgnoredDuringExecution")
	if err != nil {
		return err
	}
	terms, err := ensureSequence(required, "nodeSelectorTerms")
	if err != nil {
		return err
	}
	if len(terms.Content) == 0 {
		terms.Content = append(terms.Content, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
	}

	for i, term := range terms.Content {
		if term.Kind != yaml.MappingNode {
			return fmt.Errorf("spec.template.spec.affinity...nodeSelectorTerms[%d] is not a mapping", i)
		}
		exprs, err := ensureSequence(term, "matchExpressions")
		if err != nil {
			return err
		}
		exprs.Content = append(exprs.Content, zoneExpression(zone))
	}
	return nil
}

func zoneExpression(zone string) *yaml.Node {
	e := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setMapping(e, "key", stringNode(policy.ZoneTopologyKey))
	setMapping(e, "operator", stringNode("In"))
	setMapping(e, "values", &yaml.Node{
		Kind:    yaml.SequenceNode,
		Tag:     "!!seq",
		Content: []*yaml.Node{stringNode(zone)},
	})
	return e
}

// applyTopologySpread drops zone-scoped spread constraints (they are
// unschedulable inside a single-zone Deployment) and enforces the policy's
// within-zone spread.
func applyTopologySpread(templateSpec *yaml.Node, selectorLabels map[string]string, p *policy.Policy) ([]string, error) {
	var notes []string

	if tss := manifests.MappingValue(templateSpec, "topologySpreadConstraints"); tss != nil {
		if tss.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("spec.template.spec.topologySpreadConstraints must be a sequence")
		}
		kept := make([]*yaml.Node, 0, len(tss.Content))
		for _, c := range tss.Content {
			if nodeString(c, "topologyKey") == policy.ZoneTopologyKey {
				notes = append(notes, "removed zone-scoped topology spread constraint: zone affinity already scopes each Deployment")
				continue
			}
			kept = append(kept, c)
		}
		tss.Content = kept
		if len(kept) == 0 {
			removeMapping(templateSpec, "topologySpreadConstraints")
		}
	}

	key := p.Spec.Topology.Key
	tss := manifests.MappingValue(templateSpec, "topologySpreadConstraints")
	var existing *yaml.Node
	if tss != nil {
		for _, c := range tss.Content {
			if nodeString(c, "topologyKey") == key {
				existing = c
				break
			}
		}
	}
	if existing != nil {
		setMapping(existing, "maxSkew", intNode(*p.Spec.Topology.MaxSkew))
		setMapping(existing, "whenUnsatisfiable", stringNode(p.Spec.Topology.WhenUnsatisfiable))
		return notes, nil
	}

	constraint := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setMapping(constraint, "maxSkew", intNode(*p.Spec.Topology.MaxSkew))
	setMapping(constraint, "topologyKey", stringNode(key))
	setMapping(constraint, "whenUnsatisfiable", stringNode(p.Spec.Topology.WhenUnsatisfiable))
	labelSelector := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setMapping(labelSelector, "matchLabels", mappingFromMap(selectorLabels))
	setMapping(constraint, "labelSelector", labelSelector)

	if tss == nil {
		setMapping(templateSpec, "topologySpreadConstraints",
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{constraint}})
	} else {
		tss.Content = append(tss.Content, constraint)
	}
	return notes, nil
}

func applyRollout(spec *yaml.Node, p *policy.Policy) error {
	if strategy := manifests.MappingValue(spec, "strategy"); strategy != nil {
		if typ := manifests.MappingValue(strategy, "type"); typ != nil && typ.Value == "Recreate" {
			return fmt.Errorf("strategy Recreate cannot provide zero-downtime; refusing to transform")
		}
	}

	strategy, err := ensureMapping(spec, "strategy")
	if err != nil {
		return err
	}
	setMapping(strategy, "type", stringNode("RollingUpdate"))
	rolling, err := ensureMapping(strategy, "rollingUpdate")
	if err != nil {
		return err
	}

	maxUnavailable := policy.IntOrString{Value: 0}
	maxSurge := policy.IntOrString{Value: 1}
	if a := p.Spec.Availability; a != nil && a.Rollout != nil {
		if a.Rollout.MaxUnavailable != nil {
			maxUnavailable = *a.Rollout.MaxUnavailable
		}
		if a.Rollout.MaxSurge != nil {
			maxSurge = *a.Rollout.MaxSurge
		}
		if a.Rollout.MinReadySeconds != nil {
			setMapping(spec, "minReadySeconds", intNode(*a.Rollout.MinReadySeconds))
		}
	}
	setMapping(rolling, "maxUnavailable", intOrStringNode(maxUnavailable))
	setMapping(rolling, "maxSurge", intOrStringNode(maxSurge))
	return nil
}

func applyReplicas(spec *yaml.Node, p *policy.Policy) []string {
	if p.Spec.Replicas != nil {
		if min, err := p.Spec.Replicas.PerZoneMin(len(p.Spec.Zones)); err == nil {
			setMapping(spec, "replicas", intNode(min))
			return nil
		}
	}
	if manifests.MappingValue(spec, "replicas") == nil {
		return []string{"source has no spec.replicas: generated Deployments will default to 1 replica"}
	}
	return []string{"spec.replicas copied to every zone: total capacity multiplies by the number of zones"}
}

func nodeString(n *yaml.Node, key string) string {
	if v := manifests.MappingValue(n, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}
