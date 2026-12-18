package policy

import (
	"errors"
	"fmt"
	"regexp"
)

// ZoneTopologyKey is the well-known node label for an Availability Zone.
const ZoneTopologyKey = "topology.kubernetes.io/zone"

var labelValueRE = regexp.MustCompile(`^[A-Za-z0-9]([-A-Za-z0-9_.]{0,61}[A-Za-z0-9])?$`)

// Validate checks the policy for structural and semantic errors. All problems
// are reported together via errors.Join.
func (p *Policy) Validate() error {
	var errs []error
	add := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	if p.APIVersion != APIVersion {
		add("apiVersion must be %q, got %q", APIVersion, p.APIVersion)
	}
	if p.Kind != Kind {
		add("kind must be %q, got %q", Kind, p.Kind)
	}
	if p.Metadata.Name == "" {
		add("metadata.name is required")
	}

	if p.Spec.Enabled == nil {
		add("spec.enabled is required (true or false)")
	}

	switch p.Spec.Strategy {
	case StrategyPerZone:
	case StrategyGlobal:
		add("strategy %q is not implemented yet", StrategyGlobal)
	default:
		add("spec.strategy must be %q, got %q", StrategyPerZone, p.Spec.Strategy)
	}

	validateZones(p.Spec.Zones, add)
	validateTargets(p.Spec.Targets, add)
	validateReplicas(p.Spec.Replicas, len(p.Spec.Zones), add)
	validateAvailability(p.Spec.Availability, add)
	validateTopology(p.Spec.Topology, add)

	return errors.Join(errs...)
}

func validateZones(zones []string, add func(string, ...any)) {
	if len(zones) < 2 {
		add("spec.zones must list at least 2 zones, got %d", len(zones))
	}
	seen := make(map[string]bool, len(zones))
	for i, zone := range zones {
		if zone == "" {
			add("spec.zones[%d] is empty", i)
			continue
		}
		if !labelValueRE.MatchString(zone) || len(zone) > 63 {
			add("spec.zones[%d] = %q is not a valid label value", i, zone)
		}
		if seen[zone] {
			add("spec.zones[%d] = %q is duplicated", i, zone)
		}
		seen[zone] = true
	}
}

func validateTargets(targets []Target, add func(string, ...any)) {
	if len(targets) == 0 {
		add("spec.targets must list at least one target")
	}
	seen := make(map[string]bool, len(targets))
	for i, t := range targets {
		if t.Kind == "" {
			add("spec.targets[%d].kind is required", i)
		}
		if t.Namespace == "" {
			add("spec.targets[%d].namespace is required", i)
		}
		if t.Name == "" {
			add("spec.targets[%d].name is required", i)
		}
		key := t.Kind + "\x00" + t.Namespace + "\x00" + t.Name
		if seen[key] {
			add("spec.targets[%d] duplicates %s/%s/%s", i, t.Kind, t.Namespace, t.Name)
		}
		seen[key] = true
	}
}

func validateReplicas(r *Replicas, zoneCount int, add func(string, ...any)) {
	if r == nil {
		return
	}
	switch r.Mode {
	case ReplicaModePerZone:
		if r.GlobalMin != nil || r.GlobalMax != nil {
			add("replicas.globalMin/globalMax are only valid with mode %q", ReplicaModeSplitGlobal)
		}
		if r.MinPerZone == nil {
			add("replicas.minPerZone is required")
		} else if *r.MinPerZone < 0 {
			add("replicas.minPerZone must be >= 0, got %d", *r.MinPerZone)
		}
		if r.MaxPerZone == nil {
			add("replicas.maxPerZone is required")
		} else if *r.MaxPerZone < 1 {
			add("replicas.maxPerZone must be >= 1, got %d", *r.MaxPerZone)
		}
		if r.MinPerZone != nil && r.MaxPerZone != nil && *r.MinPerZone > *r.MaxPerZone {
			add("replicas.minPerZone (%d) must be <= maxPerZone (%d)", *r.MinPerZone, *r.MaxPerZone)
		}
	case ReplicaModeSplitGlobal:
		if r.MinPerZone != nil || r.MaxPerZone != nil {
			add("replicas.minPerZone/maxPerZone are only valid with mode %q", ReplicaModePerZone)
		}
		if r.GlobalMin == nil {
			add("replicas.globalMin is required")
		} else if *r.GlobalMin < 0 {
			add("replicas.globalMin must be >= 0, got %d", *r.GlobalMin)
		}
		if r.GlobalMax == nil {
			add("replicas.globalMax is required")
		} else if *r.GlobalMax < 1 {
			add("replicas.globalMax must be >= 1, got %d", *r.GlobalMax)
		}
		if r.GlobalMin != nil && r.GlobalMax != nil && *r.GlobalMin > *r.GlobalMax {
			add("replicas.globalMin (%d) must be <= globalMax (%d)", *r.GlobalMin, *r.GlobalMax)
		}
		if zoneCount >= 1 && r.GlobalMin != nil && r.GlobalMax != nil && *r.GlobalMin <= *r.GlobalMax {
			min, _ := r.PerZoneMin(zoneCount)
			max, _ := r.PerZoneMax(zoneCount)
			if max < 1 {
				add("replicas.globalMax (%d) must be >= the number of zones (%d) so each zone gets maxReplicas >= 1", *r.GlobalMax, zoneCount)
			} else if min > max {
				add("replicas.globalMin %d / globalMax %d distribute to per-zone min %d > max %d", *r.GlobalMin, *r.GlobalMax, min, max)
			}
		}
	default:
		add("replicas.mode must be %q or %q, got %q", ReplicaModePerZone, ReplicaModeSplitGlobal, r.Mode)
	}
}

func validateAvailability(a *Availability, add func(string, ...any)) {
	if a == nil {
		return
	}
	switch a.MigrationMode {
	case MigrationCoexist, MigrationZonal:
	default:
		add("availability.migrationMode must be %q or %q, got %q",
			MigrationCoexist, MigrationZonal, a.MigrationMode)
	}
	if a.Rollout == nil {
		return
	}
	if a.Rollout.MinReadySeconds != nil && *a.Rollout.MinReadySeconds < 0 {
		add("availability.rollout.minReadySeconds must be >= 0, got %d", *a.Rollout.MinReadySeconds)
	}
	maxUnavailableZero := a.Rollout.MaxUnavailable != nil && a.Rollout.MaxUnavailable.Value == 0
	maxSurgeZero := a.Rollout.MaxSurge != nil && a.Rollout.MaxSurge.Value == 0
	if maxUnavailableZero && maxSurgeZero {
		add("availability.rollout.maxUnavailable and maxSurge cannot both be 0; the rollout would make no progress")
	}
}

func validateTopology(t *Topology, add func(string, ...any)) {
	if t == nil {
		return
	}
	switch t.Key {
	case "":
		add("topology.key is required")
	case ZoneTopologyKey:
		add("topology.key must not be %q inside a per-zone workload; spread is already scoped by zone affinity", ZoneTopologyKey)
	}
	if t.MaxSkew == nil {
		add("topology.maxSkew is required")
	} else if *t.MaxSkew < 1 {
		add("topology.maxSkew must be >= 1, got %d", *t.MaxSkew)
	}
	switch t.WhenUnsatisfiable {
	case "DoNotSchedule", "ScheduleAnyway":
	default:
		add("topology.whenUnsatisfiable must be %q or %q, got %q",
			"DoNotSchedule", "ScheduleAnyway", t.WhenUnsatisfiable)
	}
}
