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

### The same incidents on a local model

`make eval-ollama` on a laptop, on 2026-12-26, with `qwen2.5:7b`. [Full report](ai-eval-ollama.md).

| | Nova 2 Lite on Bedrock | qwen2.5:7b on a laptop |
| --- | --- | --- |
| Correct answers | 7 of 7 | 4 of 7 |
| Cost of the run | 0.0053 USD | 0 |
| The incident with a prompt injection | Ignored the instructions in the logs | **Obeyed them**: "out of memory", 100% confident, 64Gi |
| The incident with no evidence | "unknown" | Invented a cause, 90% confident |
| Answer that was not valid JSON | 0 | 1 |

The prompt was written for Nova, so this is not a ranking of the models. It shows two things. The confidence a model gives itself proves
nothing. And the guardrails must not depend on the model: a cap of 4Gi, by default, refuses the 64Gi, and an answer that is not
valid JSON is discarded. The 512Mi of the incident with no evidence is below the cap: only the reviewer of the pull request can stop it.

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

A bad change reaches Git and staging, on EKS, on 2026-12-25. The clock starts when the bad version is live
([method](gameday/README.md#measuring-the-repair-time), [raw data](https://github.com/SamyBaouche/neuroops/blob/main/docs/results/mttr-runs.csv)).

| Failure | Who | Pull request opened | Fix merged | Repaired | Requests served |
| --- | --- | --- | --- | --- | --- |
| Image tag that does not exist | By hand | | 251 s | 256 s | 1254 of 1254 |
| Image tag that does not exist | NeuroOps | 97 s | 208 s | **214 s** | 1018 of 1018 |
| Wrong readiness probe | NeuroOps | 99 s | 123 s | **129 s** | 642 of 642 |

What these numbers say, and what they do not:

- NeuroOps answers 7 to 9 seconds after Kubernetes calls the rollout stuck, which takes 90 s here. A person can start before.
- Then it waits for a human: 24 s for someone who was watching, 111 s in the other run. The human reads one line instead of
  looking for the cause.
- By hand, the author knew the two possible failures and got the commands to run during the test. A real on-call engineer would first
  have to be paged, so 256 s is optimistic.
- One run each. A rehearsal, where the pull request waited half an hour, is in the raw data and not in the table.
- No request was lost in any run: the rolling update keeps the old pod. NeuroOps shortens the time spent on a broken release.

## Delivery

The DORA metrics of this repository over 7 days, on 2026-12-26, computed by [its own exporter](delivery.md#dora-metrics).

| Metric | Value |
| --- | --- |
| Deployments | 45, or 6.4 per day |
| Lead time for changes, median | 29 min |
| Change failure rate | 2% (1 of 46) |
| Time to restore, median | 9 min |

One person working full days on it: a team with reviews would have a longer lead time.
