# GitOps: App of Apps

Terraform installs Argo CD and one root Application. The root syncs
`argocd/apps/`, and each file there is an Application. Sync waves order them:

| Wave | Application | What |
| --- | --- | --- |
| -2 | `external-secrets` | External Secrets Operator (CRDs, controller), AWS credentials from Pod Identity |
| -3 | `ghcr-charts-repo` | Lets Argo CD pull OCI Helm charts from GHCR |
| -2 | `kyverno` | Admission policies engine |
| -2 | `argo-rollouts` | Canary controller and dashboard |
| -1 | `secret-store` | `ClusterSecretStore` pointing at AWS Secrets Manager |
| -1 | `policies` | Only images signed by this repository's workflows run in the NeuroOps namespaces |
| 0 | `kube-prometheus-stack`, `loki`, `tempo`, `alloy` | Metrics, alerts, dashboards, logs, traces |
| 1 | `demo-app-staging` | Demo API in `neuroops-staging`, deployed by CI on every merge, watched by NeuroOps |
| 1 | `demo-app-prod` | Demo API in `neuroops` as a canary, changed only by promotion PRs |
| 1 | `neuroops-operator` | The NeuroOps operator from the released chart (pr mode on staging) |
| 1 | `karpenter`, `karpenter-nodes` | Adds and removes Spot nodes on demand |
| 1 | `opencost` | Cost per namespace, and its dashboard |
| 1 | `dora` | DORA metrics exporter and its Grafana dashboard |

Every app has automated sync with prune and self-heal: a manual `kubectl`
change is reverted, and the cluster always matches `main`.

```bash
make argocd     # port-forward the UI to http://localhost:8081 and print the admin password
kubectl get applications -n argocd
```
