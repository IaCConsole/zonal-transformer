package transform

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
	"github.com/IaCConsole/zonal-transformer/internal/naming"
	"github.com/IaCConsole/zonal-transformer/internal/policy"
)

const transformPolicy = `apiVersion: zonal-transformer.io/v1alpha1
kind: ZonalPolicy
metadata:
  name: payments
spec:
  enabled: true
  strategy: PerZone
  zones: [eu-west-1a, eu-west-1b, eu-west-1c]
  targets:
    - kind: Deployment
      namespace: payments
      name: payments
  replicas:
    mode: perZone
    minPerZone: 3
    maxPerZone: 12
`

const srcDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
  labels:
    app: payments
spec:
  replicas: 6
  selector:
    matchLabels:
      app: payments
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxUnavailable: 2
      maxSurge: 2
  template:
    metadata:
      labels:
        app: payments
    spec:
      topologySpreadConstraints:
        - maxSkew: 1
          topologyKey: topology.kubernetes.io/zone
          whenUnsatisfiable: DoNotSchedule
          minDomains: 3
          labelSelector:
            matchLabels:
              app: payments
      containers:
        - name: api
          image: example/api:1
          readinessProbe:
            httpGet:
              path: /ready
              port: 8080
`

const srcService = `apiVersion: v1
kind: Service
metadata:
  name: payments
  namespace: payments
spec:
  selector:
    app: payments
  ports:
    - port: 80
`

const srcHPA = `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: payments
  namespace: payments
spec:
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: payments
  minReplicas: 6
  maxReplicas: 18
