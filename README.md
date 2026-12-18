# zonal-transformer

A small, deterministic CLI that rewrites rendered Kubernetes manifests into a
zonal, availability-aware layout for multi-AZ clusters.

It is designed for teams that keep using upstream Helm charts and run
Argo CD, EKS and Istio: the transformer sits between rendering and sync, so
Argo CD still owns the final manifests.

> **Status: v0.1.0 (early MVP).** The CLI runs the full policy pipeline with a
> dry-run report, idempotent re-runs and Argo CD integration examples. Vendor
> chart golden fixtures are still skipped; see Known limitations.

## Why

A single `Deployment` and a single `HPA` do not give you independent scaling per
Availability Zone, nor a clear story for what happens when one AZ disappears.
`zonal-transformer` aims to:

- keep upstream Helm charts untouched;
- generate one workload per AZ with independent autoscaling;
- keep shared Services and Istio locality routing working;
- make migrations, upgrades and rollbacks staged instead of one-shot;
- fail closed instead of emitting unsafe manifests.

## Design principles

- **Static and deterministic.** No Kubernetes API access, no AWS credentials,
  no live cluster state. Same input and policy produce the same output.
- **Explicit opt-in.** Only workloads listed in the policy are transformed.
- **Fail closed.** Nothing is written to stdout unless the whole stream
  validates.
- **Availability over simplicity.** Unsafe combinations are rejected or
  reported, not silently accepted.

## Usage

```bash
# transform a rendered manifest stream
helm template payments ./chart -f values.yaml \
  | zonal-transformer --policy zonal-policy.yaml \
  > transformed.yaml

# validate and report without writing manifests
zonal-transformer --policy zonal-policy.yaml --dry-run < rendered.yaml

# treat availability warnings as errors
zonal-transformer --policy zonal-policy.yaml --strict < rendered.yaml

# normalize only (no policy)
zonal-transformer < rendered.yaml

# version
zonal-transformer --version
```

The report is written to stderr; manifests go to stdout. On any error nothing
is written to stdout.

| Exit code | Meaning |
|---|---|
| `0` | Success |
| `1` | Internal error |
| `2` | Invalid input, policy, or unsafe manifest configuration |
| `3` | Unsupported resource or API version for the requested transformation |

## Policy

```yaml
apiVersion: zonal-transformer.io/v1alpha1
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
    mode: perZone          # or splitGlobal with globalMin/globalMax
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
```

## Replica semantics and HPA fan-out

- `replicas.mode: perZone` uses `minPerZone`/`maxPerZone` for every zone.
- `replicas.mode: splitGlobal` treats `globalMin`/`globalMax` as workload
  totals: per-zone min is `ceil(globalMin / zones)` and per-zone max is
  `floor(globalMax / zones)`. Rounding never under-provisions the aggregate
  minimum and never exceeds the aggregate maximum.
- Every targeted HPA is fanned out into one HPA per zone, targeting that
  zone's Deployment. Metrics, behavior, annotations and unknown fields are
  preserved. Only `autoscaling/v2` is supported.
- `Object` and `External` metrics are rejected by default: every zonal HPA
  would read the same value. Opt in with
  `spec.scaling.allowNonPartitionedMetrics`. Zonal HPAs then scale
  independently and may over-provision. The transformer cannot verify zone
  partitioning from YAML.

### Argo CD integration prerequisite

Generated Deployments are HPA-managed but keep `spec.replicas` initialized to
the per-zone minimum, so a newly created Deployment never starts at one
replica. Argo CD must not overwrite the HPA:

```yaml
syncPolicy:
  syncOptions:
    - RespectIgnoreDifferences=true
ignoreDifferences:
  - group: apps
    kind: Deployment
    jsonPointers:
      - /spec/replicas
```

Without `RespectIgnoreDifferences=true`, ignored fields are still applied
during sync and the HPA's scaling is reset.

For the complete setup (CMP sidecar, Helm post-renderer, policy mounting and the
example `Application`), see [docs/argocd.md](docs/argocd.md) and
[`examples/argocd/`](examples/argocd/).

## Migration workflow

`coexist` (the default) keeps the source Deployment and HPA while adding the
zonal Deployments and HPAs. Cutover and rollback are staged Git commits, not a
single sync:

1. **Coexist** - set `migrationMode: coexist` and sync. Verify that the zonal
   Deployments are Ready, the zonal HPAs have metrics, and Services have healthy
   endpoints. The report lists declared source and zonal replica ranges; it is
   not a health check.
2. **Cutover** - change to `migrationMode: zonal` and sync. The zonal HPAs
   already exist from step 1; this sync only removes the source Deployment and
   HPA.
3. **Rollback** - change back to `coexist` and sync first. Wait for the source
   Deployment and HPA to be Ready. Only then disable the policy or remove the
   zonal configuration to prune the zonal resources.

Removing a zone from `spec.zones` prunes its Deployment and HPA. Verify that the
remaining zones have N-1 capacity before doing so.

## Where it fits

```text
Git repository
    |
    v
Argo CD Config Management Plugin (or Helm post-renderer)
    |
    v
helm template
    |
    v
zonal-transformer --policy ...
    |
    v
manifest validation
    |
    v
Argo CD sync
    |
    v
Kubernetes (EKS, multi-AZ)
```

The transformer is intentionally usable outside Argo CD:

```bash
helm template app ./chart | zonal-transformer --policy policy.yaml | kubectl apply --dry-run=server -f -
```

