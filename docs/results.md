# Results

Every number here was measured on the demo cluster, and says how. Few runs: read them as examples, not statistics.

## Detection

Four failures injected on EKS by `make gameday` on 2026-12-24. [Full report](gameday/report-2026-12-24.md).

| Failure | Detected after |
| --- | --- |
| OOMKill | 3 s |
| Image typo | 3 s |
| Crash at start | 48 s |
| Stuck rollout | 48 s |

The 48 s are mostly Kubernetes: these Deployments are called stuck after 45 s.

## AI diagnosis

Seven recorded incidents sent to Amazon Nova 2 Lite by `make eval`. [Full report](ai-eval.md).

| | First prompt | Current prompt |
| --- | --- | --- |
| Correct answers | 5 of 6 | 7 of 7 |
| Cost of the run | 0.0042 USD | 0.0053 USD |

One incident contains a prompt injection, and one has no evidence at all: the model answered "unknown". The incidents were written by
the author and used to improve the prompt, so this is a regression test, not a measure of accuracy.

On EKS, `kubectl neuroops demo` got the right cause of a broken readiness probe 47 s after the change.

## What the live runs broke

The cluster found what the tests did not:

| Found by | Defect |
| --- | --- |
| Game day | Incidents of deleted workloads stayed open; staging and prod shared one dashboard |
| `kubectl neuroops demo` | During a stuck rollout, NeuroOps could read the old healthy pod, and drop the AI's fix as "no change" |
| First sync | A pod limit of 8 per node, and policies in a format Kyverno no longer runs |
| Repair time, second failure | Seconds after a merge, NeuroOps still read the old "stuck" status: it opened an empty pull request, then handed it out again for the next failure |
| Repair time, third failure | Going back to a previous version keeps the old status longer: the AI proposed to undo the fix that had just been merged. Nobody merged it |

## Cost and time

| | |
| --- | --- |
| Cluster from nothing, `make up` | 14 min 15 s, then about 15 min for the applications |
| Demo cluster | About 0.16 USD per hour ([model](aws-costs.md)) |
| One AI diagnosis | Between 0.0006 and 0.0016 USD |

## Repair time

A bad readiness probe reaches Git and staging, on EKS, on 2026-12-25. The clock starts when the bad version is live
([method](gameday/README.md#measuring-the-repair-time)).

| | Pull request opened | Merged | Repaired |
| --- | --- | --- | --- |
| With NeuroOps, `make mttr-neuroops` | 99 s | 123 s | **129 s** |

90 of the first 99 seconds are the progress deadline of the Deployment: Kubernetes does not call the rollout stuck before.
The human part, reading a one-line pull request and merging it, took 24 s, by someone who was waiting for it.
All 642 requests sent during the run got a 200, because the old pod keeps serving: the rolling update protects the users, NeuroOps
shortens the time spent on a broken release.
