# Architecture

zonal-transformer is a stateless filter between manifest rendering and
Kubernetes sync. It reads a rendered YAML stream, applies an explicit
`ZonalPolicy`, and writes the transformed stream. It has no cluster access, no
cloud credentials and no persistent state.

## Pipeline

```text
stdin (rendered YAML)
  |
  v
manifests.DecodeStream        one yaml.Node tree per document
  |
  v
policy.Load + Validate       strict schema, explicit opt-in
  |
  v
validate.PreTransform        cross-resource safety checks (read-only)
  |
  v
transform.Transform          per-zone Deployments and HPAs
  |
  v
report.Render                human-readable summary (stderr)
  |
  v
manifests.EncodeStream       canonical YAML (stdout)
```

The CLI in `internal/cli` wires the stages. On error the pipeline stops before
writing anything to stdout, so Argo CD or a shell pipeline never receives
partial manifests.

## Packages

| Package | Responsibility |
|---|---|
| `cmd/zonal-transformer` | entrypoint, process exit code |
| `internal/cli` | flags, pipeline wiring, exit codes |
| `internal/manifests` | canonical YAML resource abstraction and stream I/O |
| `internal/policy` | `ZonalPolicy` API, defaults, validation, replica derivation |
| `internal/kube` | read-only typed Kubernetes views and semantic checks |
| `internal/validate` | cross-resource pre-transform and HPA safety checks |
| `internal/transform` | per-zone Deployment and HPA mutation |
| `internal/naming` | deterministic resource names and reserved labels |
| `internal/report` | change classification and report rendering |
| `internal/version` | build version |

Dependencies point downward: `cli` depends on everything, `transform` depends on
`validate`/`policy`/`manifests`/`naming`, and `manifests` depends only on the YAML
library. `kube` depends on `k8s.io/api` and `k8s.io/apimachinery`.

## Data model

- A `manifests.Resource` wraps the original `yaml.Node` document.
- The node tree is canonical: every output document is encoded from it.
- Typed Kubernetes objects (`internal/kube`) are decoded from the tree for
  validation only and are never serialized back.
- Unknown fields, CRDs, comments, anchors, vendor extensions and key order
  therefore survive the transformation.
- Transformations clone a resource before mutating it; the source node tree is
  never modified in place.

Typed decoding is structural, not schema validation or admission validation.
`kubeconform` covers schema validation in CI.

## Deployment transformation

For each targeted `apps/v1` Deployment and each zone in `spec.zones`:

1. Clone the source.
2. Rename to `<source>-<zone>` (sanitized, length-bounded, hashed if needed).
3. Set reserved labels: `zonal-transformer.io/{managed-by,zone,source,policy}`.
4. Add the zone to `spec.selector.matchLabels` and to the pod template labels.
   Services keep selecting every zonal pod because their selector is unchanged.
5. Append a required zone affinity expression to every existing
   `nodeSelectorTerms` entry, preserving OR semantics between terms.
6. Drop zone-scoped topology spread constraints, which cannot be satisfied
   inside a single-zone workload, and enforce the policy's within-zone spread.
7. Force `RollingUpdate` with the policy's `maxUnavailable`/`maxSurge` (default
   `0`/`1`) and optional `minReadySeconds`.
8. Set `spec.replicas` to the per-zone minimum.

A source using `strategy: Recreate` is rejected: it cannot provide zero downtime.

## HPA transformation

A targeted Deployment's `autoscaling/v2` HPA is cloned per zone:

- the name matches the zonal Deployment;
- `scaleTargetRef` points at the zonal Deployment;
- `minReplicas`/`maxReplicas` come from the policy (`perZone` values, or
  `ceil(globalMin/N)` / `floor(globalMax/N)` for `splitGlobal`);
- metrics, behavior, annotations and unknown fields are preserved.

`autoscaling/v1` HPAs are rejected with a specific diagnostic. `Object` and
`External` metrics are shared by every zonal HPA, so they are rejected unless
`spec.scaling.allowNonPartitionedMetrics` is set.

## Validation

`validate.PreTransform` never mutates input. It checks:

- target presence, kind, namespace and ambiguity;
- reserved labels in workloads and Service selectors;
- duplicate Deployment selectors;
- zone scheduling constraints (node selectors and required affinity);
- HPA wiring: duplicates, missing targets, version, metric partitioning,
  replica ranges and owner references;
- replica safety and readiness probes;
- Service selector matches;
- PDB scope and eviction risk;
- generated-name collisions.

The report distinguishes errors (exit `2`), unsupported resources (exit `3`) and
availability warnings. `--strict` turns warnings into a failure.

## Migration modes

- `coexist` (default) keeps the source Deployment and HPA and adds the zonal
  copies.
- `zonal` emits only the zonal copies.

Re-runs are idempotent. Generated resources are recognized by their reserved
labels and preserved instead of duplicated. A target whose source is gone is
accepted when every zone's generated Deployment already exists. A partially
transformed stream fails closed with "target not found".

Re-runs do not re-derive resources from a changed policy. In `zonal` mode the
source is gone, so edit the policy before cutover or regenerate from source
manifests.

## Determinism and naming

Same input and policy produce byte-identical output. Zone order follows
`spec.zones`; resource order follows the input stream, with new children emitted
after their source. Names are derived only from the source name and zone.

## Where it runs

The intended placement is an Argo CD config management plugin or Helm
post-renderer. See [argocd.md](argocd.md). It also works standalone:

```bash
helm template app ./chart | zonal-transformer --policy policy.yaml | kubectl apply -f -
```

## Compatibility

The supported Kubernetes target is 1.38. Typed views are pinned to
`k8s.io/api` and `k8s.io/apimachinery` v0.38.0. Fields from other versions are
ignored by the typed view and preserved in the YAML tree.

## Testing

- Unit and golden tests per package (`go test ./...`).
- The transform golden file covers a full multi-resource stream.
- Idempotency, migration-stage and HPA-target-uniqueness tests.
- Argo CD example rendering through the real CLI.
- `golangci-lint` and `kubeconform` schema validation in CI.

## Non-goals

- Live cluster inspection, AZ health detection or capacity analysis.
- Pod, node or cloud resource management.
- Per-zone PDBs or Istio routing objects.
- Replacing Argo CD, Istio or the metrics adapter.
