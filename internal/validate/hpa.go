package validate

import (
	"fmt"
	"strings"

	autoscalingv2 "k8s.io/api/autoscaling/v2"

	"github.com/IaCConsole/zonal-transformer/internal/kube"
	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

// checkHPAs validates HPA wiring and returns the IDs of Deployments that are
// HPA-managed.
func checkHPAs(idx *index, targets *targetSet, p *policy.Policy, rep *Report) map[string]bool {
	managed := map[string]bool{}
	seen := map[string]*manifests.Resource{}

	for _, h := range idx.ofKind("HorizontalPodAutoscaler") {
		ref := h.Get("spec", "scaleTargetRef")
		if ref == nil {
			rep.Errorf(h.String(), "missing spec.scaleTargetRef")
			continue
		}
		kind, name := "", ""
		if n := manifests.MappingValue(ref, "kind"); n != nil {
			kind = n.Value
		}
		if n := manifests.MappingValue(ref, "name"); n != nil {
			name = n.Value
		}
		if kind != "Deployment" {
			continue
		}

		key := h.Namespace() + "/Deployment/" + name
		if prev, ok := seen[key]; ok {
			rep.Errorf(h.String(), "duplicate HPA target %s (also targeted by %s)", key, prev.String())
		} else {
			seen[key] = h
		}

		matches := idx.find("Deployment", h.Namespace(), name)
		if len(matches) == 0 {
			msg := fmt.Sprintf("scaleTargetRef points to Deployment %s/%s, which is not in the rendered manifests", h.Namespace(), name)
			if others := namespacesFor(idx, "Deployment", name); len(others) > 0 {
				msg += fmt.Sprintf(" (same name exists in namespace(s): %s)", strings.Join(others, ", "))
			}
			rep.Warnf(h.String(), "%s", msg)
			continue
		}
		if len(matches) > 1 {
			rep.Errorf(h.String(), "scaleTargetRef is ambiguous: %d Deployments match %s/%s", len(matches), h.Namespace(), name)
			continue
		}
		target := matches[0]
		managed[target.ID()] = true

		min := intValue(h.Get("spec", "minReplicas"))
		max := intValue(h.Get("spec", "maxReplicas"))
		if min != nil && max != nil && *min > *max {
			rep.Errorf(h.String(), "minReplicas (%d) must be <= maxReplicas (%d)", *min, *max)
		}

		if targets.contains(target) {
			checkTargetedHPA(h, target, p, rep)
		}
	}
	return managed
}

func checkTargetedHPA(h, target *manifests.Resource, p *policy.Policy, rep *Report) {
	if h.Group() != "autoscaling" || h.Version() != "v2" {
		rep.Unsupportedf(h.String(), "unsupported HPA apiVersion %q: only autoscaling/v2 is supported", h.APIVersion())
		return
	}

	checkReservedKeys(rep, h, "metadata.labels", manifests.StringMap(h.Get("metadata", "labels")))

	hpa, err := kube.HorizontalPodAutoscaler(h)
	if err != nil {
		rep.Errorf(h.String(), "%v", err)
		return
	}
	for _, problem := range kube.ValidateHPA(hpa) {
		rep.Errorf(h.String(), "%v", problem)
	}

	if p.Spec.Replicas == nil {
		rep.Errorf(h.String(), "target %s is HPA-managed; policy spec.replicas is required", target.String())
	} else {
		checkHPAReplicaRanges(h, hpa, p, rep)
	}
	checkHPAMetricPartitioning(h, hpa, p, rep)
	checkHPAOwnerReferences(h, hpa, target, rep)
}

// checkHPAMetricPartitioning flags metrics whose value is shared by every
// zonal HPA. It cannot prove whether a metric is actually partitioned by zone.
func checkHPAMetricPartitioning(h *manifests.Resource, hpa *autoscalingv2.HorizontalPodAutoscaler, p *policy.Policy, rep *Report) {
	allow := p.Spec.Scaling != nil && p.Spec.Scaling.AllowNonPartitionedMetrics

	for _, m := range hpa.Spec.Metrics {
		var name, targetType string
		var selectorSet bool

		switch m.Type {
		case autoscalingv2.ObjectMetricSourceType:
			if m.Object == nil {
				continue
			}
			name = m.Object.Metric.Name
			targetType = string(m.Object.Target.Type)
			selectorSet = m.Object.Metric.Selector != nil
		case autoscalingv2.ExternalMetricSourceType:
			if m.External == nil {
				continue
			}
			name = m.External.Metric.Name
			targetType = string(m.External.Target.Type)
			selectorSet = m.External.Metric.Selector != nil
		default:
			continue
		}

		detail := fmt.Sprintf("%s metric %q with target type %s is shared by every zonal HPA", m.Type, name, targetType)
		switch targetType {
		case string(autoscalingv2.ValueMetricType):
			detail += "; each zonal HPA reacts to the full value"
		case string(autoscalingv2.AverageValueMetricType):
			detail += "; each zonal HPA divides the same value by its own pod count"
		}
		if selectorSet {
			detail += "; a metric selector is present, but zone partitioning cannot be verified from YAML"
		}

		if allow {
			rep.Warnf(h.String(), "%s; zonal HPAs will scale independently", detail)
		} else {
			rep.Errorf(h.String(), "%s; set spec.scaling.allowNonPartitionedMetrics to accept independent per-zone scaling", detail)
		}
	}
}

func checkHPAReplicaRanges(h *manifests.Resource, hpa *autoscalingv2.HorizontalPodAutoscaler, p *policy.Policy, rep *Report) {
	n := len(p.Spec.Zones)
	perMin, err := p.Spec.Replicas.PerZoneMin(n)
	if err != nil {
		rep.Errorf(h.String(), "%v", err)
		return
	}
	perMax, err := p.Spec.Replicas.PerZoneMax(n)
	if err != nil {
		rep.Errorf(h.String(), "%v", err)
		return
	}

	srcMin := 1
	if hpa.Spec.MinReplicas != nil {
		srcMin = int(*hpa.Spec.MinReplicas)
	}
	srcMax := int(hpa.Spec.MaxReplicas)
	aggMin, aggMax := perMin*n, perMax*n

	if aggMax < srcMin {
		rep.Errorf(h.String(), "policy aggregate max %d is below source minReplicas %d", aggMax, srcMin)
		return
	}
	if aggMin < srcMin {
		rep.Warnf(h.String(), "policy aggregate min %d is below source minReplicas %d", aggMin, srcMin)
	}
	if aggMin > srcMax {
		rep.Warnf(h.String(), "policy aggregate min %d exceeds source maxReplicas %d", aggMin, srcMax)
	} else if aggMax > srcMax {
		rep.Warnf(h.String(), "policy aggregate max %d exceeds source maxReplicas %d", aggMax, srcMax)
	}
	if p.Spec.Replicas.Mode == policy.ReplicaModePerZone && perMin == srcMin && perMax == srcMax {
		rep.Warnf(h.String(), "per-zone values equal the source HPA (%d-%d); aggregate capacity becomes %d-%d across %d zones",
			srcMin, srcMax, aggMin, aggMax, n)
	}
}

func checkHPAOwnerReferences(h *manifests.Resource, hpa *autoscalingv2.HorizontalPodAutoscaler, target *manifests.Resource, rep *Report) {
	for _, ref := range hpa.OwnerReferences {
		if ref.Kind == "Deployment" && ref.Name == target.Name() {
			rep.Errorf(h.String(), "ownerReference points to the source Deployment %s; generated HPAs would be garbage-collected at cutover", target.String())
			continue
		}
		rep.Warnf(h.String(), "ownerReference %s/%s is preserved on every generated HPA", ref.Kind, ref.Name)
	}
}
