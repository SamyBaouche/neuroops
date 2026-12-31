# NeuroOps

**A Kubernetes operator that finds why a workload broke, explains it, and opens the pull request that fixes it.**

[![Operator CI](https://github.com/SamyBaouche/neuroops/actions/workflows/operator-ci.yml/badge.svg)](https://github.com/SamyBaouche/neuroops/actions/workflows/operator-ci.yml)
[![Release](https://img.shields.io/github/v/release/SamyBaouche/neuroops)](https://github.com/SamyBaouche/neuroops/releases)
[![License](https://img.shields.io/github/license/SamyBaouche/neuroops)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-website-1976d2)](https://samybaouche.github.io/neuroops/)

A pod crashes at 3 AM. The alert says *what* is down. Someone still has to read the events, the logs and the last change, find
the cause, and write the fix. NeuroOps does this part and stops there: **a human reviews and merges.**

![Recording of the CLI on EKS: the commands, the checks, a broken readiness probe diagnosed by the AI and repaired, then the live view](docs/images/demo.gif)

*Recorded on EKS by [a script](docs/demo.tape), with a test app. The 45 seconds Kubernetes takes to call a rollout stuck are cut. `demo` applies the fix
itself; on a real app, NeuroOps opens a pull request, like [#132](https://github.com/SamyBaouche/neuroops/pull/132).*

## How it works

```mermaid
flowchart LR
  pod[A workload fails] --> detect[Detect]
  detect --> rule{Does a rule<br/>know the fix?}
  rule -->|yes| guard[Guardrails]
  rule -->|no| ai[AI diagnosis] --> guard
  guard --> pr[Pull request]
  pr --> human[Human review]
  human --> argo[Argo CD deploys]
  argo --> pod
```

| It detects | It proposes |
| --- | --- |
| OOMKilled | A higher memory limit, below the cap of the policy |
| ImagePullBackOff | The closest existing tag, when it is a typo |
| CrashLoopBackOff, stuck rollout | The image and resources of the previous revision |
| Missing Secret or ConfigMap | A diagnosis: only you can create it |
| What no rule covers, such as a wrong probe | With the AI on: the cause, the steps, and a change when it is sure enough |

**Safe by default**

- Read-only on your workloads. The only way to change something is a pull request.
- `dry-run` until you ask for pull requests. Caps on memory and replicas, three pull requests per hour, excluded namespaces.
- The AI is optional and off by default. It has no access to the cluster, its answer goes through an allowlist, and logs are
  redacted first. [How it is contained](docs/ai-advisor.md).

## Try it in 5 minutes, for free

You need Docker, [kind](https://kind.sigs.k8s.io/), `kubectl` and Helm.

```bash
kind create cluster --name neuroops-try
helm install neuroops oci://ghcr.io/samybaouche/charts/neuroops -n neuroops-system --create-namespace --wait

# an app that needs more memory than its limit
kubectl apply -f https://raw.githubusercontent.com/SamyBaouche/neuroops/main/examples/oom-quickstart.yaml
kubectl get events -n oom-demo --field-selector reason=NeuroOpsRemediationPlanned -w
```

After a few seconds, an event says which memory limit NeuroOps would set. To watch your own namespace:
`kubectl label namespace <name> neuroops.io/enabled=true`. To clean up: `kind delete cluster --name neuroops-try`.

### The CLI

macOS and Linux, Intel or ARM:

```bash
curl -fsSL https://raw.githubusercontent.com/SamyBaouche/neuroops/main/scripts/install.sh | sh
```

Windows, in PowerShell:

```powershell
irm https://raw.githubusercontent.com/SamyBaouche/neuroops/main/scripts/install.ps1 | iex
```

Both check the SHA-256 of the download, and [CI runs them](.github/workflows/install.yml) on the three systems. Or, with
[krew](https://krew.sigs.k8s.io/):

```bash
kubectl krew install --manifest-url=https://github.com/SamyBaouche/neuroops/releases/latest/download/neuroops.yaml
```

The operator does the work, inside the cluster. The CLI shows it, on your computer:

| Command | What it does |
| --- | --- |
| `kubectl neuroops` | Lists every command |
| `kubectl neuroops doctor` | Checks that the operator is ready |
| `kubectl neuroops demo` | Breaks a test app, and repairs it |
| `kubectl neuroops tui` | Live view. `o` opens the pull request of the selected incident |
| `kubectl neuroops incidents -A`, then `explain <id>` | The list of failures, then the cause and the fix of one |
| `kubectl neuroops incidents --since 30m -o json` | Incidents last seen in the past 30 minutes, with their full history |

There is no `fix` command on purpose: a repair made directly in the cluster would not be in Git, and Argo CD would undo it.

![The home screen of kubectl neuroops: the logo in blue, and every command](docs/images/cli-home.svg)

## Use it on your own app

Your app must be a Deployment, installed with a Helm chart, and deployed from GitHub by Argo CD or another GitOps tool.

**Once: install the operator.** Say which repository and which values file it may edit, in `neuroops.yaml`:

```yaml
policy:
  mode: pr                  # dry-run, the default, only explains
  gitops:
    repository: acme/infra
    baseBranch: main
    valuesPath: charts/shop/values.yaml
    tokenSecretRef: { name: neuroops-github, key: token }
```

```bash
helm install neuroops oci://ghcr.io/samybaouche/charts/neuroops -n neuroops-system --create-namespace -f neuroops.yaml

# a GitHub token that may write contents and pull requests, on this repository only
kubectl create secret generic neuroops-github -n neuroops-system --from-literal=token=<token>

# the namespaces to watch
kubectl label namespace shop neuroops.io/enabled=true
```

**The day a pod breaks**, you have nothing to run:

1. NeuroOps sees the failure, finds the cause and opens a pull request.
2. You get the notification of GitHub, and a Slack message if you turned it on.
3. You read the cause and the change, in the pull request or in `kubectl neuroops tui`, and you merge.
4. Argo CD deploys the fix.

Several apps? Give each Deployment its own file with the annotation `neuroops.io/values-path`.
All the settings, Slack and the AI included: [chart values](charts/neuroops/values.yaml), [AI advisor](docs/ai-advisor.md).

## On AWS

[![NeuroOps on AWS: GitHub Actions, ECR, EKS with Argo CD, Bedrock or a self-hosted model on a GPU, Secrets Manager, S3 and the cost controls](docs/architecture/aws-architecture.png)](docs/architecture/README.md)

A complete platform around the operator: EKS on Spot ARM nodes, Argo CD, signed images checked at admission, canary releases,
Prometheus, Loki and Tempo, DORA metrics. About **0.16 USD per hour**, created and destroyed by one command.

```bash
make tf-bootstrap                                # once: Terraform state
make tf-global BUDGET_EMAIL=you@example.com      # once: budget alerts, kill switch, registry
make up                                          # the cluster, about 15 minutes
make down                                        # nothing left to pay by the hour
```

**Data that may not leave the cluster?** Run the model yourself. vLLM starts on a GPU when an incident needs it, and the GPU goes away after
the last one: KEDA counts the waiting incidents, Karpenter adds and removes the node. About 1 USD per hour, only while it is on.

```bash
make gpu-on                                      # installs it, with no GPU running
make gpu-bench                                   # starts it, measures it, stops it
```

[How it works, and the CPU version](docs/ai-advisor.md) · [why the incident waits, not the request](docs/adr/0010-self-hosted-model-from-zero.md)

The names of the account and the repository are in the configuration: read [terraform/README.md](terraform/README.md) first.

| Why it is built this way | |
| --- | --- |
| [Architecture](docs/architecture/README.md) | Diagram, choices and trade-offs, what production would change |
| [Decision records](docs/adr/README.md) | EKS or ECS, pull requests or patches, Bedrock or a GPU, and when each choice would be wrong |
| [Well-Architected review](docs/well-architected.md) | The six pillars, with the known gaps |
| [Threat model](docs/threat-model.md) | Seven threats, what stops them and what does not |
| [Cost model](docs/aws-costs.md) | Demo, idle and production |

## What was measured

| On EKS | Result |
| --- | --- |
| Injected failures detected | 4 of 4, in 3 to 48 s ([game day](docs/gameday/report-2026-12-24.md)) |
| Recorded incidents diagnosed by the AI | 7 of 7, for 0.0008 USD each, with Amazon Nova 2 Lite ([evaluation](docs/ai-eval.md)) |
| The same incidents on a small local model | 4 of 7. It obeyed a prompt injection, and the memory cap is what stops that change ([details](docs/results.md#the-same-incidents-on-a-local-model)) |
| The same incidents on a self-hosted 14B model, on a GPU started from zero | 7 of 7. Ready after 450 s, then 367 tokens/s with 16 incidents at once ([details](docs/results.md#the-same-incidents-on-a-gpu-in-the-cluster)) |
| Broken release repaired with NeuroOps | 129 s and 214 s, of which 24 s and 111 s until a human merged the pull request |
| The same kind of failure repaired by hand | 256 s, with the commands to run given |
| Requests lost during these repairs | 0 of 2914 |
| Cluster created from nothing | 14 min 15 s |
| Delivery | 45 deployments in 7 days, 2% failed, 29 min from the first commit to the deployment |

How each number was obtained, and its limits: [docs/results.md](docs/results.md).

## Compared with other tools

| | NeuroOps | [K8sGPT](https://github.com/k8sgpt-ai/k8sgpt) | [Robusta](https://github.com/robusta-dev/robusta) and [HolmesGPT](https://github.com/HolmesGPT/holmesgpt) |
| --- | --- | --- | --- |
| Main idea | From failure to a reviewed fix in Git | Scan a cluster and explain its problems | Enrich alerts, and investigate them with an AI agent |
| Works without AI | Yes, rules come first | Yes, analyzers without explanations | Robusta yes, HolmesGPT no |
| Fixes | Pull request, with guardrails | Automatic remediation in its operator | Remediation actions and playbooks; HolmesGPT can also open pull requests |
| Scope | 5 failures, Deployments, GitHub | Many resource types and AI providers | Kubernetes and many other data sources |
| Maturity | Young, one maintainer | CNCF project, large community | Widely used, HolmesGPT is a CNCF project |

Choose K8sGPT to understand a whole cluster, or HolmesGPT to investigate alerts across many systems. NeuroOps is narrower: it is for
teams that use GitOps and want each fix to be small, limited and reviewed.

## Limitations

- Young project, run on demo clusters and never in production.
- Fixes only Deployments, in Helm values, on GitHub.
- The AI was evaluated on 7 incidents written by the author. This catches regressions, it does not prove accuracy.
- `main` is not a protected branch yet: see the [threat model](docs/threat-model.md).

Next: [roadmap](docs/roadmap.md).

## Contributing

You do not need an AWS account. Start with [your first remediator in 30 minutes](docs/write-a-remediator.md), then
[CONTRIBUTING.md](CONTRIBUTING.md). Security problems: [SECURITY.md](SECURITY.md).

| Path | Content |
| --- | --- |
| `cmd/`, `internal/`, `pkg/`, `api/` | The operator, the CLI and the DORA exporter, in Go |
| `charts/`, `config/` | Helm charts, and the generated manifests |
| `terraform/`, `argocd/`, `monitoring/` | The AWS platform and everything that runs on it |
| `examples/`, `scripts/`, `test/` | Failures to try, the [demo app](docs/demo-app.md), measurements, end-to-end tests |

Every folder is explained in [where to find what](docs/code-map.md).

## Author

[Samy Baouche](https://github.com/SamyBaouche), software engineering student at Concordia University, Montreal.
[LinkedIn](https://www.linkedin.com/in/samybaouche). [Apache 2.0](LICENSE).
