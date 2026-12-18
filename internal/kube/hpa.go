package kube

import (
	"fmt"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
)

// HorizontalPodAutoscaler returns the typed view of an autoscaling/v2 HPA.
func HorizontalPodAutoscaler(r *manifests.Resource) (*autoscalingv2.HorizontalPodAutoscaler, error) {
	if err := requireKind(r, "autoscaling", "v2", "HorizontalPodAutoscaler"); err != nil {
		return nil, err
	}
	hpa, err := DecodeInto[autoscalingv2.HorizontalPodAutoscaler](r)
	if err != nil {
		return nil, err
	}
	return &hpa, nil
}

// ValidateHPA checks semantic invariants of a typed autoscaling/v2 HPA.
//
// It is not Kubernetes schema validation or API-server admission validation.
// Metric partitioning across zones cannot be established here.
func ValidateHPA(hpa *autoscalingv2.HorizontalPodAutoscaler) []error {
	if hpa == nil {
		return []error{fmt.Errorf("nil HorizontalPodAutoscaler")}
	}

	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	for _, e := range apivalidation.ValidateObjectMeta(
		&hpa.ObjectMeta, true, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"),
	) {
		errs = append(errs, e)
	}

	if hpa.Spec.ScaleTargetRef.Kind == "" {
		add("spec.scaleTargetRef.kind is required")
	}
	if hpa.Spec.ScaleTargetRef.Name == "" {
		add("spec.scaleTargetRef.name is required")
	}

	minReplicas := int32(1)
	if hpa.Spec.MinReplicas != nil {
		minReplicas = *hpa.Spec.MinReplicas
	}
	if minReplicas < 0 {
		add("spec.minReplicas must be >= 0, got %d", minReplicas)
	}
	if hpa.Spec.MaxReplicas < 1 {
		add("spec.maxReplicas must be >= 1, got %d", hpa.Spec.MaxReplicas)
	}
	if minReplicas > hpa.Spec.MaxReplicas {
		add("spec.minReplicas (%d) must be <= maxReplicas (%d)", minReplicas, hpa.Spec.MaxReplicas)
	}

	for i, m := range hpa.Spec.Metrics {
		errs = append(errs, validateMetric(i, m)...)
	}

	if b := hpa.Spec.Behavior; b != nil {
		errs = append(errs, validateScalingRules("scaleUp", b.ScaleUp)...)
		errs = append(errs, validateScalingRules("scaleDown", b.ScaleDown)...)
	}

	return errs
}

func validateMetric(i int, m autoscalingv2.MetricSpec) []error {
	var errs []error
	prefix := fmt.Sprintf("spec.metrics[%d]", i)

	switch m.Type {
	case autoscalingv2.ResourceMetricSourceType:
		if m.Resource == nil {
			return []error{fmt.Errorf("%s.resource is required", prefix)}
		}
		if m.Resource.Name == "" {
			errs = append(errs, fmt.Errorf("%s.resource.name is required", prefix))
		}
		errs = append(errs, validateTarget(prefix+".resource.target", m.Resource.Target,
			autoscalingv2.UtilizationMetricType, autoscalingv2.AverageValueMetricType)...)

	case autoscalingv2.ContainerResourceMetricSourceType:
		if m.ContainerResource == nil {
			return []error{fmt.Errorf("%s.containerResource is required", prefix)}
		}
		if m.ContainerResource.Container == "" {
			errs = append(errs, fmt.Errorf("%s.containerResource.container is required", prefix))
		}
		if m.ContainerResource.Name == "" {
			errs = append(errs, fmt.Errorf("%s.containerResource.name is required", prefix))
		}
		errs = append(errs, validateTarget(prefix+".containerResource.target", m.ContainerResource.Target,
			autoscalingv2.UtilizationMetricType, autoscalingv2.AverageValueMetricType)...)

	case autoscalingv2.PodsMetricSourceType:
		if m.Pods == nil {
			return []error{fmt.Errorf("%s.pods is required", prefix)}
		}
		errs = append(errs, validateMetricIdentifier(prefix+".pods.metric", m.Pods.Metric)...)
		errs = append(errs, validateTarget(prefix+".pods.target", m.Pods.Target,
			autoscalingv2.AverageValueMetricType)...)

	case autoscalingv2.ObjectMetricSourceType:
		if m.Object == nil {
			return []error{fmt.Errorf("%s.object is required", prefix)}
		}
		if m.Object.DescribedObject.Kind == "" || m.Object.DescribedObject.Name == "" {
			errs = append(errs, fmt.Errorf("%s.object.describedObject requires kind and name", prefix))
		}
		errs = append(errs, validateMetricIdentifier(prefix+".object.metric", m.Object.Metric)...)
		errs = append(errs, validateTarget(prefix+".object.target", m.Object.Target,
			autoscalingv2.ValueMetricType, autoscalingv2.AverageValueMetricType)...)

	case autoscalingv2.ExternalMetricSourceType:
		if m.External == nil {
			return []error{fmt.Errorf("%s.external is required", prefix)}
		}
		errs = append(errs, validateMetricIdentifier(prefix+".external.metric", m.External.Metric)...)
		errs = append(errs, validateTarget(prefix+".external.target", m.External.Target,
			autoscalingv2.ValueMetricType, autoscalingv2.AverageValueMetricType)...)

	default:
		errs = append(errs, fmt.Errorf("%s: unsupported metric type %q", prefix, m.Type))
	}

	return errs
}

