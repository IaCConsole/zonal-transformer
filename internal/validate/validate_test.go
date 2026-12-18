package validate

import (
	"strings"
	"testing"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

const basePolicy = `apiVersion: zonal-transformer.io/v1alpha1
kind: ZonalPolicy
metadata:
  name: payments
spec:
  enabled: true
  strategy: PerZone
  zones:
    - eu-west-1a
    - eu-west-1b
    - eu-west-1c
  targets:
    - kind: Deployment
      namespace: payments
      name: payments
  replicas:
    mode: perZone
    minPerZone: 3
    maxPerZone: 12
`

const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
  labels:
    app: payments
spec:
  replicas: 3
  selector:
    matchLabels:
      app: payments
  template:
    metadata:
      labels:
        app: payments
    spec:
      containers:
        - name: api
          image: example/api:1
          readinessProbe:
            httpGet:
              path: /ready
              port: 8080
`

const hpa = `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: payments
  namespace: payments
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: payments
  minReplicas: 9
  maxReplicas: 36
`

const twinDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments-twin
  namespace: payments
spec:
  replicas: 2
  selector:
    matchLabels:
      app: payments
  template:
    metadata:
      labels:
        app: payments
    spec:
      containers:
        - name: api
          image: example/api:2
`

const canaryDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments-canary
  namespace: payments
spec:
  replicas: 1
  selector:
    matchLabels:
      app: payments
      tier: web
  template:
    metadata:
      labels:
        app: payments
        tier: web
    spec:
      containers:
        - name: api
          image: example/api:2
`

const pdb = `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: payments
  namespace: payments
spec:
  minAvailable: 2
  selector:
    matchLabels:
      app: payments
`

const existingZonal = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments-eu-west-1a
  namespace: payments
spec:
  replicas: 1
  selector:
    matchLabels:
      app: other
  template:
    metadata:
      labels:
        app: other
    spec:
      containers:
        - name: api
          image: example/api:3
`

func serviceWithSelector(selector string) string {
	return `apiVersion: v1
kind: Service
metadata:
  name: payments
  namespace: payments
spec:
  selector:
` + selector + `  ports:
    - port: 80
`
}

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("fixture does not contain %q", old)
	}
	return strings.Replace(s, old, new, 1)
}

func policyWithTarget(t *testing.T, name string) string {
	return replaceOnce(t, basePolicy,
		"    - kind: Deployment\n      namespace: payments\n      name: payments",
		"    - kind: Deployment\n      namespace: payments\n      name: "+name)
}

func policyWithTargetKind(t *testing.T, kind string) string {
	return replaceOnce(t, basePolicy, "    - kind: Deployment\n", "    - kind: "+kind+"\n")
}

func policyWithoutReplicas(t *testing.T) string {
	return replaceOnce(t, basePolicy, `  replicas:
    mode: perZone
    minPerZone: 3
    maxPerZone: 12
`, "")
}

func hpaWithTarget(t *testing.T, name string) string {
	return replaceOnce(t, hpa, "    name: payments\n  minReplicas", "    name: "+name+"\n  minReplicas")
}