`

func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("fixture does not contain %q", old)
	}
	return strings.Replace(s, old, new, 1)
}

func parsePolicy(t *testing.T, pol string) *policy.Policy {
	t.Helper()
	p, err := policy.Parse([]byte(pol))
	if err != nil {
		t.Fatalf("parse policy: %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate policy: %v", err)
	}
	return p
}

func decode(t *testing.T, docs ...string) []*manifests.Resource {
	t.Helper()
	resources, err := manifests.DecodeStream([]byte(strings.Join(docs, "\n---\n")))
	if err != nil {
		t.Fatalf("decode manifests: %v", err)
	}
	return resources
}

func run(t *testing.T, pol string, docs ...string) Result {
	t.Helper()
	res, err := Transform(decode(t, docs...), parsePolicy(t, pol))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	return res
}

func runErr(t *testing.T, pol string, docs ...string) error {
	t.Helper()
	_, err := Transform(decode(t, docs...), parsePolicy(t, pol))
	if err == nil {
		t.Fatal("expected an error")
	}
	return err
}

func policyZonal(t *testing.T) string {
	return replaceOnce(t, transformPolicy, "  replicas:", "  availability:\n    migrationMode: zonal\n  replicas:")
}

func findByName(t *testing.T, resources []*manifests.Resource, name string) *manifests.Resource {
	t.Helper()
	for _, r := range resources {
		if r.Name() == name {
			return r
		}
	}
	t.Fatalf("resource %q not found", name)
	return nil
}

func findByKindName(t *testing.T, resources []*manifests.Resource, kind, name string) *manifests.Resource {
	t.Helper()
	for _, r := range resources {
		if r.Kind() == kind && r.Name() == name {
			return r
		}
	}
	t.Fatalf("%s %q not found", kind, name)
	return nil
}

func encodeResource(t *testing.T, r *manifests.Resource) string {
	t.Helper()
	out, err := manifests.EncodeStream([]*manifests.Resource{r})
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	return string(out)
}

func encodeResources(t *testing.T, resources []*manifests.Resource) string {
	t.Helper()
	out, err := manifests.EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	return string(out)
}

func TestPerZoneSplit(t *testing.T) {
	res := run(t, policyZonal(t), srcDeployment, srcService)
	if len(res.Resources) != 4 {
		t.Fatalf("got %d resources, want 4 (3 zonal Deployments + Service)", len(res.Resources))
	}

	serviceSel := manifests.StringMap(findByName(t, res.Resources, "payments").Get("spec", "selector"))
	if len(serviceSel) == 0 {
		t.Fatal("service selector missing")
	}

	for _, zone := range []string{"eu-west-1a", "eu-west-1b", "eu-west-1c"} {
		name := "payments-" + zone
		child := findByName(t, res.Resources, name)

		if got := manifests.StringMap(child.Get("metadata", "labels"))[naming.LabelZone]; got != zone {
			t.Fatalf("%s: zone label = %q", name, got)
		}
		if got := manifests.StringMap(child.Get("metadata", "labels"))[naming.LabelManagedBy]; got != naming.ManagedByValue {
			t.Fatalf("%s: managed-by label = %q", name, got)
		}

		sel := manifests.StringMap(child.Get("spec", "selector", "matchLabels"))
		if sel["app"] != "payments" || sel[naming.LabelZone] != zone {
			t.Fatalf("%s: selector = %v", name, sel)
		}
		podLabels := manifests.StringMap(child.Get("spec", "template", "metadata", "labels"))
		if podLabels[naming.LabelZone] != zone || podLabels["app"] != "payments" {
			t.Fatalf("%s: pod labels = %v", name, podLabels)
		}
		for k, v := range serviceSel {
			if podLabels[k] != v {
				t.Fatalf("%s: service selector %s=%s not satisfied by pod labels %v", name, k, v, podLabels)
			}
		}

		terms := child.Get("spec", "template", "spec", "affinity", "nodeAffinity",
			"requiredDuringSchedulingIgnoredDuringExecution", "nodeSelectorTerms")
		if terms == nil || terms.Kind != yaml.SequenceNode {
			t.Fatalf("%s: nodeSelectorTerms missing", name)
		}
		for _, term := range terms.Content {
			exprs := manifests.MappingValue(term, "matchExpressions")
			found := false
			for _, e := range exprs.Content {
				if nodeString(e, "key") == policy.ZoneTopologyKey && nodeString(e, "operator") == "In" {
					values := manifests.MappingValue(e, "values")
					if values != nil && len(values.Content) == 1 && values.Content[0].Value == zone {
						found = true
					}
				}
			}
			if !found {
				t.Fatalf("%s: term does not require zone %s", name, zone)
			}
		}

		tss := child.Get("spec", "template", "spec", "topologySpreadConstraints")
		if tss == nil {
			t.Fatalf("%s: topologySpreadConstraints missing", name)
		}
		hostname := 0
		for _, c := range tss.Content {
			switch nodeString(c, "topologyKey") {
			case policy.ZoneTopologyKey:
				t.Fatalf("%s: zone spread constraint was not removed", name)
			case "topology.kubernetes.io/hostname":
				hostname++
				if got := nodeString(c, "whenUnsatisfiable"); got != "ScheduleAnyway" {
					t.Fatalf("%s: hostname spread whenUnsatisfiable = %q", name, got)
				}
			}
		}
		if hostname != 1 {
			t.Fatalf("%s: got %d hostname spread constraints, want 1", name, hostname)
		}

		if got := child.Get("spec", "strategy", "rollingUpdate", "maxUnavailable").Value; got != "0" {
			t.Fatalf("%s: maxUnavailable = %q, want 0", name, got)
		}
		if got := child.Get("spec", "strategy", "rollingUpdate", "maxSurge").Value; got != "1" {
			t.Fatalf("%s: maxSurge = %q, want 1", name, got)
		}
		if got := child.Get("spec", "replicas").Value; got != "3" {
			t.Fatalf("%s: replicas = %q, want 3", name, got)
		}
	}
}

func TestCoexistKeepsSource(t *testing.T) {
	res := run(t, transformPolicy, srcDeployment, srcService)
	if len(res.Resources) != 5 {
		t.Fatalf("got %d resources, want 5 (source + 3 zonal + Service)", len(res.Resources))
	}
	if got := res.Resources[0].Name(); got != "payments" {
		t.Fatalf("first resource = %q, want source payments", got)
	}
	if got := res.Resources[4].Kind(); got != "Service" {
		t.Fatalf("last resource = %q, want Service", got)
	}
}

func TestPreservesExistingAffinity(t *testing.T) {
	src := replaceOnce(t, srcDeployment, "      containers:", `      affinity:
        nodeAffinity:
          requiredDuringSchedulingIgnoredDuringExecution:
            nodeSelectorTerms:
              - matchExpressions:
                  - key: kubernetes.io/os
                    operator: In
                    values: [linux]
      containers:`)
	res := run(t, transformPolicy, src)
	child := findByName(t, res.Resources, "payments-eu-west-1a")

	terms := child.Get("spec", "template", "spec", "affinity", "nodeAffinity",
		"requiredDuringSchedulingIgnoredDuringExecution", "nodeSelectorTerms")
	term := terms.Content[0]
	var hasOS, hasZone bool
	for _, e := range manifests.MappingValue(term, "matchExpressions").Content {
		switch nodeString(e, "key") {
		case "kubernetes.io/os":
			hasOS = true
		case policy.ZoneTopologyKey:
			hasZone = true
		}
	}
	if !hasOS || !hasZone {
		t.Fatalf("expected both os and zone expressions, got os=%v zone=%v", hasOS, hasZone)
	}
}

func TestUpdatesExistingHostnameSpread(t *testing.T) {
	src := replaceOnce(t, srcDeployment, `        - maxSkew: 1
          topologyKey: topology.kubernetes.io/zone
          whenUnsatisfiable: DoNotSchedule
          minDomains: 3
          labelSelector:
            matchLabels:
              app: payments`, `        - maxSkew: 2
          topologyKey: topology.kubernetes.io/hostname
          whenUnsatisfiable: DoNotSchedule
          labelSelector:
            matchLabels:
              app: payments`)
	res := run(t, transformPolicy, src)
	child := findByName(t, res.Resources, "payments-eu-west-1a")

	var count int
	for _, c := range child.Get("spec", "template", "spec", "topologySpreadConstraints").Content {
		if nodeString(c, "topologyKey") != "topology.kubernetes.io/hostname" {
			continue
		}
		count++
		if got := nodeString(c, "maxSkew"); got != "1" {
			t.Fatalf("maxSkew = %q, want 1", got)
		}
		if got := nodeString(c, "whenUnsatisfiable"); got != "ScheduleAnyway" {
			t.Fatalf("whenUnsatisfiable = %q, want ScheduleAnyway", got)
		}
	}
	if count != 1 {
		t.Fatalf("got %d hostname constraints, want 1", count)
	}
}

func TestRolloutOverrides(t *testing.T) {
	pol := replaceOnce(t, transformPolicy, "  replicas:",
		"  availability:\n    rollout:\n      maxUnavailable: 1\n      maxSurge: 2\n      minReadySeconds: 10\n  replicas:")
	res := run(t, pol, srcDeployment)
	child := findByName(t, res.Resources, "payments-eu-west-1a")

	if got := child.Get("spec", "strategy", "rollingUpdate", "maxUnavailable").Value; got != "1" {
		t.Fatalf("maxUnavailable = %q, want 1", got)
	}
	if got := child.Get("spec", "strategy", "rollingUpdate", "maxSurge").Value; got != "2" {
		t.Fatalf("maxSurge = %q, want 2", got)
	}
	if got := child.Get("spec", "minReadySeconds").Value; got != "10" {
		t.Fatalf("minReadySeconds = %q, want 10", got)
	}
}

func TestRecreateStrategyRejected(t *testing.T) {
	src := replaceOnce(t, srcDeployment, "type: RollingUpdate", "type: Recreate")
	err := runErr(t, transformPolicy, src)
	if !strings.Contains(err.Error(), "Recreate") {
		t.Fatalf("error = %q, want it to mention Recreate", err)
	}
}

func TestHPAZonalFanOut(t *testing.T) {
	res := run(t, policyZonal(t), srcDeployment, srcHPA)
	if len(res.Resources) != 6 {
		t.Fatalf("got %d resources, want 6 (3 Deployments + 3 HPAs)", len(res.Resources))
	}
	for _, zone := range []string{"eu-west-1a", "eu-west-1b", "eu-west-1c"} {
		name := "payments-" + zone
		findByKindName(t, res.Resources, "Deployment", name)
		hpa := findByKindName(t, res.Resources, "HorizontalPodAutoscaler", name)

		if got := hpa.Get("spec", "scaleTargetRef", "name").Value; got != name {
			t.Fatalf("%s: scaleTargetRef.name = %q", name, got)
		}
		if got := hpa.Get("spec", "scaleTargetRef", "kind").Value; got != "Deployment" {
			t.Fatalf("%s: scaleTargetRef.kind = %q", name, got)
		}
		if got := hpa.Get("spec", "minReplicas").Value; got != "3" {
			t.Fatalf("%s: minReplicas = %q, want 3", name, got)
		}
		if got := hpa.Get("spec", "maxReplicas").Value; got != "12" {
			t.Fatalf("%s: maxReplicas = %q, want 12", name, got)
		}
	}
	for _, r := range res.Resources {
		if r.Kind() == "HorizontalPodAutoscaler" && r.Name() == "payments" {
			t.Fatal("source HPA was retained in zonal mode")
		}
	}
}

func TestHPACoexistKeepsSourceAndNotes(t *testing.T) {
	res := run(t, transformPolicy, srcDeployment, srcHPA)
	if len(res.Resources) != 8 {
		t.Fatalf("got %d resources, want 8 (source + 3 zonal Deployments + source HPA + 3 zonal HPAs)", len(res.Resources))
	}
	findByKindName(t, res.Resources, "HorizontalPodAutoscaler", "payments")
	findByKindName(t, res.Resources, "HorizontalPodAutoscaler", "payments-eu-west-1a")

	var capacity, argo bool
	for _, n := range res.Notes {
		if strings.Contains(n, "coexist source declares 6-18 replicas") &&
			strings.Contains(n, "zonal aggregate declares 9-36") &&
			strings.Contains(n, "combined 15-54") {
			capacity = true
		}
		if strings.Contains(n, "ignoreDifferences") && strings.Contains(n, "RespectIgnoreDifferences=true") {
			argo = true
		}
	}
	if !capacity {
		t.Fatalf("expected a coexistence capacity note, got %v", res.Notes)
	}
	if !argo {
		t.Fatalf("expected an Argo CD replica ownership note, got %v", res.Notes)
	}

	child := findByKindName(t, res.Resources, "Deployment", "payments-eu-west-1a")
	if got := child.Get("spec", "replicas").Value; got != "3" {
		t.Fatalf("child replicas = %q, want 3", got)
	}
}

func TestHPAFanOutPreservesFields(t *testing.T) {
	src := replaceOnce(t, srcHPA, "  minReplicas: 6", `  futureField: true
  metrics:
    - type: Resource
      resource:
        name: memory
        target:
          type: Utilization
          averageUtilization: 70
  behavior:
    scaleDown:
      stabilizationWindowSeconds: 300
  minReplicas: 6`)
	src = "# vendor hpa comment\n" + src

	res := run(t, transformPolicy, srcDeployment, src)
	hpa := findByKindName(t, res.Resources, "HorizontalPodAutoscaler", "payments-eu-west-1a")
	out := encodeResource(t, hpa)
	for _, want := range []string{"# vendor hpa comment", "futureField", "name: memory", "averageUtilization: 70", "stabilizationWindowSeconds: 300"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lost %q:\n%s", want, out)
		}
	}
}

func TestSplitGlobalReplicas(t *testing.T) {
	pol := replaceOnce(t, transformPolicy,
		"mode: perZone\n    minPerZone: 3\n    maxPerZone: 12",
		"mode: splitGlobal\n    globalMin: 10\n    globalMax: 37")
	res := run(t, pol, srcDeployment, srcHPA)

	hpa := findByKindName(t, res.Resources, "HorizontalPodAutoscaler", "payments-eu-west-1a")
	if got := hpa.Get("spec", "minReplicas").Value; got != "4" {
		t.Fatalf("minReplicas = %q, want 4 (ceil(10/3))", got)
	}
	if got := hpa.Get("spec", "maxReplicas").Value; got != "12" {
		t.Fatalf("maxReplicas = %q, want 12 (floor(37/3))", got)
	}
	dep := findByKindName(t, res.Resources, "Deployment", "payments-eu-west-1a")
	if got := dep.Get("spec", "replicas").Value; got != "4" {
		t.Fatalf("Deployment replicas = %q, want 4", got)
	}
}

func TestReservedSelectorExpressionRejected(t *testing.T) {
	src := replaceOnce(t, srcDeployment, `  selector:
    matchLabels:
      app: payments`, `  selector:
    matchLabels:
      app: payments
    matchExpressions:
      - key: zonal-transformer.io/zone
        operator: Exists`)
	err := runErr(t, transformPolicy, src)
	if !strings.Contains(err.Error(), "reserved label") {
		t.Fatalf("error = %q, want reserved label message", err)
	}
}

func TestUnrelatedResourcesPassThrough(t *testing.T) {
	configMap := `apiVersion: v1
