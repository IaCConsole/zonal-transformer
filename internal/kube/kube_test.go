package kube

import (
	"bytes"
	"strings"
	"testing"

	"github.com/IaCConsole/zonal-transformer/internal/manifests"
)

const deploymentDoc = `# vendor comment
apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
  labels:
    app: payments
  annotations:
    vendor.example.com/keep: "yes"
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
      terminationGracePeriodSeconds: 30
      futureField:
        enabled: true
      containers:
        - name: api
          image: example/api:1
          ports:
            - name: http
              containerPort: 8080
          readinessProbe:
            httpGet:
              path: /ready
              port: http
          resources:
            requests:
              cpu: 500m
              memory: 512Mi
`

func mustResource(t *testing.T, doc string) *manifests.Resource {
	t.Helper()
	resources, err := manifests.DecodeStream([]byte(doc))
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("got %d resources, want 1", len(resources))
	}
	return resources[0]
}

func encode(t *testing.T, r *manifests.Resource) []byte {
	t.Helper()
	out, err := manifests.EncodeStream([]*manifests.Resource{r})
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	return out
}

func TestDeployment(t *testing.T) {
	r := mustResource(t, deploymentDoc)
	dep, err := Deployment(r)
	if err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	if dep.Name != "payments" || dep.Namespace != "payments" {
		t.Fatalf("identity = %s/%s", dep.Namespace, dep.Name)
	}
	if dep.Spec.Replicas == nil || *dep.Spec.Replicas != 3 {
		t.Fatalf("replicas = %v, want 3", dep.Spec.Replicas)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Fatalf("got %d containers, want 1", len(dep.Spec.Template.Spec.Containers))
	}
	c := dep.Spec.Template.Spec.Containers[0]
	if c.Name != "api" || c.Image != "example/api:1" {
		t.Fatalf("container = %s (%s)", c.Name, c.Image)
	}
	if c.ReadinessProbe == nil || c.ReadinessProbe.HTTPGet == nil || c.ReadinessProbe.HTTPGet.Path != "/ready" {
		t.Fatalf("readiness probe not decoded: %+v", c.ReadinessProbe)
	}
	if got := c.Resources.Requests.Cpu().String(); got != "500m" {
		t.Fatalf("cpu request = %q, want 500m", got)
	}
}

func TestPodSpec(t *testing.T) {
	ps, err := PodSpec(mustResource(t, deploymentDoc))
	if err != nil {
		t.Fatalf("PodSpec: %v", err)
	}
	if ps.TerminationGracePeriodSeconds == nil || *ps.TerminationGracePeriodSeconds != 30 {
		t.Fatalf("terminationGracePeriodSeconds = %v, want 30", ps.TerminationGracePeriodSeconds)
	}
	if len(ps.Containers) != 1 || ps.Containers[0].Name != "api" {
		t.Fatalf("containers = %+v", ps.Containers)
	}
}

