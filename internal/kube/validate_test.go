package kube

import (
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func typedDeployment(t *testing.T) *appsv1.Deployment {
	t.Helper()
	dep, err := Deployment(mustResource(t, deploymentDoc))
	if err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	return dep
}

func hasProblem(problems []error, substr string) bool {
	for _, p := range problems {
		if strings.Contains(p.Error(), substr) {
			return true
		}
	}
	return false
}

func TestValidateDeployment(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*appsv1.Deployment)
		want   string
	}{
		{
			name:   "valid",
			mutate: func(*appsv1.Deployment) {},
		},
		{
			name:   "nil selector",
			mutate: func(d *appsv1.Deployment) { d.Spec.Selector = nil },
			want:   "spec.selector is required",
		},
		{
			name: "selector does not match template",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Selector.MatchLabels["app"] = "other"
			},
			want: "does not match",
		},
		{
			name: "invalid selector operator",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Selector.MatchExpressions = []metav1.LabelSelectorRequirement{
					{Key: "app", Operator: "Bogus"},
				}
			},
			want: "spec.selector is invalid",
		},
		{
			name: "negative replicas",
			mutate: func(d *appsv1.Deployment) {
				replicas := int32(-1)
				d.Spec.Replicas = &replicas
			},
			want: "spec.replicas must be >= 0",
		},
		{
			name: "recreate strategy",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Strategy.Type = appsv1.RecreateDeploymentStrategyType
			},
			want: "Recreate",
		},
		{
			name: "no containers",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Containers = nil
			},
			want: "containers must not be empty",
		},
		{
			name: "duplicate container name",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Containers = append(
					d.Spec.Template.Spec.Containers, d.Spec.Template.Spec.Containers[0])
			},
			want: "duplicate container name",
		},
		{
			name: "empty image",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Containers[0].Image = ""
			},
			want: "image is required",
		},
		{
			name: "volume mount without volume",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "data", MountPath: "/data"}}
			},
			want: "references an undefined volume",
		},
		{
			name: "duplicate volume name",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "data"}, {Name: "data"}}
			},
			want: "duplicate volume name",
		},
		{
			name: "request exceeds limit",
			mutate: func(d *appsv1.Deployment) {
				d.Spec.Template.Spec.Containers[0].Resources.Limits = corev1.ResourceList{
					corev1.ResourceCPU: resource.MustParse("100m"),
				}
			},
			want: "exceeds limit",
		},
		{
			name:   "invalid metadata name",
			mutate: func(d *appsv1.Deployment) { d.Name = "Bad_Name" },
			want:   "metadata.name",
		},
		{
			name:   "negative minReadySeconds",
			mutate: func(d *appsv1.Deployment) { d.Spec.MinReadySeconds = -1 },
			want:   "minReadySeconds",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dep := typedDeployment(t)
			tt.mutate(dep)
			problems := ValidateDeployment(dep)
			if tt.want == "" {
				if len(problems) != 0 {
					t.Fatalf("unexpected problems: %v", problems)
				}
				return
			}
			if !hasProblem(problems, tt.want) {
				t.Fatalf("no problem containing %q; got %v", tt.want, problems)
			}
		})
	}
}

func TestValidateDeploymentNil(t *testing.T) {
	problems := ValidateDeployment(nil)
	if !hasProblem(problems, "nil Deployment") {
		t.Fatalf("problems = %v, want a nil Deployment error", problems)
	}
}

// Decoding and validation are separate: containers: null decodes, but the
// object is not usable for transformation.
func TestDecodeAndValidateAreSeparate(t *testing.T) {
	r := mustResource(t, `apiVersion: apps/v1
kind: Deployment
metadata:
  name: nulls
  namespace: ns
spec:
  selector:
    matchLabels:
      app: nulls
  template:
    metadata:
      labels:
        app: nulls
    spec:
      containers: null
`)
	dep, err := Deployment(r)
	if err != nil {
		t.Fatalf("decode should succeed, got: %v", err)
	}
	if !hasProblem(ValidateDeployment(dep), "containers must not be empty") {
		t.Fatal("containers: null should fail validation")
	}
}
