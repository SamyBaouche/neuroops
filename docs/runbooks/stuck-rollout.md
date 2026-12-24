# Runbook: stuck rollout (ProgressDeadlineExceeded)

**Signal**: Deployment condition `Progressing=False, Reason=ProgressDeadlineExceeded`; new pods never `Ready`; NeuroOps event `[rollout]` with the diff between the last two revisions.

## 1. Confirm (2 min)
```bash
kubectl neuroops explain <workload>
kubectl rollout status deploy/<name> -n <ns>
kubectl get pods -n <ns> -l app=<name>     # Pending? Running but not Ready?
```

## 2. Mitigate
- **Running but not Ready** (probe path, port, slow start): merge the NeuroOps pull request (previous image and resources), then fix the probe in Git.
- **Pending** (requests too large for the nodes): the PR restores the previous requests; on EKS, Karpenter or a bigger node type is the longer-term answer.
- The old ReplicaSet still serves traffic: no outage yet, but the next node drain can cause one. Do not wait.

## 3. Verify
`kubectl rollout status` completes; one ReplicaSet with all pods Ready.

## 4. Follow-up
If the probe was wrong, add the change to the chart tests (`helm template` in CI).