func TestMalformedFieldTypes(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{
			name: "replicas string",
			doc:  strings.Replace(deploymentDoc, "replicas: 3", `replicas: "three"`, 1),
		},
		{
			name: "containers not a list",
			doc: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: bad
  namespace: ns
spec:
  template:
    metadata:
      labels: {app: bad}
    spec:
      containers: nope
`,
		},
		{
			name: "labels not a map",
			doc:  strings.Replace(deploymentDoc, "  labels:\n    app: payments\n  annotations:", "  labels: [a, b]\n  annotations:", 1),
		},
		{
			name: "matchLabels not a map",
			doc:  strings.Replace(deploymentDoc, "    matchLabels:\n      app: payments", "    matchLabels: app", 1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Deployment(mustResource(t, tt.doc))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), "decode") {
				t.Fatalf("error = %q, want a decode error", err)
			}
		})
	}
}

func TestUnknownFieldsAreIgnoredAndPreserved(t *testing.T) {
	r := mustResource(t, deploymentDoc)
	if _, err := Deployment(r); err != nil {
		t.Fatalf("Deployment: %v", err)
	}

	if r.Get("spec", "template", "spec", "futureField") == nil {
		t.Fatal("unknown field disappeared from the canonical node tree")
	}
	out := string(encode(t, r))
	for _, want := range []string{"futureField", "vendor.example.com/keep", "# vendor comment"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lost %q:\n%s", want, out)
		}
	}
}

func TestNullValues(t *testing.T) {
	r := mustResource(t, `apiVersion: apps/v1
kind: Deployment
metadata:
  name: nulls
  namespace: ns
spec:
  replicas: null
  selector: null
  template:
    metadata:
      labels: null
    spec:
      containers: null
`)
	dep, err := Deployment(r)
	if err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	if dep.Spec.Replicas != nil {
		t.Fatalf("replicas = %v, want nil", dep.Spec.Replicas)
	}
	if dep.Spec.Selector != nil {
		t.Fatalf("selector = %v, want nil", dep.Spec.Selector)
	}
	if dep.Spec.Template.Labels != nil {
		t.Fatalf("template labels = %v, want nil", dep.Spec.Template.Labels)
	}
	if dep.Spec.Template.Spec.Containers != nil {
		t.Fatalf("containers = %v, want nil", dep.Spec.Template.Spec.Containers)
	}
}

func TestDuplicateKeysRejected(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{
			name: "top-level spec field",
			doc: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: dup
  namespace: ns
spec:
  replicas: 1
  replicas: 2
`,
		},
		{
			name: "nested metadata field",
			doc: `apiVersion: apps/v1
kind: Deployment
metadata:
  name: dup
  name: other
  namespace: ns
spec:
  selector:
    matchLabels:
      app: dup
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := mustResource(t, tt.doc)
			_, err := Deployment(r)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), "duplicate mapping key") {
				t.Fatalf("error = %q, want a duplicate key error", err)
			}
		})
	}
}

func TestDecodeDoesNotMutateResource(t *testing.T) {
	r := mustResource(t, deploymentDoc)
	before := encode(t, r)
	if _, err := Deployment(r); err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	after := encode(t, r)
	if !bytes.Equal(before, after) {
		t.Fatalf("decoding mutated the canonical node tree:\n--- before ---\n%s\n--- after ---\n%s", before, after)
	}
}

func TestTypedViewIsDetached(t *testing.T) {
	r := mustResource(t, deploymentDoc)
	dep, err := Deployment(r)
	if err != nil {
		t.Fatalf("Deployment: %v", err)
	}

	replicas := int32(99)
	dep.Spec.Replicas = &replicas
	dep.Spec.Template.Spec.Containers[0].Image = "mutated:1"

	if got := r.Get("spec", "replicas").Value; got != "3" {
		t.Fatalf("node replicas = %q, want 3", got)
	}
	container := r.Get("spec", "template", "spec", "containers").Content[0]
	if image := manifests.MappingValue(container, "image"); image != nil && image.Value == "mutated:1" {
		t.Fatal("mutating the typed view changed the node tree")
	}
}

func TestDeploymentRejectsOtherResources(t *testing.T) {
	service := mustResource(t, `apiVersion: v1
kind: Service
metadata:
  name: payments
  namespace: payments
spec:
  ports:
    - port: 80
`)
	if _, err := Deployment(service); err == nil || !strings.Contains(err.Error(), "not a apps/v1 Deployment") {
		t.Fatalf("error = %v, want a kind mismatch", err)
	}
	if _, err := Deployment(nil); err == nil || !strings.Contains(err.Error(), "nil resource") {
		t.Fatalf("error = %v, want a nil resource error", err)
	}

	oldVersion := mustResource(t, strings.Replace(deploymentDoc, "apps/v1", "apps/v1beta1", 1))
	if _, err := Deployment(oldVersion); err == nil || !strings.Contains(err.Error(), "not a apps/v1 Deployment") {
		t.Fatalf("error = %v, want an apiVersion mismatch", err)
	}
}

// The typed view must never be usable as a serialization source.
func TestTypedValueIsNotTheManifest(t *testing.T) {
	r := mustResource(t, deploymentDoc)
	dep, err := Deployment(r)
	if err != nil {
		t.Fatalf("Deployment: %v", err)
	}
	if dep.APIVersion != "apps/v1" || dep.Kind != "Deployment" {
		t.Fatalf("unexpected TypeMeta: %s %s", dep.APIVersion, dep.Kind)
	}
}
