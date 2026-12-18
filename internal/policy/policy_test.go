package policy

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

const validPolicy = `apiVersion: zonal-transformer.io/v1alpha1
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
  availability:
    migrationMode: coexist
    rollout:
      maxUnavailable: 0
      maxSurge: 1
  topology:
    key: topology.kubernetes.io/hostname
    maxSkew: 1
    whenUnsatisfiable: ScheduleAnyway
`

func TestParseValidPolicy(t *testing.T) {
	p, err := Parse([]byte(validPolicy))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if !p.Enabled() {
		t.Fatal("Enabled() = false, want true")
	}
	if got := p.MigrationMode(); got != MigrationCoexist {
		t.Fatalf("MigrationMode() = %q, want %q", got, MigrationCoexist)
	}
	if got := p.Spec.Zones[1]; got != "eu-west-1b" {
		t.Fatalf("zones[1] = %q", got)
	}
	if got := p.Spec.Availability.Rollout.MaxUnavailable.String(); got != "0" {
		t.Fatalf("maxUnavailable = %q, want 0", got)
	}
}

func TestParseAppliesDefaults(t *testing.T) {
	p, err := Parse([]byte(`apiVersion: zonal-transformer.io/v1alpha1
kind: ZonalPolicy
metadata:
  name: minimal
spec:
  enabled: true
  strategy: PerZone
  zones: [a, b]
  targets:
    - kind: Deployment
      namespace: ns
      name: app
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if got := p.MigrationMode(); got != MigrationCoexist {
		t.Fatalf("MigrationMode() = %q, want %q", got, MigrationCoexist)
	}
	if got := p.Spec.Topology.Key; got != "topology.kubernetes.io/hostname" {
		t.Fatalf("topology.key = %q", got)
	}
	if got := *p.Spec.Topology.MaxSkew; got != 1 {
		t.Fatalf("topology.maxSkew = %d", got)
	}
	if got := p.Spec.Topology.WhenUnsatisfiable; got != "ScheduleAnyway" {
		t.Fatalf("topology.whenUnsatisfiable = %q", got)
	}
}

func TestDisabledPolicyStillValidatesStructure(t *testing.T) {
	p, err := Parse([]byte(strings.Replace(validPolicy, "enabled: true", "enabled: false", 1)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if p.Enabled() {
		t.Fatal("Enabled() = true, want false")
	}
}

func TestParseAndValidateErrors(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		{
			name:    "empty policy",
			in:      "",
			wantErr: "policy is empty",
		},
		{
			name:    "multiple documents",
			in:      validPolicy + "---\napiVersion: v1\nkind: ConfigMap\n",
			wantErr: "exactly one document",
		},
		{
			name:    "unknown field",
			in:      strings.Replace(validPolicy, "  strategy: PerZone", "  strategy: PerZone\n  mystery: true", 1),
			wantErr: "mystery",
		},
		{
			name:    "wrong apiVersion",
			in:      strings.Replace(validPolicy, "zonal-transformer.io/v1alpha1", "zonal-transformer.io/v2", 1),
			wantErr: "apiVersion must be",
		},
		{
			name:    "wrong kind",
			in:      strings.Replace(validPolicy, "kind: ZonalPolicy", "kind: Other", 1),
			wantErr: "kind must be",
		},
		{
			name:    "missing metadata name",
			in:      strings.Replace(validPolicy, "  name: payments\nspec:", "spec:", 1),
			wantErr: "metadata.name is required",
		},
		{
			name:    "missing enabled",
			in:      strings.Replace(validPolicy, "  enabled: true\n", "", 1),
			wantErr: "spec.enabled is required",
		},
		{
			name:    "global not implemented",
			in:      strings.Replace(validPolicy, "strategy: PerZone", "strategy: Global", 1),
			wantErr: `strategy "Global" is not implemented`,
		},
		{
			name:    "unknown strategy",
			in:      strings.Replace(validPolicy, "strategy: PerZone", "strategy: Weird", 1),
			wantErr: "spec.strategy must be",
		},
		{
			name: "single zone",
			in: strings.Replace(validPolicy, `  zones:
    - eu-west-1a
    - eu-west-1b
    - eu-west-1c`, "  zones: [eu-west-1a]", 1),
			wantErr: "at least 2 zones",
		},
		{
			name: "duplicate zone",
			in: strings.Replace(validPolicy, `  zones:
    - eu-west-1a
    - eu-west-1b
    - eu-west-1c`, "  zones: [eu-west-1a, eu-west-1a]", 1),
			wantErr: "is duplicated",
		},
		{
			name: "invalid zone label",
			in: strings.Replace(validPolicy, `  zones:
    - eu-west-1a
    - eu-west-1b
    - eu-west-1c`, "  zones: [eu-west-1a, 'bad zone!']", 1),
			wantErr: "not a valid label value",
		},
		{
			name:    "no targets",
			in:      strings.Replace(validPolicy, "  targets:\n    - kind: Deployment\n      namespace: payments\n      name: payments\n", "", 1),
			wantErr: "at least one target",
		},
		{
			name: "duplicate target",
			in: strings.Replace(validPolicy, "  targets:\n    - kind: Deployment\n      namespace: payments\n      name: payments\n",
				"  targets:\n    - kind: Deployment\n      namespace: payments\n      name: payments\n    - kind: Deployment\n      namespace: payments\n      name: payments\n", 1),
			wantErr: "duplicates",
		},
		{
			name:    "target missing namespace",
			in:      strings.Replace(validPolicy, "      namespace: payments\n", "", 1),
			wantErr: "targets[0].namespace is required",
		},
		{
			name:    "splitGlobal requires global fields",
			in:      strings.Replace(validPolicy, "mode: perZone", "mode: splitGlobal", 1),
			wantErr: "only valid with mode",
		},
		{
			name:    "perZone rejects global fields",
			in:      replaceOncePolicy(validPolicy, "maxPerZone: 12", "maxPerZone: 12\n    globalMin: 9"),
			wantErr: "only valid with mode",
		},
		{
			name: "splitGlobal max below zone count",
			in: replaceOncePolicy(replaceOncePolicy(
				validPolicy, "mode: perZone", "mode: splitGlobal"),
				"minPerZone: 3\n    maxPerZone: 12", "globalMin: 2\n    globalMax: 2"),
			wantErr: "must be >= the number of zones",
		},
		{
			name:    "min greater than max",
			in:      strings.Replace(validPolicy, "minPerZone: 3", "minPerZone: 13", 1),
			wantErr: "must be <= maxPerZone",
		},
		{
			name:    "negative min",
			in:      strings.Replace(validPolicy, "minPerZone: 3", "minPerZone: -1", 1),
			wantErr: "minPerZone must be >= 0",
		},
		{
			name:    "invalid migration mode",
			in:      strings.Replace(validPolicy, "migrationMode: coexist", "migrationMode: yolo", 1),
			wantErr: "availability.migrationMode",
		},
		{
			name:    "rollout makes no progress",
			in:      strings.Replace(validPolicy, "maxSurge: 1", "maxSurge: 0", 1),
			wantErr: "cannot both be 0",
		},
		{
			name:    "negative minReadySeconds",
			in:      strings.Replace(validPolicy, "      maxSurge: 1", "      maxSurge: 1\n      minReadySeconds: -5", 1),
			wantErr: "minReadySeconds must be >= 0",
		},
		{
			name:    "invalid spread topology key",
			in:      strings.Replace(validPolicy, "key: topology.kubernetes.io/hostname", "key: topology.kubernetes.io/zone", 1),
			wantErr: "must not be",
		},
		{
			name:    "invalid whenUnsatisfiable",
			in:      strings.Replace(validPolicy, "whenUnsatisfiable: ScheduleAnyway", "whenUnsatisfiable: Maybe", 1),
			wantErr: "whenUnsatisfiable must be",
		},
		{
			name:    "invalid maxSkew",
			in:      strings.Replace(validPolicy, "maxSkew: 1", "maxSkew: 0", 1),
			wantErr: "maxSkew must be >= 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := Parse([]byte(tt.in))
			if err == nil {
				err = p.Validate()
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestPerZoneDerivation(t *testing.T) {
	tests := []struct {
		name    string
		r       Replicas
		zones   int
		wantMin int
		wantMax int
	}{
		{"perZone explicit", Replicas{Mode: ReplicaModePerZone, MinPerZone: intPtr(3), MaxPerZone: intPtr(12)}, 3, 3, 12},
		{"split exact", Replicas{Mode: ReplicaModeSplitGlobal, GlobalMin: intPtr(9), GlobalMax: intPtr(36)}, 3, 3, 12},
		{"split rounds min up and max down", Replicas{Mode: ReplicaModeSplitGlobal, GlobalMin: intPtr(10), GlobalMax: intPtr(37)}, 3, 4, 12},
		{"split small range", Replicas{Mode: ReplicaModeSplitGlobal, GlobalMin: intPtr(2), GlobalMax: intPtr(3)}, 3, 1, 1},
		{"split zero minimum", Replicas{Mode: ReplicaModeSplitGlobal, GlobalMin: intPtr(0), GlobalMax: intPtr(3)}, 3, 0, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			min, err := tt.r.PerZoneMin(tt.zones)
			if err != nil {
				t.Fatalf("PerZoneMin: %v", err)
			}
			max, err := tt.r.PerZoneMax(tt.zones)
			if err != nil {
				t.Fatalf("PerZoneMax: %v", err)
			}
			if min != tt.wantMin || max != tt.wantMax {
				t.Fatalf("got min=%d max=%d, want min=%d max=%d", min, max, tt.wantMin, tt.wantMax)
			}
		})
	}
}

func intPtr(i int) *int { return &i }

func replaceOncePolicy(s, old, new string) string {
	if !strings.Contains(s, old) {
		panic("policy fixture does not contain " + old)
	}
	return strings.Replace(s, old, new, 1)
}

func TestIntOrString(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "0", want: "0"},
		{in: "3", want: "3"},
		{in: "25%", want: "25%"},
		{in: "bad", wantErr: true},
		{in: "-1", wantErr: true},
		{in: "-5%", wantErr: true},
	}
	for _, tt := range tests {
		var v IntOrString
		n := yamlScalar(tt.in)
		err := v.UnmarshalYAML(&n)
		if tt.wantErr {
			if err == nil {
				t.Fatalf("%q: expected an error", tt.in)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", tt.in, err)
		}
		if got := v.String(); got != tt.want {
			t.Fatalf("%q: got %q, want %q", tt.in, got, tt.want)
		}
	}
}

func yamlScalar(s string) yaml.Node {
	return yaml.Node{Kind: yaml.ScalarNode, Value: s}
}
