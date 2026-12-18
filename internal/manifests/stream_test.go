package manifests

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func decodeAll(t *testing.T, in []byte) []*yaml.Node {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(in))
	var docs []*yaml.Node
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if err == io.EOF {
			return docs
		}
		if err != nil {
			t.Fatalf("decode output: %v", err)
		}
		docs = append(docs, &doc)
	}
}

func TestNormalizeStreamDropsEmptyDocuments(t *testing.T) {
	in := []byte(`---
apiVersion: v1
kind: ConfigMap
metadata:
  name: first
---
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: second
`)
	out, err := NormalizeStream(in)
	if err != nil {
		t.Fatalf("NormalizeStream: %v", err)
	}
	docs := decodeAll(t, out)
	if len(docs) != 2 {
		t.Fatalf("got %d documents, want 2:\n%s", len(docs), out)
	}
	if !strings.Contains(string(out), "first") || !strings.Contains(string(out), "second") {
		t.Fatalf("output lost document content:\n%s", out)
	}
}

func TestNormalizeStreamKeepsSeparatorInsideBlockScalar(t *testing.T) {
	in := []byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: script
data:
  script: |
    echo before
    ---
    echo after
`)
	out, err := NormalizeStream(in)
	if err != nil {
		t.Fatalf("NormalizeStream: %v", err)
	}
	docs := decodeAll(t, out)
	if len(docs) != 1 {
		t.Fatalf("got %d documents, want 1:\n%s", len(docs), out)
	}
	if !strings.Contains(string(out), "echo after") {
		t.Fatalf("block scalar content was truncated:\n%s", out)
	}
}

func TestNormalizeStreamIsDeterministic(t *testing.T) {
	in := []byte(`apiVersion: v1
kind: Service
metadata:
  name: payments
spec:
  selector:
    app: payments
  ports:
    - name: http
      port: 80
`)
	first, err := NormalizeStream(in)
	if err != nil {
		t.Fatalf("NormalizeStream: %v", err)
	}
	second, err := NormalizeStream(in)
	if err != nil {
		t.Fatalf("NormalizeStream: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("output is not deterministic:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
}

func TestNormalizeStreamInvalidYAML(t *testing.T) {
	if _, err := NormalizeStream([]byte("apiVersion: v1\nkind: [unclosed\n")); err == nil {
		t.Fatal("expected an error for invalid YAML")
	}
}

func TestNormalizeStreamPreservesComments(t *testing.T) {
	in := []byte(`# head comment
apiVersion: v1
kind: Namespace
metadata:
  name: payments # inline comment
`)
	out, err := NormalizeStream(in)
	if err != nil {
		t.Fatalf("NormalizeStream: %v", err)
	}
	for _, want := range []string{"# head comment", "# inline comment"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("comment %q lost:\n%s", want, out)
		}
	}
}
