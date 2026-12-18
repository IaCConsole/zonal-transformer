// Package policy defines the zonal-transformer policy API and its validation
// rules. A policy is explicit opt-in: only targets listed in it are changed.
package policy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// API identity of the policy document.
const (
	APIVersion = "zonal-transformer.io/v1alpha1"
	Kind       = "ZonalPolicy"
)

// Strategy selects how a workload is made zonal.
type Strategy string

const (
	// StrategyPerZone creates one workload per Availability Zone.
	StrategyPerZone Strategy = "PerZone"
	// StrategyGlobal keeps a single workload with zone-aware spread settings.
	StrategyGlobal Strategy = "Global"
)

// ReplicaMode controls how replica counts are derived.
type ReplicaMode string

const (
	// ReplicaModePerZone uses explicit per-zone minimum and maximum values.
	ReplicaModePerZone ReplicaMode = "perZone"
	// ReplicaModeSplitGlobal distributes a global replica count across zones.
	ReplicaModeSplitGlobal ReplicaMode = "splitGlobal"
)

// MigrationMode controls which resources are emitted during a migration.
type MigrationMode string

const (
	// MigrationCoexist keeps the source workload while zonal workloads are added.
	MigrationCoexist MigrationMode = "coexist"
	// MigrationZonal emits only the zonal workloads.
	MigrationZonal MigrationMode = "zonal"
)

// Policy is a ZonalPolicy document.
type Policy struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   Metadata `yaml:"metadata"`
	Spec       Spec     `yaml:"spec"`
}

// Metadata is policy metadata.
type Metadata struct {
	Name string `yaml:"name"`
}

// Spec is the policy specification.
type Spec struct {
	Enabled      *bool         `yaml:"enabled"`
	Strategy     Strategy      `yaml:"strategy"`
	Zones        []string      `yaml:"zones"`
	Targets      []Target      `yaml:"targets"`
	Replicas     *Replicas     `yaml:"replicas"`
	Availability *Availability `yaml:"availability"`
	Topology     *Topology     `yaml:"topology"`
	Scaling      *Scaling      `yaml:"scaling"`
}

// Target identifies one workload to transform.
type Target struct {
	Kind      string `yaml:"kind"`
	Namespace string `yaml:"namespace"`
	Name      string `yaml:"name"`
}

// Replicas describes replica bounds. The meaning of the fields depends on
// Mode: perZone fields are per Availability Zone, global fields apply to the
// whole workload.
type Replicas struct {
	Mode       ReplicaMode `yaml:"mode"`
	MinPerZone *int        `yaml:"minPerZone"`
	MaxPerZone *int        `yaml:"maxPerZone"`
	GlobalMin  *int        `yaml:"globalMin"`
	GlobalMax  *int        `yaml:"globalMax"`
}

// Scaling groups autoscaling safety settings.
type Scaling struct {
	// AllowNonPartitionedMetrics accepts Object/External metrics, which are
	// typically shared by every zonal HPA. Default false.
	AllowNonPartitionedMetrics bool `yaml:"allowNonPartitionedMetrics"`
}

// PerZoneMin returns the effective minimum replicas per zone for n zones.
func (r *Replicas) PerZoneMin(n int) (int, error) {
	if r == nil {
		return 0, fmt.Errorf("spec.replicas is required")
	}
	if n < 1 {
		return 0, fmt.Errorf("zone count must be >= 1")
	}
	switch r.Mode {
	case ReplicaModePerZone:
		if r.MinPerZone == nil {
			return 0, fmt.Errorf("replicas.minPerZone is required for mode %q", r.Mode)
		}
		return *r.MinPerZone, nil
	case ReplicaModeSplitGlobal:
		if r.GlobalMin == nil {
			return 0, fmt.Errorf("replicas.globalMin is required for mode %q", r.Mode)
		}
		return (*r.GlobalMin + n - 1) / n, nil
	default:
		return 0, fmt.Errorf("unsupported replicas.mode %q", r.Mode)
	}
}

