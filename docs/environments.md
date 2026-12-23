# Environments and progressive delivery

| | Staging | Prod |
| --- | --- | --- |
| Argo CD app | `demo-app-staging` | `demo-app-prod` |
| Namespace | `neuroops-staging` | `neuroops` |
| Values | `values.yaml` + `values-staging.yaml` | `values.yaml` + `values-prod.yaml` |
| Who changes the image | CI, on every merge to `main` | A promotion PR, after approval |
| Workload | Deployment | Argo Rollouts canary |
| NeuroOps | Watches it, opens fix PRs on `values-staging.yaml` | Not touched |

## Flow

```text
merge to main -> CI builds, scans, signs -> values-staging.yaml -> Argo CD -> staging
make promote  -> approval (GitHub Environment "production") -> PR on values-prod.yaml
merge the PR  -> Argo CD -> canary 20% -> 50% -> 100%, analysis on the error ratio
bad version   -> analysis fails -> Argo Rollouts aborts and scales the canary to 0
```

One-time setup in GitHub:

1. Settings > Environments > **New environment** `production` > **Required
   reviewers**: yourself.
2. Settings > Actions > General > Workflow permissions: tick **Allow GitHub
   Actions to create and approve pull requests**.

## The canary

`charts/demo-app/templates/rollout.yaml` replaces the Deployment when
`rollout.enabled` is true. The `AnalysisTemplate` asks Prometheus every 30
seconds for the share of `GET /` requests answered with 5xx **by the canary
pods only** (the ServiceMonitor copies the `rollouts-pod-template-hash` pod
label). One measurement above 5% aborts the rollout. A small in-cluster load
generator keeps traffic flowing so there is always something to measure.

Without a service mesh the weight is a replica ratio: with 4 pods, 20% is one
canary pod.

## Demo: a bad release is rolled back without a human

The demo app answers a share of `GET /` with 500 when `ERROR_RATE` is set,
while its probes stay green, so Kubernetes alone sees nothing wrong.

```bash
# in a branch: simulate a bad release in prod
yq -i '.extraEnv = [{"name": "ERROR_RATE", "value": "0.3"}]' charts/demo-app/values-prod.yaml
git commit -am "test: bad release in prod" && git push   # open and merge the PR
make rollout   # canary at 20%, analysis fails, status Degraded, canary scaled to 0
```

Then revert the PR: Git and the cluster agree again.
