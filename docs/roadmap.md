# Roadmap

NeuroOps is built in small sprints. This page says what comes next and, as important, what does not.

## v1.0: detect, explain, propose

- Five failures detected; fixes proposed as pull requests, within a policy
- Optional AI advisor for the failures no rule can fix
- `kubectl neuroops`, Helm chart, signed images
- Reference architecture on AWS, with measured results

## v1.1: after the launch

**Operator**

| Topic | Issue |
| --- | --- |
| New failures to diagnose | [good first issues](https://github.com/SamyBaouche/neuroops/issues?q=is%3Aissue%20is%3Aopen%20label%3A%22good%20first%20issue%22) |
| GitLab merge requests | [#116](https://github.com/SamyBaouche/neuroops/issues/116) |
| Documented and tested setup with Flux | [#117](https://github.com/SamyBaouche/neuroops/issues/117) |
| Right-sizing: pull requests that lower unused CPU and memory | [#118](https://github.com/SamyBaouche/neuroops/issues/118) |
| Failures of GPU and model-serving workloads (vLLM) | [#119](https://github.com/SamyBaouche/neuroops/issues/119) |

**AWS**

| Topic | Issue |
| --- | --- |
| Serverless incident pipeline | [#43](https://github.com/SamyBaouche/neuroops/issues/43) |
| Several accounts with AWS Organizations | [#44](https://github.com/SamyBaouche/neuroops/issues/44) |
| CloudTrail, KMS, GuardDuty | [#45](https://github.com/SamyBaouche/neuroops/issues/45) |
| Production profile in Terraform | [#46](https://github.com/SamyBaouche/neuroops/issues/46) |
| Cost per namespace from the billing export | [#47](https://github.com/SamyBaouche/neuroops/issues/47) |
| Backups and restore tests | [#74](https://github.com/SamyBaouche/neuroops/issues/74) |

## Not planned

- **An AI that acts alone on the cluster.** It advises, a human decides
  ([ADR 0004](adr/0004-ai-advisor-not-actor.md)).
- **A hosted service.** NeuroOps runs in your cluster.
- **Replacing Prometheus or your alerts.** NeuroOps starts where the alert ends.

An idea? Open a [feature request](https://github.com/SamyBaouche/neuroops/issues/new/choose).
