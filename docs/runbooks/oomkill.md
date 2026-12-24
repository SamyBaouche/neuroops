# Runbook: OOMKilled

**Signal**: container restarts with `Last State: Terminated, Reason: OOMKilled`; NeuroOps event `[oomkill]`; Slack alert.

## 1. Confirm (2 min)
```bash
kubectl neuroops incidents -n <ns>
kubectl describe pod -n <ns> <pod> | grep -A3 "Last State"
kubectl top pod -n <ns> --containers
```
Compare the usage just before the kill with `resources.limits.memory`.

## 2. Mitigate
- **Normal load, limit too low**: merge the NeuroOps pull request (limit +50%, capped by the policy's `maxMemory`). Argo CD deploys it.
- **Memory grows without bound** (leak, `/oom` in the demo): a higher limit only delays the next kill. Roll back to the previous image (`kubectl argo rollouts undo` in prod, revert the values PR in staging).

## 3. Verify
Pods `Ready`, restart count stable for 10 minutes, no `SLOErrorBudgetBurnFast`.

## 4. Follow-up
Open an issue with the memory graph (Grafana > NeuroOps / demo app). If it was a leak, add a memory regression test.
