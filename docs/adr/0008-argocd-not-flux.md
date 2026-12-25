# ADR 0008: Argo CD, not Flux

- Status: accepted
- Date: 2026-12-25

## Context

Every change to the cluster comes from Git, including the fixes NeuroOps proposes. Argo CD
and Flux both do this well, and both are graduated CNCF projects.

## Options

| | Argo CD, self-managed | Flux | Argo CD as an EKS capability |
| --- | --- | --- | --- |
| Web UI | Yes | Not in the core project | Yes |
| Canary releases | Argo Rollouts | Flagger | Argo Rollouts, installed apart |
| Model | `Application` resources | `Kustomization`, `HelmRelease` | `Application` resources |
| Runs in the cluster | Several pods | Several small controllers | Nothing, AWS runs it |
| Cost | Included in the nodes | Included in the nodes | about 0.05 USD/h for 14 apps |

## Decision

**Argo CD, installed by Terraform** ([ADR 0003](0003-argocd-bootstrapped-by-terraform.md)).

1. **The UI is part of the demo.** Seeing a fix go from pull request to healthy pods is the
   easiest way to understand NeuroOps.
2. **Argo Rollouts** is in the same family and gives the prod canary.
3. **The App of Apps pattern** with sync waves installs 13 applications in order from one
   root.

The EKS capability would add about 30% to the hourly cost of the demo cluster, and would not work on
kind. It becomes a good option for a team that runs many clusters.

## Consequences

- Argo CD uses memory that Flux would not, on nodes that are small.
- A sync that fails stops after a fixed number of retries. The root app and the platform
  apps have a higher limit, after Kyverno stayed `Missing` on a first install.
- NeuroOps does not depend on Argo CD. It writes to Git, so Flux users can use the operator.
  Not tested yet (see the [roadmap](../roadmap.md)).

## When this choice would be wrong

On small edge clusters, or for a team that wants GitOps with only Kubernetes resources and
no extra UI to secure.
