package manifests

import (
	"strings"
	"testing"
)

func TestDecodeStreamIdentity(t *testing.T) {
	in := []byte(`apiVersion: apps/v1
kind: Deployment
metadata:
  name: payments
  namespace: payments
---
apiVersion: v1
kind: Namespace
metadata:
  name: payments
`)

	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(resources) != 2 {
		t.Fatalf("got %d resources, want 2", len(resources))
	}

	dep := resources[0]
	if dep.Group() != "apps" || dep.Version() != "v1" || dep.Kind() != "Deployment" {
		t.Fatalf("unexpected GVK: %s", dep.GVK())
	}
	if dep.Name() != "payments" || dep.Namespace() != "payments" {
		t.Fatalf("unexpected identity: name=%q namespace=%q", dep.Name(), dep.Namespace())
	}
	if got, want := dep.ID(), "apps/v1 Deployment payments/payments"; got != want {
		t.Fatalf("ID() = %q, want %q", got, want)
	}

	ns := resources[1]
	if ns.Group() != "" || ns.Version() != "v1" {
		t.Fatalf("unexpected core group: group=%q version=%q", ns.Group(), ns.Version())
	}
	if ns.Namespace() != "" {
		t.Fatalf("cluster-scoped resource has namespace %q", ns.Namespace())
	}
	if got, want := ns.ID(), "v1 Namespace payments"; got != want {
		t.Fatalf("ID() = %q, want %q", got, want)
	}
}

func TestDecodeStreamRejectsInvalidObjects(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		{
			name:    "scalar document",
			in:      "hello\n",
			wantErr: "expected a Kubernetes object",
		},
		{
			name:    "sequence document",
			in:      "- a\n- b\n",
			wantErr: "expected a Kubernetes object",
		},
		{
			name:    "missing apiVersion",
			in:      "kind: ConfigMap\nmetadata:\n  name: x\n",
			wantErr: "missing apiVersion",
		},
		{
			name:    "missing kind",
			in:      "apiVersion: v1\nmetadata:\n  name: x\n",
			wantErr: "missing kind",
		},
		{
			name:    "missing metadata",
			in:      "apiVersion: v1\nkind: ConfigMap\n",
			wantErr: "missing metadata",
		},
		{
			name:    "missing name",
			in:      "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  namespace: x\n",
			wantErr: "missing metadata.name",
		},
		{
			name:    "generateName only",
			in:      "apiVersion: v1\nkind: Pod\nmetadata:\n  generateName: x-\n",
			wantErr: "generateName",
		},
		{
			name:    "list kind",
			in:      "apiVersion: v1\nkind: List\nitems: []\n",
			wantErr: "is a list",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeStream([]byte(tt.in))
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestDecodeStreamDropsEmptyDocuments(t *testing.T) {
	in := []byte("---\n---\n{}\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n---\n")
	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(resources) != 1 {
		t.Fatalf("got %d resources, want 1", len(resources))
	}
}

func TestDecodeStreamEmptyInput(t *testing.T) {
	resources, err := DecodeStream(nil)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	if len(resources) != 0 {
		t.Fatalf("got %d resources, want 0", len(resources))
	}
	out, err := EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("got output %q, want empty", out)
	}
}

func TestCloneIsIndependent(t *testing.T) {
	resources, err := DecodeStream([]byte("apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: original\n"))
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	original := resources[0]
	clone := original.Clone()

	name := mappingValue(clone.Metadata(), "name")
	if name == nil {
		t.Fatal("clone has no metadata.name")
	}
	name.Value = "changed"

	if got := original.Name(); got != "original" {
		t.Fatalf("mutating the clone changed the original: name = %q", got)
	}
	if got := clone.Name(); got != "changed" {
		t.Fatalf("clone name = %q, want changed", got)
	}
}

func TestIDsPreservesOrder(t *testing.T) {
	in := []byte(`apiVersion: v1
kind: Service
metadata:
  name: b
  namespace: ns
---
apiVersion: v1
kind: Service
metadata:
  name: a
  namespace: ns
`)
	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	got := IDs(resources)
	want := []string{"v1 Service ns/b", "v1 Service ns/a"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("IDs[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