// PerZoneMax returns the effective maximum replicas per zone for n zones.
func (r *Replicas) PerZoneMax(n int) (int, error) {
	if r == nil {
		return 0, fmt.Errorf("spec.replicas is required")
	}
	if n < 1 {
		return 0, fmt.Errorf("zone count must be >= 1")
	}
	switch r.Mode {
	case ReplicaModePerZone:
		if r.MaxPerZone == nil {
			return 0, fmt.Errorf("replicas.maxPerZone is required for mode %q", r.Mode)
		}
		return *r.MaxPerZone, nil
	case ReplicaModeSplitGlobal:
		if r.GlobalMax == nil {
			return 0, fmt.Errorf("replicas.globalMax is required for mode %q", r.Mode)
		}
		return *r.GlobalMax / n, nil
	default:
		return 0, fmt.Errorf("unsupported replicas.mode %q", r.Mode)
	}
}

// Availability groups migration and rollout settings.
type Availability struct {
	MigrationMode MigrationMode `yaml:"migrationMode"`
	Rollout       *Rollout      `yaml:"rollout"`
}

// Rollout overrides the generated Deployment rollout parameters.
type Rollout struct {
	MaxUnavailable  *IntOrString `yaml:"maxUnavailable"`
	MaxSurge        *IntOrString `yaml:"maxSurge"`
	MinReadySeconds *int         `yaml:"minReadySeconds"`
}

// Topology configures spread across nodes inside one zone.
type Topology struct {
	Key               string `yaml:"key"`
	MaxSkew           *int   `yaml:"maxSkew"`
	WhenUnsatisfiable string `yaml:"whenUnsatisfiable"`
}

// IntOrString is a Kubernetes-style integer or percentage value.
type IntOrString struct {
	IsPercent bool
	Value     int
}

// UnmarshalYAML implements yaml.Unmarshaler.
func (v *IntOrString) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode {
		return fmt.Errorf("expected an integer or percentage, got kind %v", n.Kind)
	}
	s := n.Value
	if strings.HasSuffix(s, "%") {
		pct, err := strconv.Atoi(strings.TrimSuffix(s, "%"))
		if err != nil || pct < 0 {
			return fmt.Errorf("invalid percentage %q", s)
		}
		v.IsPercent = true
		v.Value = pct
		return nil
	}
	i, err := strconv.Atoi(s)
	if err != nil || i < 0 {
		return fmt.Errorf("invalid integer %q", s)
	}
	v.IsPercent = false
	v.Value = i
	return nil
}

// String renders the value back as YAML/JSON-compatible text.
func (v IntOrString) String() string {
	if v.IsPercent {
		return strconv.Itoa(v.Value) + "%"
	}
	return strconv.Itoa(v.Value)
}

// Load reads and parses a policy file.
func Load(path string) (*Policy, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read policy: %w", err)
	}
	return Parse(data)
}

// Parse decodes exactly one policy document, rejecting unknown fields, and
// applies defaults. It does not validate the result; call Validate.
func Parse(data []byte) (*Policy, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)

	var p Policy
	if err := dec.Decode(&p); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("policy is empty")
		}
		return nil, fmt.Errorf("decode policy: %w", err)
	}

	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("decode policy: %w", err)
		}
		return nil, fmt.Errorf("policy must contain exactly one document")
	}

	p.applyDefaults()
	return &p, nil
}

func (p *Policy) applyDefaults() {
	if p.Spec.Availability == nil {
		p.Spec.Availability = &Availability{}
	}
	if p.Spec.Availability.MigrationMode == "" {
		p.Spec.Availability.MigrationMode = MigrationCoexist
	}

	if p.Spec.Topology == nil {
		p.Spec.Topology = &Topology{}
	}
	if p.Spec.Topology.Key == "" {
		p.Spec.Topology.Key = "topology.kubernetes.io/hostname"
	}
	if p.Spec.Topology.MaxSkew == nil {
		skew := 1
		p.Spec.Topology.MaxSkew = &skew
	}
	if p.Spec.Topology.WhenUnsatisfiable == "" {
		p.Spec.Topology.WhenUnsatisfiable = "ScheduleAnyway"
	}
}

// Enabled reports whether the policy is active. It is false when unset;
// Validate rejects an unset value.
func (p *Policy) Enabled() bool {
	return p.Spec.Enabled != nil && *p.Spec.Enabled
}

// MigrationMode returns the effective migration mode.
func (p *Policy) MigrationMode() MigrationMode {
	if p.Spec.Availability == nil || p.Spec.Availability.MigrationMode == "" {
		return MigrationCoexist
	}
	return p.Spec.Availability.MigrationMode
}
