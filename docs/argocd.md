# Running zonal-transformer in Argo CD

Argo CD renders manifests in the repo-server before syncing them. The
transformer fits at that point: it reads rendered manifests on stdin and writes
the zonal manifests to stdout. It never talks to the Kubernetes API or AWS, so it
needs no service account, cluster role or cloud credentials.

The examples in this directory are the reference configuration:

| File | Purpose |
|---|---|
| `plugin.yaml` | Argo CD config management plugin (CMP) ConfigMap |
| `application.yaml` | `Application` with the HPA replica guards |
| `zonal-policy.yaml` | `ZonalPolicy` used by the plugin |
| `rendered.yaml` | A small rendered stream used by the tests |

## Option 1: config management plugin (recommended)

A CMP runs as a sidecar next to `argocd-repo-server`. The sidecar needs three
things:

1. the `zonal-transformer` binary on `PATH`;
2. the plugin configuration at
   `/home/argocd/cmp-server/config/plugin.yaml`;
3. the policy file readable by the plugin command.

A minimal image can be built from the Argo CD repo-server image:

```dockerfile
FROM quay.io/argoproj/argocd:v2.13.0 AS argocd
USER root
COPY zonal-transformer /usr/local/bin/zonal-transformer
USER 999
```

Pin an Argo CD version you actually run and copy the binary for the sidecar's
platform (`linux/amd64` or `linux/arm64`).

Mount the plugin configuration and the policy into the sidecar:

```yaml
containers:
  - name: zonal-transformer
    image: registry.example.com/zonal-transformer-plugin:v0.1.0
    command: [/var/run/argocd/argocd-cmp-server]
    securityContext:
      runAsNonRoot: true
      runAsUser: 999
    volumeMounts:
      - name: var-files
        mountPath: /var/run/argocd
      - name: plugins
        mountPath: /home/argocd/cmp-server/plugins
      - name: zonal-plugin-config
        mountPath: /home/argocd/cmp-server/config/plugin.yaml
        subPath: plugin.yaml
      - name: zonal-policy
        mountPath: /home/argocd/cmp-server/config/zonal-policy.yaml
        subPath: zonal-policy.yaml
```

The `plugins`, `var-files` and `tmp` mounts are the same volumes used by the
stock CMP example in the Argo CD documentation; keep the repo-server and sidecar
mounts identical.

`discover.fileName` makes the plugin apply only to repositories that contain a
file with that name. If the policy lives outside the application repository, use
`discover.find.command` instead, for example:

```yaml
discover:
  find:
    command: [sh, -c, "test -f zonal-policy.yaml"]
```

Reference the plugin from the `Application`:

```yaml
source:
  plugin:
    name: zonal-transformer
```

## Option 2: Helm post-renderer

If your Argo CD version supports Helm post-renderers, configure
`spec.source.helm.postRenderer` to run the transformer instead of installing a
CMP:

```yaml
source:
  helm:
    postRenderer:
      command: /usr/local/bin/zonal-transformer
      args:
        - --policy
        - /etc/zonal/payments.yaml
```

Post-renderer support and its exact field names are version-dependent; check
your Argo CD release notes. A CMP works for Helm, Kustomize and plain YAML
sources alike, which is why it is the recommended setup.

## HPA-owned replicas

Generated Deployments that are managed by an HPA must keep the HPA's scaling.
Argo CD otherwise treats `spec.replicas` as a desired field and resets it on
every sync. Both settings are required:

```yaml
spec:
  ignoreDifferences:
    - group: apps
      kind: Deployment
      jsonPointers:
        - /spec/replicas
  syncPolicy:
    syncOptions:
      - RespectIgnoreDifferences=true
```

`ignoreDifferences` alone is not enough: without
`RespectIgnoreDifferences=true`, the ignored field is still applied during sync.
See `application.yaml` in this directory for a complete example.

## Migration

Use staged Git commits, never a single sync:

1. **Coexist** (`migrationMode: coexist`): source and zonal Deployments and HPAs
   run together. Verify readiness, HPA metrics and Service endpoints.
2. **Cutover** (`migrationMode: zonal`): the zonal objects already exist, so
   this commit only removes the source Deployment and HPA.
3. **Rollback**: commit `coexist` again first, wait for the source to be Ready,
   and only then prune the zonal objects.

Removing a zone prunes its Deployment and HPA; confirm N-1 capacity first.

## Failure behavior

- The report goes to stderr and appears in the repo-server logs.
- On error, nothing is written to stdout, so Argo CD fails the render instead of
  syncing partial output.
- Exit code `2` means invalid input, policy or an unsafe manifest configuration;
  `3` means an unsupported resource or API version.

Argo CD retries a failed render according to its normal application
reconciliation. A policy mistake should be fixed in Git, not bypassed by
disabling the plugin.

## Notes

- Keep the policy in Git and review changes like any other manifest. Changing it
  mid-rollout changes what every subsequent render produces.
- The transformer is stateless and deterministic, so Argo CD's cached render is
  safe to reuse for the same revision and policy.
- Static transformation cannot verify node capacity, AZ health, metrics adapter
  availability or Istio locality routing. Those remain runtime concerns.