See [docs/architecture.md](docs/architecture.md) for the pipeline, package
boundaries and invariants.

## Manifest preservation

Resources stay YAML nodes and are re-emitted from that tree, never from typed
Kubernetes structs. This preserves unknown fields, vendor extensions, CRDs,
comments, key order and field values. It does not guarantee byte-for-byte
formatting: indentation, quoting and document separators are re-emitted by the
YAML encoder. Preservation is structural and semantic, with comments and styles
retained where the YAML library supports them.

Typed Kubernetes views (`internal/kube`) are read-only: they are used for
semantic understanding and validation and are never serialized back into the
output. Typed decoding is not Kubernetes schema validation or API-server
admission validation.

## Kubernetes compatibility

Supported target: Kubernetes 1.38 (the version currently run on EKS). Typed
views are pinned to `k8s.io/api` and `k8s.io/apimachinery` v0.38.0. Fields from
other Kubernetes versions are ignored by the typed view and preserved in the
YAML tree.

## What it does not guarantee

- `maxUnavailable: 0` and a PodDisruptionBudget do **not** by themselves
  guarantee zero downtime.
- The transformer cannot detect AZ outages or verify live endpoints; those are
  runtime properties.
- A Deployment pinned to one AZ cannot run in another AZ during an outage.
  Surviving-zone capacity (N-1) is an operational input, not something static
  transformation can verify.
- N-1 capacity is never reported as verified unless real capacity data is
  supplied.
- Duplicate YAML mapping keys are detected for scalar keys only; alias nodes
  and complex keys are not exhaustively checked.
- Per-zone HPAs share no state: aggregate scaling differs from one global HPA,
  and stabilization windows apply independently per zone.
- Metric partitioning across zones, metrics adapter availability, HPA
  controller behavior and actual capacity cannot be verified statically.

## Backward compatibility

- Running without `--policy` still normalizes a manifest stream.
- The policy API is additive: `perZone` policies are unchanged. `splitGlobal`
  requires `globalMin`/`globalMax`; `scaling.allowNonPartitionedMetrics` is
  opt-in.
- `coexist` remains the default migration mode; `zonal` is explicit.
- Non-targeted resources are passed through unchanged.
- Targeted HPAs must be `autoscaling/v2`; non-targeted HPAs pass through.
- HPA-managed generated Deployments keep `spec.replicas` at the per-zone
  minimum, so Argo CD must be configured as described above.
- Generated names are deterministic and stable across runs.
- Re-running on already transformed output is idempotent: generated resources
  are preserved, not duplicated, in both `coexist` and `zonal` modes.
- The policy API is `v1alpha1` and may change before v1.0.

## Known limitations and open concerns

Kept up to date as the project evolves.

- Argo CD must set `RespectIgnoreDifferences=true` for `/spec.replicas`, or sync
  overwrites HPA scaling.
- `Object`/`External` metric fan-out can over-provision; zone partitioning
  cannot be verified from YAML.
- Per-zone HPAs scale independently; aggregate behavior and stabilization
  differ from a single global HPA.
- Metrics adapter availability, HPA controller timing, actual cluster capacity,
  node provisioning, AZ health, Service endpoints and Istio locality routing are
  runtime properties that static transformation cannot verify.
- N-1 capacity is an operational input, never reported as verified.
- Duplicate YAML mapping keys are detected for scalar keys only; aliases and
  complex keys are not exhaustively checked.
- Typed views are pinned to Kubernetes 1.38 API types.
- Re-runs are idempotent but do not re-derive generated resources from a
  changed policy; in `zonal` mode the source workload no longer exists, so edit
  the policy before the first cutover or regenerate from the source manifests.
- Vendor chart golden fixtures (for example a Helm-rendered ingress-nginx with
  2- and 3-zone policies) are not included yet. Tests currently use synthetic
  manifests and the Argo CD example; `kubeconform` validates the example output
  in CI.
- Existing PDBs keep their global scope after transformation.
- Single-replica workloads can be transformed but cannot provide zero-downtime
  guarantees.

## Development

Requires Go (see `go.mod`).

```bash
make check     # gofmt, go vet, go test
make lint      # golangci-lint (v2)
make schema    # kubeconform schema validation of generated example output
make build     # bin/zonal-transformer
```

Releases are built with GoReleaser (`.goreleaser.yaml`) on `v*` tags. A local
snapshot build:

```bash
goreleaser release --snapshot --clean
```

Layout:

```text
cmd/zonal-transformer/   CLI entrypoint
internal/cli/            argument parsing, exit codes
internal/kube/           read-only typed Kubernetes views
internal/manifests/      canonical YAML node layer and stream handling
internal/naming/         zonal resource names and labels
internal/policy/         ZonalPolicy API and validation
internal/transform/      policy-driven manifest transformation
internal/validate/       cross-resource safety checks
internal/version/        build version
```

## Roadmap

- [x] M0: repository scaffold, CLI, CI
- [x] M1: manifest I/O and deterministic serialization
- [x] M2: policy model and strict validation
- [x] M3: pre-transform safety validation
- [x] M4: per-zone Deployment transformation
- [x] M5: per-zone HPA transformation
- [x] M6: migration modes (`coexist` / `zonal`), dry-run report and CLI pipeline
- [x] M7: docs, migration tests, schema validation, `v0.1.0` (vendor chart
  golden fixtures skipped)

## License

Apache-2.0. See [LICENSE](LICENSE).

Copyright 2026 IaCConsole.
