package kube

import (
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apivalidation "k8s.io/apimachinery/pkg/api/validation"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation/field"
)

// ValidateDeployment checks semantic invariants of a typed Deployment.
//
// It is not Kubernetes schema validation or API-server admission validation,
// and it does not make availability claims. Decoding and validation are
// deliberately separate: an object that decodes (for example one with
// containers: null) can still be invalid here.
func ValidateDeployment(dep *appsv1.Deployment) []error {
	if dep == nil {
		return []error{fmt.Errorf("nil Deployment")}
	}

	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	for _, e := range apivalidation.ValidateObjectMeta(
		&dep.ObjectMeta, true, apivalidation.NameIsDNSSubdomain, field.NewPath("metadata"),
	) {
		errs = append(errs, e)
	}

	switch dep.Spec.Selector {
	case nil:
		add("spec.selector is required")
	default:
		sel, err := metav1.LabelSelectorAsSelector(dep.Spec.Selector)
		if err != nil {
			add("spec.selector is invalid: %v", err)
		} else if !sel.Matches(labels.Set(dep.Spec.Template.Labels)) {
			add("spec.selector does not match spec.template.metadata.labels")
		}
	}

	if dep.Spec.Replicas != nil && *dep.Spec.Replicas < 0 {
		add("spec.replicas must be >= 0, got %d", *dep.Spec.Replicas)
	}
	if dep.Spec.MinReadySeconds < 0 {
		add("spec.minReadySeconds must be >= 0, got %d", dep.Spec.MinReadySeconds)
	}
	if dep.Spec.ProgressDeadlineSeconds != nil && *dep.Spec.ProgressDeadlineSeconds <= 0 {
		add("spec.progressDeadlineSeconds must be > 0, got %d", *dep.Spec.ProgressDeadlineSeconds)
	}
	if dep.Spec.RevisionHistoryLimit != nil && *dep.Spec.RevisionHistoryLimit < 0 {
		add("spec.revisionHistoryLimit must be >= 0, got %d", *dep.Spec.RevisionHistoryLimit)
	}

	switch dep.Spec.Strategy.Type {
	case "", appsv1.RollingUpdateDeploymentStrategyType:
		if ru := dep.Spec.Strategy.RollingUpdate; ru != nil {
			if ru.MaxUnavailable != nil && ru.MaxUnavailable.IntValue() < 0 {
				add("spec.strategy.rollingUpdate.maxUnavailable must be >= 0")
			}
			if ru.MaxSurge != nil && ru.MaxSurge.IntValue() < 0 {
				add("spec.strategy.rollingUpdate.maxSurge must be >= 0")
			}
		}
	case appsv1.RecreateDeploymentStrategyType:
		add("spec.strategy.type Recreate cannot provide zero-downtime")
	default:
		add("unsupported spec.strategy.type %q", dep.Spec.Strategy.Type)
	}

	errs = append(errs, validatePodSpec(&dep.Spec.Template.Spec)...)
	return errs
}

func validatePodSpec(pod *corev1.PodSpec) []error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	if len(pod.Containers) == 0 {
		add("spec.template.spec.containers must not be empty")
	}

	names := map[string]bool{}
	all := make([]corev1.Container, 0, len(pod.InitContainers)+len(pod.Containers))
	all = append(all, pod.InitContainers...)
	all = append(all, pod.Containers...)
	for _, c := range all {
		switch {
		case c.Name == "":
			add("container name is required")
		case names[c.Name]:
			add("duplicate container name %q", c.Name)
		default:
			names[c.Name] = true
		}
		if c.Image == "" {
			add("container %q: image is required", c.Name)
		}
		for name, limit := range c.Resources.Limits {
			if req, ok := c.Resources.Requests[name]; ok && req.Cmp(limit) > 0 {
				add("container %q: request %s=%s exceeds limit %s", c.Name, name, req.String(), limit.String())
			}
		}
	}

	volumes := map[string]bool{}
	for _, v := range pod.Volumes {
		switch {
		case v.Name == "":
			add("volume name is required")
		case volumes[v.Name]:
			add("duplicate volume name %q", v.Name)
		default:
			volumes[v.Name] = true
		}
	}
	for _, c := range pod.Containers {
		for _, m := range c.VolumeMounts {
			if !volumes[m.Name] {
				add("container %q: volumeMount %q references an undefined volume", c.Name, m.Name)
			}
		}
	}

	portNames := map[string]bool{}
	for _, c := range pod.Containers {
		for _, port := range c.Ports {
			if port.ContainerPort <= 0 || port.ContainerPort > 65535 {
				add("container %q: invalid containerPort %d", c.Name, port.ContainerPort)
			}
			if port.Name == "" {
				continue
			}
			if portNames[port.Name] {
				add("duplicate container port name %q", port.Name)
			}
			portNames[port.Name] = true
		}
	}

	return errs
}
