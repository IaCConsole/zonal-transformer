package kube

import (
	"bytes"
	"strings"
	"testing"

	autoscalingv2 "k8s.io/api/autoscaling/v2"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const hpaDoc = `# vendor comment
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: payments
  namespace: payments
  labels:
    app: payments
  annotations:
    vendor.example.com/keep: "yes"
spec:
  futureField: true
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: payments
  minReplicas: 3
  maxReplicas: 12
  metrics:
    - type: Resource
      resource:
        name: cpu
        target:
          type: Utilization
          averageUtilization: 60
    - type: External
      external:
        metric:
          name: queue_depth
          selector:
            matchLabels:
              queue: payments
        target:
          type: Value
          value: "100"
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 300
      selectPolicy: Max
      policies:
        - type: Percent
          value: 10
          periodSeconds: 60
`

func typedHPA(t *testing.T) *autoscalingv2.HorizontalPodAutoscaler {
	t.Helper()
	hpa, err := HorizontalPodAutoscaler(mustResource(t, hpaDoc))
	if err != nil {
		t.Fatalf("HorizontalPodAutoscaler: %v", err)
	}
	return hpa
}

func TestHorizontalPodAutoscaler(t *testing.T) {
	hpa := typedHPA(t)
	if hpa.Name != "payments" || hpa.Namespace != "payments" {
		t.Fatalf("identity = %s/%s", hpa.Namespace, hpa.Name)
	}
	if hpa.Spec.MinReplicas == nil || *hpa.Spec.MinReplicas != 3 {
		t.Fatalf("minReplicas = %v", hpa.Spec.MinReplicas)
	}
	if hpa.Spec.MaxReplicas != 12 {
		t.Fatalf("maxReplicas = %d", hpa.Spec.MaxReplicas)
	}
	if len(hpa.Spec.Metrics) != 2 {
		t.Fatalf("got %d metrics, want 2", len(hpa.Spec.Metrics))
	}
	if hpa.Spec.Behavior == nil || hpa.Spec.Behavior.ScaleDown == nil {
		t.Fatal("behavior not decoded")
	}
}

func TestValidateHPA(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*autoscalingv2.HorizontalPodAutoscaler)
		want   string
	}{
		{name: "valid", mutate: func(*autoscalingv2.HorizontalPodAutoscaler) {}},
		{
			name:   "maxReplicas zero",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) { h.Spec.MaxReplicas = 0 },
			want:   "maxReplicas must be >= 1",
		},
		{
			name: "min above max",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				min := int32(13)
				h.Spec.MinReplicas = &min
			},
			want: "must be <= maxReplicas",
		},
		{
			name: "unknown metric type",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics = []autoscalingv2.MetricSpec{{Type: "Bogus"}}
			},
			want: "unsupported metric type",
		},
		{
			name: "resource metric without block",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics = []autoscalingv2.MetricSpec{{Type: autoscalingv2.ResourceMetricSourceType}}
			},
			want: "resource is required",
		},
		{
			name: "resource metric without name",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics = []autoscalingv2.MetricSpec{{
					Type: autoscalingv2.ResourceMetricSourceType,
					Resource: &autoscalingv2.ResourceMetricSource{
						Target: autoscalingv2.MetricTarget{Type: autoscalingv2.UtilizationMetricType, AverageUtilization: int32Ptr(50)},
					},
				}}
			},
			want: "resource.name is required",
		},
		{
			name: "utilization out of range",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics[0].Resource.Target.AverageUtilization = int32Ptr(0)
			},
			want: "between 1 and 100",
		},
		{
			name: "pods metric with value target",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics = []autoscalingv2.MetricSpec{{
					Type: autoscalingv2.PodsMetricSourceType,
					Pods: &autoscalingv2.PodsMetricSource{
						Metric: autoscalingv2.MetricIdentifier{Name: "requests"},
						Target: autoscalingv2.MetricTarget{
							Type:  autoscalingv2.ValueMetricType,
							Value: resource.NewMilliQuantity(10, resource.DecimalSI),
						},
					},
				}}
			},
			want: "is not supported here",
		},
		{
			name: "external metric without name",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics[1].External.Metric.Name = ""
			},
			want: "external.metric.name is required",
		},
		{
			name: "invalid metric selector",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Metrics[1].External.Metric.Selector.MatchExpressions = []metav1.LabelSelectorRequirement{
					{Key: "queue", Operator: "Bogus"},
				}
			},
			want: "selector is invalid",
		},
		{
			name: "invalid select policy",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				bad := autoscalingv2.ScalingPolicySelect("Nope")
				h.Spec.Behavior.ScaleDown.SelectPolicy = &bad
			},
			want: "selectPolicy",
		},
		{
			name: "invalid policy period",
			mutate: func(h *autoscalingv2.HorizontalPodAutoscaler) {
				h.Spec.Behavior.ScaleDown.Policies[0].PeriodSeconds = 0
			},
			want: "periodSeconds",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hpa := typedHPA(t)
			tt.mutate(hpa)
			problems := ValidateHPA(hpa)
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

func TestHPAUnknownFieldsPreservedAndNodeUntouched(t *testing.T) {
	r := mustResource(t, hpaDoc)
	before := encode(t, r)
	if _, err := HorizontalPodAutoscaler(r); err != nil {
		t.Fatalf("HorizontalPodAutoscaler: %v", err)
	}
	after := encode(t, r)
	if !bytes.Equal(before, after) {
		t.Fatalf("typed decode mutated the node tree:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
	for _, want := range []string{"futureField", "vendor.example.com/keep", "# vendor comment"} {
		if !strings.Contains(string(after), want) {
			t.Fatalf("output lost %q:\n%s", want, after)
		}
	}
}

func TestHorizontalPodAutoscalerRejectsV1(t *testing.T) {
	r := mustResource(t, strings.Replace(hpaDoc, "autoscaling/v2", "autoscaling/v1", 1))
	if _, err := HorizontalPodAutoscaler(r); err == nil || !strings.Contains(err.Error(), "not a autoscaling/v2 HorizontalPodAutoscaler") {
		t.Fatalf("error = %v, want an apiVersion mismatch", err)
	}
}

func int32Ptr(i int32) *int32 { return &i }
