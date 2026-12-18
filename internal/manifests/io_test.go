package manifests

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestGoldenRoundTrip(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "input", "multi.yaml"))
	if err != nil {
		t.Fatalf("read input: %v", err)
	}

	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	got, err := EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}

	goldenPath := filepath.Join("testdata", "golden", "multi.yaml")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("create golden dir: %v", err)
		}
		if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden (run UPDATE_GOLDEN=1 go test ./internal/manifests): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("output differs from golden\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestEncodeIsDeterministic(t *testing.T) {
	in, err := os.ReadFile(filepath.Join("testdata", "input", "multi.yaml"))
	if err != nil {
		t.Fatalf("read input: %v", err)
	}
	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	first, err := EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	second, err := EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("encoding the same resources twice produced different output")
	}

	roundTripped, err := DecodeStream(first)
	if err != nil {
		t.Fatalf("DecodeStream(encoded): %v", err)
	}
	if got, want := IDs(roundTripped), IDs(resources); !equalStrings(got, want) {
		t.Fatalf("round-trip changed resource identities: got %v, want %v", got, want)
	}
}

func TestRoundTripPreservesUnknownFieldsAndComments(t *testing.T) {
	in := []byte(`# vendor comment
apiVersion: example.com/v1alpha1
kind: Widget
metadata:
  name: w
spec:
  unknownField:
    nested: [1, 2, 3]
  block: |
    line one
    ---
    line three
`)
	resources, err := DecodeStream(in)
	if err != nil {
		t.Fatalf("DecodeStream: %v", err)
	}
	out, err := EncodeStream(resources)
	if err != nil {
		t.Fatalf("EncodeStream: %v", err)
	}
	for _, want := range []string{"# vendor comment", "unknownField", "nested:", "line three"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Fatalf("output lost %q:\n%s", want, out)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
