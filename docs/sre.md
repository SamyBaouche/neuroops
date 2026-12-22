# SRE: metrics, MTTR and SLOs

## Operator metrics

NeuroOps serves these on the manager's `/metrics` endpoint, next to the
controller-runtime metrics.

| Metric | Type | Labels | Meaning |
| --- | --- | --- | --- |
| `neuroops_findings_total` | counter | `remediator` | Incidents detected, one per incident (deduplicated) |
| `neuroops_remediations_total` | counter | `remediator`, `mode`, `result` | Decisions: `reported`, `diagnosed`, `refused`, `rate-limited`, `pr-opened`, `failed` |
| `neuroops_detect_to_pr_seconds` | histogram | `remediator` | Detection to an open pull request |
| `neuroops_mttr_seconds` | histogram | `remediator` | Detection to the workload being fully available again |
| `neuroops_open_incidents` | gauge | | Workloads with an incident that are not fully available yet |

**MTTR** starts when NeuroOps detects the incident and stops when the
Deployment is fully available again: latest spec observed, every wanted replica
updated, ready and available. A `NeuroOpsRecovered` event marks the end.
Open incidents live in memory: an operator restart loses MTTR samples, never
safety.

The Grafana dashboard is in
[`config/grafana/neuroops-operator-dashboard.json`](../config/grafana/neuroops-operator-dashboard.json):
open incidents, pull requests opened, MTTR and detect-to-PR percentiles,
incidents by remediator and decisions by result.

## ServiceLevelObjective

Declare an availability SLO as two counters; NeuroOps generates the
PrometheusRule (it needs the Prometheus Operator, e.g. kube-prometheus-stack).

```yaml
apiVersion: remediation.neuroops.io/v1alpha1
kind: ServiceLevelObjective
metadata:
  name: api-availability
  namespace: shop
spec:
  service: api
  objective: "99.5"   # percent of good events
  window: 30d
  errorQuery: http_requests_total{job="api",code=~"5.."}
  totalQuery: http_requests_total{job="api"}
  ruleLabels:
    release: kube-prometheus-stack
```

```console
$ kubectl get slo -n shop
NAME               SERVICE   OBJECTIVE   WINDOW   BUDGET   READY
api-availability   api       99.5        30d      0.5%     True
```

The generated rules follow the multi-window, multi-burn-rate alerts of the
Google SRE workbook (chapter 5). A burn rate of 1 spends the whole budget in
exactly one window.

| Alert | Severity | Fires when the error ratio is above |
| --- | --- | --- |
| `SLOErrorBudgetBurnFast` | critical (page) | 14.4x the budget over 1h and 5m, or 6x over 6h and 30m |
| `SLOErrorBudgetBurnSlow` | warning (ticket) | 3x over 1d and 2h, or 1x over 3d and 6h |

The long window makes an alert significant; the short one lets it stop soon
after the problem is fixed. Without the Prometheus Operator, the SLO reports
`Ready=False` with reason `PrometheusOperatorMissing` and is retried every 5
minutes.

The demo app's 99.5 % SLO is declared this way when the operator is installed
(`charts/demo-app/templates/slo.yaml`).

### Try the fast-burn alert

With the demo app and kube-prometheus-stack running, switch a pod into
failure mode (it serves 5xx on `/` until Kubernetes restarts it), send
traffic, and watch `SLOErrorBudgetBurnFast` go Pending, then Firing, in
Prometheus after about 2 minutes:

```console
kubectl -n neuroops port-forward svc/neuroops-api 8080:80 &
curl -s localhost:8080/fail
while true; do curl -s -o /dev/null localhost:8080/; sleep 0.1; done
```
