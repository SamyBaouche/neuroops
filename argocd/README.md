# GitOps: App of Apps

Terraform installs Argo CD and one root Application. The root syncs
`argocd/apps/`, and each file there is an Application. Sync waves order them:

| Wave | Application | What |
| --- | --- | --- |
| -2 | `external-secrets` | External Secrets Operator (CRDs, controller), AWS credentials from Pod Identity |
| -2 | `kyverno` | Admission policies engine |
| -1 | `secret-store` | `ClusterSecretStore` pointing at AWS Secrets Manager |
| -1 | `policies` | Only images signed by this repository's workflows run in the NeuroOps namespaces |
| 0 | `kube-prometheus-stack`, `loki`, `tempo`, `alloy` | Metrics, alerts, dashboards, logs, traces |
| 1 | `demo-app` | The demo API, its SLO, alerts and dashboards |
| 1 | `dora` | DORA metrics exporter and its Grafana dashboard |

Every app has automated sync with prune and self-heal: a manual `kubectl`
change is reverted, and the cluster always matches `main`.

```bash
make argocd     # port-forward the UI to http://localhost:8081 and print the admin password
kubectl get applications -n argocd
```
