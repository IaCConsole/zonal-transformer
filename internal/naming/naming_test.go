package naming

import (
	"strings"
	"testing"
)

func TestZonalName(t *testing.T) {
	tests := []struct {
		base, zone, want string
	}{
		{base: "payments", zone: "eu-west-1a", want: "payments-eu-west-1a"},
		{base: "payments", zone: "us-east-1a", want: "payments-us-east-1a"},
		{base: "payments", zone: "EU West 1a", want: "payments-eu-west-1a"},
		{base: "payments", zone: "", want: "payments-zone"},
	}
	for _, tt := range tests {
		if got := ZonalName(tt.base, tt.zone); got != tt.want {
			t.Fatalf("ZonalName(%q, %q) = %q, want %q", tt.base, tt.zone, got, tt.want)
		}
	}
}

func TestZonalNameIsBoundedAndDeterministic(t *testing.T) {
	base := strings.Repeat("a", 60)
	zone := "eu-west-1a"
	first := ZonalName(base, zone)
	second := ZonalName(base, zone)
	if first != second {
		t.Fatalf("not deterministic: %q != %q", first, second)
	}
	if len(first) > MaxNameLength {
		t.Fatalf("name length %d exceeds %d: %q", len(first), MaxNameLength, first)
	}
	if strings.HasSuffix(first, "-") {
		t.Fatalf("name ends with a dash: %q", first)
	}
	if other := ZonalName(base, "eu-west-1b"); other == first {
		t.Fatalf("different zones produced the same truncated name %q", first)
	}
}

func TestLabelValue(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{in: "eu-west-1a", want: "eu-west-1a"},
		{in: "payments", want: "payments"},
		{in: "bad value!", want: "bad-value"},
		{in: "", want: "unknown"},
	}
	for _, tt := range tests {
		if got := LabelValue(tt.in); got != tt.want {
			t.Fatalf("LabelValue(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	long := strings.Repeat("x", 100)
	first := LabelValue(long)
	second := LabelValue(long)
	if len(first) > MaxLabelValueLength {
		t.Fatalf("label value length %d exceeds %d", len(first), MaxLabelValueLength)
	}
	if first != second {
		t.Fatalf("LabelValue is not deterministic: %q != %q", first, second)
	}
}