func validateMetricIdentifier(prefix string, id autoscalingv2.MetricIdentifier) []error {
	var errs []error
	if id.Name == "" {
		errs = append(errs, fmt.Errorf("%s.name is required", prefix))
	}
	if id.Selector != nil {
		if _, err := metav1.LabelSelectorAsSelector(id.Selector); err != nil {
			errs = append(errs, fmt.Errorf("%s.selector is invalid: %v", prefix, err))
		}
	}
	return errs
}

func validateTarget(prefix string, target autoscalingv2.MetricTarget, allowed ...autoscalingv2.MetricTargetType) []error {
	var errs []error

	set := 0
	if target.AverageUtilization != nil {
		set++
	}
	if target.Value != nil {
		set++
	}
	if target.AverageValue != nil {
		set++
	}
	if set > 1 {
		errs = append(errs, fmt.Errorf("%s sets more than one of averageUtilization, value and averageValue", prefix))
	}

	allowedHere := false
	names := make([]string, len(allowed))
	for i, a := range allowed {
		names[i] = string(a)
		if target.Type == a {
			allowedHere = true
		}
	}
	if !allowedHere {
		return append(errs, fmt.Errorf("%s.type %q is not supported here (allowed: %v)", prefix, target.Type, names))
	}

	switch target.Type {
	case autoscalingv2.UtilizationMetricType:
		if target.AverageUtilization == nil {
			errs = append(errs, fmt.Errorf("%s.averageUtilization is required", prefix))
		} else if *target.AverageUtilization < 1 || *target.AverageUtilization > 100 {
			errs = append(errs, fmt.Errorf("%s.averageUtilization must be between 1 and 100, got %d", prefix, *target.AverageUtilization))
		}
	case autoscalingv2.ValueMetricType:
		if target.Value == nil {
			errs = append(errs, fmt.Errorf("%s.value is required", prefix))
		}
	case autoscalingv2.AverageValueMetricType:
		if target.AverageValue == nil {
			errs = append(errs, fmt.Errorf("%s.averageValue is required", prefix))
		}
	default:
		errs = append(errs, fmt.Errorf("%s.type %q is unknown", prefix, target.Type))
	}
	return errs
}

func validateScalingRules(name string, rules *autoscalingv2.HPAScalingRules) []error {
	if rules == nil {
		return nil
	}
	prefix := "spec.behavior." + name
	var errs []error

	if w := rules.StabilizationWindowSeconds; w != nil && (*w < 0 || *w > 3600) {
		errs = append(errs, fmt.Errorf("%s.stabilizationWindowSeconds must be between 0 and 3600, got %d", prefix, *w))
	}
	if s := rules.SelectPolicy; s != nil {
		switch *s {
		case autoscalingv2.MaxChangePolicySelect, autoscalingv2.MinChangePolicySelect, autoscalingv2.DisabledPolicySelect:
		default:
			errs = append(errs, fmt.Errorf("%s.selectPolicy %q is invalid", prefix, *s))
		}
	}
	for i, pol := range rules.Policies {
		switch pol.Type {
		case autoscalingv2.PodsScalingPolicy, autoscalingv2.PercentScalingPolicy:
		default:
			errs = append(errs, fmt.Errorf("%s.policies[%d].type %q is invalid", prefix, i, pol.Type))
		}
		if pol.Value < 0 {
			errs = append(errs, fmt.Errorf("%s.policies[%d].value must be >= 0", prefix, i))
		}
		if pol.PeriodSeconds < 1 || pol.PeriodSeconds > 1800 {
			errs = append(errs, fmt.Errorf("%s.policies[%d].periodSeconds must be between 1 and 1800, got %d", prefix, i, pol.PeriodSeconds))
		}
	}
	return errs
}
