# Where to find what

## The operator, in Go

A failing pod goes through these folders, in this order:

| Step | Folder |
| --- | --- |
| Start, configuration | `cmd/main.go` |
| See the failure, apply the guardrails, report | `internal/controller` (`doc.go` explains each file) |
| Find the fix, one folder per failure | `pkg/remediators`, with the interface in `pkg/remediator` |
| Ask the AI when no rule covers it | `pkg/ai` |
| Open the pull request | `pkg/gitops` |
| Tell people, keep a trace | `pkg/notify` (Slack), `pkg/audit` (logs), `pkg/reports` (S3) |

Around it:

| What | Folder |
| --- | --- |
| The command line, `kubectl neuroops` | `cmd/kubectl-neuroops` for the commands, `internal/cli` for what they show |
| The resources you create (policy, SLO) | `api/v1alpha1` |
| SLO alerts, DORA metrics, AWS credentials | `pkg/slo`, `pkg/dora` and `cmd/dora-exporter`, `pkg/awsauth` |
| Tests | Next to each file, and `test/e2e` for a real cluster |

## The platform

| What | Folder |
| --- | --- |
| Helm chart of the operator, of the demo app | `charts/neuroops`, `charts/demo-app` |
| AWS account: budget, kill switch, registry, roles | `terraform/envs/global` |
| AWS cluster, created and destroyed | `terraform/envs/demo`, built from `terraform/modules` |
| What Argo CD installs, one file per application | `argocd/apps`, with the extra resources in `argocd/platform` |
| The AI model on a GPU, off by default | `argocd/optional`, `argocd/platform/self-hosted-ai` |
| Settings of Prometheus, Loki, Tempo and Alloy | `monitoring` |
| CI, releases, documentation site | `.github/workflows` |

## Try and measure

| What | Folder |
| --- | --- |
| Failures to apply on a test cluster | `examples/*-quickstart.yaml` |
| The demo app and its load tests | `examples/demo-app` |
| A remediator to copy | `examples/unschedulable` |
| Game day, repair time, installers | `scripts`, all called by `make` except the installers |

## Written by a tool, do not edit

`config/crd/bases`, `config/rbac/role.yaml` and `api/v1alpha1/zz_generated.deepcopy.go`: run `make manifests generate`.
The CRDs in `charts/neuroops/crds` are copies: run `make helm-sync`. `config/` also installs the operator without Helm, for development
and the end-to-end tests.

`make help` lists every command.