func TestTargetDeploymentTypedValidation(t *testing.T) {
	const nullContainers = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
spec:
  selector:
    matchLabels:
      app: payments
  template:
    metadata:
      labels:
        app: payments
    spec:
      containers: null
`

	tests := []struct {
		name    string
		pol     string
		docs    []string
		wantErr string
	}{
		{
			name:    "containers null decodes but is invalid",
			pol:     basePolicy,
			docs:    []string{nullContainers},
			wantErr: "containers must not be empty",
		},
		{
			name:    "malformed replicas type",
			pol:     basePolicy,
			docs:    []string{replaceOnce(t, deployment, "replicas: 3", `replicas: "three"`)},
			wantErr: "decode",
		},
		{
			name:    "unsupported Deployment apiVersion",
			pol:     basePolicy,
			docs:    []string{replaceOnce(t, deployment, "apiVersion: apps/v1", "apiVersion: apps/v1beta1")},
			wantErr: "unsupported Deployment apiVersion",
		},
		{
			name: "request exceeds limit",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "          readinessProbe:",
				"          resources:\n            requests:\n              cpu: 500m\n            limits:\n              cpu: 100m\n          readinessProbe:")},
			wantErr: "exceeds limit",
		},
		{
			name:    "invalid metadata name",
			pol:     policyWithTarget(t, "Bad_Name"),
			docs:    []string{replaceOnce(t, deployment, "  name: payments\n  namespace: payments", "  name: Bad_Name\n  namespace: payments")},
			wantErr: "metadata.name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := runValidation(t, tt.pol, tt.docs...)
			assertFinding(t, rep, SeverityError, tt.wantErr)
		})
	}
}

func TestHPAValidationRules(t *testing.T) {
	externalMetric := `  metrics:
    - type: External
      external:
        metric:
          name: queue_depth
        target:
          type: Value
          value: "10"
`
	objectAverageMetric := `  metrics:
    - type: Object
      object:
        describedObject:
          apiVersion: v1
          kind: Service
          name: payments
        metric:
          name: requests_per_second
        target:
          type: AverageValue
          averageValue: "100"
`
	policyOptIn := replaceOnce(t, basePolicy, "  replicas:",
		"  scaling:\n    allowNonPartitionedMetrics: true\n  replicas:")
	policyLowMax := replaceOnce(t, basePolicy,
		"minPerZone: 3\n    maxPerZone: 12", "minPerZone: 1\n    maxPerZone: 2")

	tests := []struct {
		name     string
		pol      string
		docs     []string
		wantErr  string
		wantWarn string
	}{
		{
			name:    "v1 HPA targeted",
			pol:     basePolicy,
			docs:    []string{deployment, replaceOnce(t, hpa, "autoscaling/v2", "autoscaling/v1")},
			wantErr: "only autoscaling/v2",
		},
		{
			name:    "external metric rejected by default",
			pol:     basePolicy,
			docs:    []string{deployment, replaceOnce(t, hpa, "  maxReplicas: 36", "  maxReplicas: 36\n"+externalMetric)},
			wantErr: "allowNonPartitionedMetrics",
		},
		{
			name:     "external metric opt-in warns",
			pol:      policyOptIn,
			docs:     []string{deployment, replaceOnce(t, hpa, "  maxReplicas: 36", "  maxReplicas: 36\n"+externalMetric)},
			wantWarn: "zonal HPAs will scale independently",
		},
		{
			name:    "object averageValue diagnostic",
			pol:     basePolicy,
			docs:    []string{deployment, replaceOnce(t, hpa, "  maxReplicas: 36", "  maxReplicas: 36\n"+objectAverageMetric)},
			wantErr: "divides the same value by its own pod count",
		},
		{
			name:     "per-zone values equal source",
			pol:      basePolicy,
			docs:     []string{deployment, replaceOnce(t, hpa, "minReplicas: 9\n  maxReplicas: 36", "minReplicas: 3\n  maxReplicas: 12")},
			wantWarn: "aggregate capacity becomes",
		},
		{
			name:    "aggregate max below source min",
			pol:     policyLowMax,
			docs:    []string{deployment, hpa},
			wantErr: "below source minReplicas",
		},
		{
			name: "owner reference to source deployment",
			pol:  basePolicy,
			docs: []string{deployment, replaceOnce(t, hpa, "  namespace: payments",
				"  namespace: payments\n  ownerReferences:\n    - apiVersion: apps/v1\n      kind: Deployment\n      name: payments\n      uid: \"123\"")},
			wantErr: "garbage-collected",
		},
		{
			name: "reserved label on HPA",
			pol:  basePolicy,
			docs: []string{deployment, replaceOnce(t, hpa, "  namespace: payments",
				"  namespace: payments\n  labels:\n    zonal-transformer.io/zone: eu-west-1a")},
			wantErr: "reserved label",
		},
		{
			name: "malformed metric",
			pol:  basePolicy,
			docs: []string{deployment, replaceOnce(t, hpa, "  maxReplicas: 36",
				"  maxReplicas: 36\n  metrics:\n    - type: Resource\n      resource:\n        name: cpu\n        target:\n          type: Utilization\n          averageUtilization: 0")},
			wantErr: "between 1 and 100",
		},
		{
			name: "generated HPA name collision",
			pol:  basePolicy,
			docs: []string{deployment, hpa, `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: payments-eu-west-1a
  namespace: payments
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: ghost
  maxReplicas: 2
`},
			wantErr: "collides with existing",
		},
		{
			name:     "HPA in another namespace",
			pol:      basePolicy,
			docs:     []string{deployment, replaceOnce(t, hpa, "  namespace: payments", "  namespace: other")},
			wantWarn: "same name exists in namespace(s): payments",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := runValidation(t, tt.pol, tt.docs...)
			if tt.wantErr != "" {
				assertFinding(t, rep, SeverityError, tt.wantErr)
			} else if rep.HasErrors() {
				t.Fatalf("unexpected errors:\n%s", rep)
			}
			if tt.wantWarn != "" {
				assertFinding(t, rep, SeverityWarning, tt.wantWarn)
			}
		})
	}
}

func runValidation(t *testing.T, pol string, docs ...string) Report {
	t.Helper()
	p, err := policy.Parse([]byte(pol))
	if err != nil {
		t.Fatalf("parse policy: %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate policy: %v", err)
	}
	resources, err := manifests.DecodeStream([]byte(strings.Join(docs, "\n---\n")))
	if err != nil {
		t.Fatalf("decode manifests: %v", err)
	}
	return PreTransform(resources, p)
}

func assertFinding(t *testing.T, rep Report, severity Severity, substr string) {
	t.Helper()
	for _, f := range rep.Findings {
		if f.Severity == severity && strings.Contains(f.Message, substr) {
			return
		}
	}
	t.Fatalf("no %s finding containing %q; findings:\n%s", severity, substr, rep)
}

func TestPreTransform(t *testing.T) {
	tests := []struct {
		name     string
		pol      string
		docs     []string
		wantErr  string
		wantWarn string
		clean    bool
	}{
		{
			name:  "valid workload is clean",
			pol:   basePolicy,
			docs:  []string{deployment, serviceWithSelector("    app: payments\n"), hpa},
			clean: true,
		},
		{
			name:    "duplicate resource identity",
			pol:     basePolicy,
			docs:    []string{deployment, deployment},
			wantErr: "duplicate resource identity",
		},
		{
			name:    "duplicate deployment selector",
			pol:     basePolicy,
			docs:    []string{deployment, twinDeployment},
			wantErr: "selector is identical",
		},
		{
			name:    "target not found",
			pol:     policyWithTarget(t, "missing"),
			docs:    []string{deployment},
			wantErr: "target not found",
		},
		{
			name:    "unsupported target kind",
			pol:     policyWithTargetKind(t, "StatefulSet"),
			docs:    []string{deployment},
			wantErr: "unsupported target kind",
		},
		{
			name:    "service selector uses reserved label",
			pol:     basePolicy,
			docs:    []string{deployment, serviceWithSelector("    app: payments\n    zonal-transformer.io/zone: eu-west-1a\n")},
			wantErr: "reserved label",
		},
		{
			name:     "service selector matches nothing",
			pol:      basePolicy,
			docs:     []string{deployment, serviceWithSelector("    app: other\n")},
			wantWarn: "matches no rendered workload",
		},
		{
			name:     "service selector matches multiple workloads",
			pol:      basePolicy,
			docs:     []string{deployment, canaryDeployment, serviceWithSelector("    app: payments\n")},
			wantWarn: "matches 2 workloads",
		},
		{
			name:    "duplicate hpa target",
			pol:     basePolicy,
			docs:    []string{deployment, hpa, hpa},
			wantErr: "duplicate HPA target",
		},
		{
			name:     "hpa target missing",
			pol:      basePolicy,
			docs:     []string{deployment, hpaWithTarget(t, "ghost")},
			wantWarn: "not in the rendered manifests",
		},
		{
			name:    "hpa target requires replicas policy",
			pol:     policyWithoutReplicas(t),
			docs:    []string{deployment, hpa},
			wantErr: "spec.replicas is required",
		},
		{
			name:    "hpa min greater than max",
			pol:     basePolicy,
			docs:    []string{deployment, replaceOnce(t, hpa, "maxReplicas: 36", "maxReplicas: 2")},
			wantErr: "minReplicas",
		},
		{
			name:    "nodeSelector pins to unknown zone",
			pol:     basePolicy,
			docs:    []string{replaceOnce(t, deployment, "      containers:", "      nodeSelector:\n        topology.kubernetes.io/zone: us-east-1a\n      containers:")},
			wantErr: "not in spec.zones",
		},
		{
			name:    "nodeSelector pins to one policy zone",
			pol:     basePolicy,
			docs:    []string{replaceOnce(t, deployment, "      containers:", "      nodeSelector:\n        topology.kubernetes.io/zone: eu-west-1a\n      containers:")},
			wantErr: "exclude zone(s) eu-west-1b, eu-west-1c",
		},
		{
			name: "required node affinity excludes zones",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "      containers:", `      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
              - matchExpressions:
                  - key: topology.kubernetes.io/zone
                    operator: In
                    values: [eu-west-1a]
      containers:`)},
			wantErr: "exclude zone(s)",
		},
		{
			name: "required node affinity NotIn excludes a zone",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "      containers:", `      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
              - matchExpressions:
                  - key: topology.kubernetes.io/zone
                    operator: NotIn
                    values: [eu-west-1b]
      containers:`)},
			wantErr: "exclude zone(s) eu-west-1b",
		},
		{
			name: "preferred node affinity references zone",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "      containers:", `      affinity:
        nodeAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
            - weight: 100
              preference:
                matchExpressions:
                  - key: topology.kubernetes.io/zone
                    operator: In
                    values: [eu-west-1a]
      containers:`)},
			wantWarn: "preferred node affinity",
		},
		{
			name: "required pod anti-affinity across zones",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "      containers:", `      affinity:
        podAntiAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            - topologyKey: topology.kubernetes.io/zone
              labelSelector:
                matchLabels:
                  app: payments
      containers:`)},
			wantErr: "required pod anti-affinity",
		},
		{
			name: "preferred pod anti-affinity across zones",
			pol:  basePolicy,
			docs: []string{replaceOnce(t, deployment, "      containers:", `      affinity:
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
            - weight: 100
              podAffinityTerm:
                topologyKey: topology.kubernetes.io/zone
                labelSelector:
                  matchLabels:
                    app: payments
      containers:`)},
			wantWarn: "preferred pod anti-affinity",
		},
		{
			name:     "pdb spans zonal deployments",
			pol:      basePolicy,
			docs:     []string{deployment, pdb},
			wantWarn: "PDB spans all zonal Deployments",
		},
		{
			name:     "pdb maxUnavailable zero",
			pol:      basePolicy,
			docs:     []string{deployment, replaceOnce(t, pdb, "minAvailable: 2", "maxUnavailable: 0")},
			wantWarn: "blocks all evictions",
		},
		{
			name:    "generated name collides with existing resource",
			pol:     basePolicy,
			docs:    []string{deployment, existingZonal},
			wantErr: "collides with existing",
		},
		{
			name:    "reserved pod label",
			pol:     basePolicy,
			docs:    []string{replaceOnce(t, deployment, "        app: payments\n    spec:", "        app: payments\n        zonal-transformer.io/zone: eu-west-1a\n    spec:")},
			wantErr: "reserved label",
		},
		{
			name:     "single replica warning",
			pol:      basePolicy,
			docs:     []string{replaceOnce(t, deployment, "replicas: 3", "replicas: 1")},
			wantWarn: "single replica",
		},
		{
			name:     "missing readiness probe",
			pol:      basePolicy,
			docs:     []string{replaceOnce(t, deployment, "          readinessProbe:\n            httpGet:\n              path: /ready\n              port: 8080\n", "")},
			wantWarn: "no readinessProbe",
		},
		{
			name:  "disabled policy reports nothing",
			pol:   replaceOnce(t, basePolicy, "enabled: true", "enabled: false"),
			docs:  []string{deployment, deployment},
			clean: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := runValidation(t, tt.pol, tt.docs...)
			if tt.clean {
				if len(rep.Findings) != 0 {
					t.Fatalf("unexpected findings:\n%s", rep)
				}
				return
			}
			if tt.wantErr != "" {
				assertFinding(t, rep, SeverityError, tt.wantErr)
			} else if rep.HasErrors() {
				t.Fatalf("unexpected errors:\n%s", rep)
			}
			if tt.wantWarn != "" {
				assertFinding(t, rep, SeverityWarning, tt.wantWarn)
			}
		})
	}
}