kind: ConfigMap
metadata:
  name: settings
  namespace: payments
data:
  a: b
`
	statefulSet := `apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: db
  namespace: payments
spec:
  serviceName: db
  selector:
    matchLabels:
      app: db
  template:
    metadata:
      labels:
        app: db
    spec:
      containers:
        - name: db
          image: example/db:1
`
	res := run(t, policyZonal(t), configMap, srcDeployment, statefulSet)
	ids := manifests.IDs(res.Resources)
	wantPrefix := []string{"v1 ConfigMap payments/settings", "apps/v1 Deployment payments/payments-"}
	if !strings.HasPrefix(ids[0], wantPrefix[0]) {
		t.Fatalf("first resource = %q", ids[0])
	}
	if !strings.HasPrefix(ids[1], wantPrefix[1]) {
		t.Fatalf("second resource = %q", ids[1])
	}
	last := ids[len(ids)-1]
	if last != "apps/v1 StatefulSet payments/db" {
		t.Fatalf("last resource = %q, want the StatefulSet", last)
	}
}

func TestTransformIsDeterministic(t *testing.T) {
	p := parsePolicy(t, transformPolicy)
	docs := []string{srcDeployment, srcService, srcHPA}
	first, err := Transform(decode(t, docs...), p)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	second, err := Transform(decode(t, docs...), p)
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	a, err := manifests.EncodeStream(first.Resources)
	if err != nil {
		t.Fatalf("encode first: %v", err)
	}
	b, err := manifests.EncodeStream(second.Resources)
	if err != nil {
		t.Fatalf("encode second: %v", err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("transform is not deterministic:\n%s\n---\n%s", a, b)
	}
}

func TestTransformIsIdempotent(t *testing.T) {
	for name, pol := range map[string]string{
		"coexist": transformPolicy,
		"zonal":   policyZonal(t),
	} {
		t.Run(name, func(t *testing.T) {
			first := run(t, pol, srcDeployment, srcService, srcHPA)
			firstOut := encodeResources(t, first.Resources)

			second, err := Transform(decode(t, firstOut), parsePolicy(t, pol))
			if err != nil {
				t.Fatalf("second Transform: %v", err)
			}
			secondOut := encodeResources(t, second.Resources)
			if firstOut != secondOut {
				t.Fatalf("second run changed the stream\n--- first ---\n%s\n--- second ---\n%s", firstOut, secondOut)
			}
		})
	}
}

func TestZonalRerunWithoutSourceSucceeds(t *testing.T) {
	first := run(t, policyZonal(t), srcDeployment)
	ids := manifests.IDs(first.Resources)
	if len(ids) != 3 {
		t.Fatalf("got %d resources, want 3 zonal Deployments", len(ids))
	}
	second, err := Transform(decode(t, encodeResources(t, first.Resources)), parsePolicy(t, policyZonal(t)))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	if got := manifests.IDs(second.Resources); strings.Join(got, ",") != strings.Join(ids, ",") {
		t.Fatalf("resources changed: %v -> %v", ids, got)
	}
}

func TestPartialZonalOutputFailsClosed(t *testing.T) {
	first := run(t, policyZonal(t), srcDeployment)
	partial := first.Resources[:2]
	err := func() error {
		_, err := Transform(decode(t, encodeResources(t, partial)), parsePolicy(t, policyZonal(t)))
		return err
	}()
	if err == nil {
		t.Fatal("expected an error for a partially transformed stream")
	}
	if !strings.Contains(err.Error(), "target not found") {
		t.Fatalf("error = %q, want target not found", err)
	}
}

func TestUnmanagedGeneratedNameStillFails(t *testing.T) {
	existing := `apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments-eu-west-1a
  namespace: payments
spec:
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
          image: example/other:1
`
	err := runErr(t, transformPolicy, srcDeployment, existing)
	if !strings.Contains(err.Error(), "collides with existing") {
		t.Fatalf("error = %q, want a collision", err)
	}
}

func TestGoldenTransform(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "input.yaml"))
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	pol, err := os.ReadFile(filepath.Join("testdata", "policy.yaml"))
	if err != nil {
		t.Fatalf("read policy: %v", err)
	}

	resources, err := manifests.DecodeStream(in)
	if err != nil {
		t.Fatalf("decode input: %v", err)
	}
	res, err := Transform(resources, parsePolicy(t, string(pol)))
	if err != nil {
		t.Fatalf("Transform: %v", err)
	}
	got, err := manifests.EncodeStream(res.Resources)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	goldenPath := filepath.Join("testdata", "golden.yaml")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden (run UPDATE_GOLDEN=1 go test ./internal/transform): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("output differs from golden\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
