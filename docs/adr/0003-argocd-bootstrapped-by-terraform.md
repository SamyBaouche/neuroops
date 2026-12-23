# ADR 0003: Argo CD installed by Terraform, everything else by Argo CD

- Status: accepted
- Date: 2026-12-23

## Context

The demo cluster is created and destroyed in every session. After `make up`
it needs Argo CD, External Secrets, the monitoring stack and the demo app.
Installing them with scripts or by hand is slow and drifts from Git.

## Decision

- Terraform installs **only Argo CD** and one root `Application`, both with
  the Helm provider, in the same `apply` that creates the cluster.
- The root app syncs `argocd/apps/` (**App of Apps**). Each file there is an
  `Application` with automated sync, prune and self-heal.
- **Sync waves** order them: External Secrets (-2), the secret store (-1),
  monitoring (0), the demo app (1). Argo CD's health check for `Application`
  resources is turned on so a wave waits for the previous one to be Healthy.

## Consequences

- `make up` ends with the whole platform converging from Git, without any
  `kubectl` or `helm` command.
- Clear ownership: Terraform owns AWS and the bootstrap, Argo CD owns what
  runs in the cluster. Adding an app is one YAML file in a pull request.
- If the cluster disappears without Terraform (kill switch), the Helm
  releases are dropped from state before the next `up` or `down`
  (`make` does it).

## Alternatives considered

- **Everything in Terraform** (every chart as a `helm_release`): one tool,
  but no drift correction, slow plans, and app changes need `terraform apply`.
- **EKS Capability for Argo CD** (managed Argo CD): less to operate, but an
  extra hourly charge and less control over the configuration for a demo.
- **Flux**: similar model; Argo CD was kept for its UI, useful in a demo.
