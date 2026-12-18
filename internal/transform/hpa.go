package transform

import (
	"fmt"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/naming"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

// fanOutHPA produces the zonal HPA for one zone. It clones the source HPA and
// changes only its name, reserved labels, target reference and replica bounds.
// Metrics, behavior, annotations and unknown fields are preserved.
func fanOutHPA(src *manifests.Resource, zone string, p *policy.Policy) (*manifests.Resource, error) {
	ref := src.Get("spec", "scaleTargetRef")
	if ref == nil {
		return nil, fmt.Errorf("missing spec.scaleTargetRef")
	}
	sourceDeployment := nodeString(ref, "name")
	if sourceDeployment == "" {
		return nil, fmt.Errorf("spec.scaleTargetRef.name is empty")
	}

	child := src.Clone()

	meta := child.Metadata()
	if meta == nil {
		return nil, fmt.Errorf("missing metadata")
	}
	name := naming.ZonalName(sourceDeployment, zone)
	setMapping(meta, "name", stringNode(name))

	labels, err := ensureMapping(meta, "labels")
	if err != nil {
		return nil, err
	}
	setMapping(labels, naming.LabelZone, stringNode(naming.LabelValue(zone)))
	setMapping(labels, naming.LabelSource, stringNode(naming.LabelValue(src.Name())))
	setMapping(labels, naming.LabelPolicy, stringNode(naming.LabelValue(p.Metadata.Name)))
	setMapping(labels, naming.LabelManagedBy, stringNode(naming.ManagedByValue))

	spec, err := ensureMapping(child.Object(), "spec")
	if err != nil {
		return nil, err
	}
	target, err := ensureMapping(spec, "scaleTargetRef")
	if err != nil {
		return nil, err
	}
	setMapping(target, "apiVersion", stringNode("apps/v1"))
	setMapping(target, "kind", stringNode("Deployment"))
	setMapping(target, "name", stringNode(name))

	n := len(p.Spec.Zones)
	min, err := p.Spec.Replicas.PerZoneMin(n)
	if err != nil {
		return nil, err
	}
	max, err := p.Spec.Replicas.PerZoneMax(n)
	if err != nil {
		return nil, err
	}
	setMapping(spec, "minReplicas", intNode(min))
	setMapping(spec, "maxReplicas", intNode(max))

	return child, nil
}
