# Runbook: CrashLoopBackOff

**Signal**: pod `CrashLoopBackOff` after 3+ restarts; NeuroOps event `[crashloop]` with the current and previous images.

## 1. Confirm (2 min)
```bash
kubectl neuroops explain <workload>
kubectl logs -n <ns> <pod> --previous
kubectl rollout history deploy/<name> -n <ns>
```
Did it start right after a deploy? Then the new version is the suspect.

## 2. Mitigate
- **Started with a new image**: merge the NeuroOps pull request (back to the previous image). In prod the canary normally stops this before 100%.
- **Config or Secret change**: fix it in Git (`values-*.yaml`, Secrets Manager); a rollback of the image will not help.
- **Dependency down** (database, API): the crash is a symptom; follow that service's runbook.

## 3. Verify
`kubectl rollout status deploy/<name> -n <ns>`, error ratio back under the SLO.

## 4. Follow-up
Postmortem if the error budget burned more than 10%: why did CI and the canary let it through?
