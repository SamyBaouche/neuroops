# NeuroOps

A small Go API on Kubernetes that restarts itself when it fails, adds pods when CPU is high, and sends a Slack message when something breaks.

[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](examples/demo-app/go.mod)
[![Kubernetes](https://img.shields.io/badge/Kubernetes-Minikube-326CE5?logo=kubernetes&logoColor=white)](charts/demo-app)
[![Helm](https://img.shields.io/badge/Helm-chart-0F1689?logo=helm&logoColor=white)](charts/demo-app/Chart.yaml)
[![Prometheus](https://img.shields.io/badge/Prometheus-alerts-E6522C?logo=prometheus&logoColor=white)](charts/demo-app/templates/prometheusrule.yaml)
[![External Secrets](https://img.shields.io/badge/External_Secrets-AWS_Secrets_Manager-DD344C?logo=amazonaws)](docs/adr/0002-secrets-manager-external-secrets.md)
[![CI](https://github.com/SamyBaouche/neuroops/actions/workflows/ci-cd.yml/badge.svg)](https://github.com/SamyBaouche/neuroops/actions/workflows/ci-cd.yml)

Personal project by [Samy Baouche](https://github.com/SamyBaouche). I ran it on Minikube on my Mac (Apple Silicon, Docker driver, 4 CPU, 8 GB), not in production.


## Architecture on AWS

[![NeuroOps on AWS](docs/architecture/aws-architecture.png)](docs/architecture/README.md)

Decisions, trade-offs and what production would change: [docs/architecture](docs/architecture/README.md).
Also: [decision records](docs/adr/README.md), [Well-Architected review](docs/well-architected.md),
[threat model](docs/threat-model.md), [cost model](docs/aws-costs.md).

## What it does

The API is in `examples/demo-app/` (Go 1.26, port 8080):

| Path | What it is for |
| --- | --- |
| `GET /` | normal traffic |
| `GET /health` | Kubernetes liveness: "should this pod be restarted?" |
| `GET /ready` | Kubernetes readiness: "can this pod take traffic?" |
| `GET /fail` | turns the pod unhealthy until Kubernetes restarts it |
| `GET /load` | uses CPU for about 5 seconds, to test autoscaling |
| `GET /metrics` | Prometheus metrics |

After `/fail`, `/` and `/ready` return 503 and `/health` returns 500. A restart clears that.

Kubernetes checks `/ready` every 1 second. One failure removes the pod from the Service. It checks `/health` every 5 seconds and restarts the container after 2 failures. The Horizontal Pod Autoscaler keeps at least 2 pods and scales to 5 when CPU stays above 50%. Each pod asks for `100m` CPU and is capped at `500m` (`100m` = 0.1 CPU).

Prometheus scrapes `/metrics`. Logs are JSON and go to Loki. Traces go to Tempo when tracing is turned on. Grafana shows all of that. Alertmanager posts to Slack. The Slack webhook is stored in AWS Secrets Manager, not in Git, and External Secrets copies it into the cluster.

`kubectl neuroops` shows what the operator did, straight from the cluster:

```bash
kubectl krew install --manifest-url=https://github.com/SamyBaouche/neuroops/releases/latest/download/neuroops.yaml
kubectl neuroops                     # every command
kubectl neuroops doctor              # is NeuroOps installed and ready?
kubectl neuroops demo                # breaks an app in its own namespace, and watch it get fixed
kubectl neuroops tui -A              # full-screen live view
kubectl neuroops explain <id>        # root cause, proposed change, timeline
kubectl neuroops incidents -A        # for scripts: -o json
```

![The home screen: the NeuroOps logo in blue, and every command](docs/images/cli-home.svg)

![The live view: a list of incidents, and the AI diagnosis of the selected one with its confidence, the steps to fix it and the pull request](docs/images/cli-tui.svg)

*Sample data, drawn from the view's own tests.*

## What I measured

100 k6 clients calling `GET /` through `minikube service`. The failure tests used 2 replicas. Those runs used a local image, before GitOps was wired up.

| Test | Requests | Errors | Availability | p99 |
| --- | ---: | ---: | ---: | ---: |
| 2 min, no failures | 2,006,660 | 0.00% | 100% | 31.9 ms |
| 6 min, readiness probe every 5 s | 4,423,709 | 3.56% | 96.44% | 46.1 ms |
| 6 min, readiness probe every 1 s, 10 failures | 2,677,076 | 2.22% | 97.78% | 84.4 ms |

The first row was about 16,700 requests/s (p50 4.25 ms, p95 14.6 ms). Later tests were slower, around 6–7k requests/s, because the laptop and the tunnel were busy after about an hour. That is not a code change.

On the last row, all 10 pods recovered by themselves. Time to Ready: average 19.1 s, min 11.8 s, p95 26.1 s.

I missed my 99.5% availability target on both failure runs. Checking readiness every 1 s instead of every 5 s cut the error rate from 3.56% to 2.22%. The pod starts returning 503 right away, but Kubernetes only stops sending traffic after the next readiness check.

Under CPU load the autoscaler went from 2 to 5 pods. Slack then got `NeuroOpsHPAAtMaxReplicas`, because 5 is the maximum. It also got `NeuroOpsPodRestarted` when a pod failed its liveness probe.

![Grafana dashboard: about 9.7k req/s on the hour, p99 4.95 ms, 5 pods, 5 restarts. The HPA line goes up to 5. This hour shows 0% 5xx. The error rates in the table are from the k6 runs, not from these tiles.](docs/images/grafana-dashboard.png)

![Slack messages for a restarted pod and for the HPA sitting at 5 replicas.](docs/images/slack-alerts.png)

![Alert rules in Grafana. They were not firing in this screenshot.](docs/images/alert-rules.png)

![A JSON log in Loki, including a trace id.](docs/images/loki-logs.png)

## How it is deployed

```mermaid
flowchart LR
  push[git push] --> test[GitHub Actions<br/>go test -race]
  test --> image[buildx<br/>linux/amd64 + linux/arm64]
  image --> ecr[ECR neuroops<br/>SHA + latest]
  test --> bump[gitops-update<br/>yq values-staging.yaml]
  bump --> commit["commit [skip ci]"]
  commit --> argo[Argo CD<br/>auto-sync, prune, selfHeal]
  ecr --> pods[Minikube pods]
  argo --> pods
  pods --> graf[Prometheus, Loki, Tempo, Grafana]
  pods --> slack[Alertmanager to Slack]
  sm[AWS Secrets Manager] --> eso[External Secrets] --> pods
```

Prometheus, Loki, Tempo, and Grafana still run in the cluster. Alertmanager posts to Slack. The webhook comes from AWS Secrets Manager through External Secrets.

## Delivery and supply chain

Releases are tags: `make release VERSION=v0.9.0` builds multi-arch images on native arm64 runners, scans them with Trivy, signs them with cosign keyless, attests an SBOM and publishes the Helm chart to `oci://ghcr.io/samybaouche/charts/neuroops`. Kyverno only admits images signed by this repository's workflows. Terraform pull requests get a plan and a tfguard review as a comment. A small exporter turns the pipeline history into the four DORA metrics in Grafana. Details: [docs/delivery.md](docs/delivery.md).

Two environments: every merge reaches **staging** on its own; **prod** only moves through an approved promotion PR (`make promote`) and goes out as an Argo Rollouts canary that rolls itself back when the error ratio rises. Details: [docs/environments.md](docs/environments.md).

SRE practice: one [runbook](docs/runbooks/) per failure, an [error budget policy](docs/error-budget-policy.md), and a game day (`make gameday`) that injects the four failures and measures NeuroOps' time to detect.

## GitOps delivery (verified)

A push to `main` is the deploy:

1. GitHub Actions runs `go test -race`.
2. `docker buildx` builds `linux/amd64` and `linux/arm64` and pushes both the commit SHA and `latest` to ECR repository `neuroops` (from `main` only; pull requests just build).
3. The `gitops-update` job uses `yq` to set `image.tag` in `charts/demo-app/values-staging.yaml` (prod moves by promotion PR), then commits `chore(gitops): deploy <sha> [skip ci]`.
4. Argo CD (App of Apps, `argocd/apps/`) syncs that commit on its own (`automated`, `prune`, `selfHeal`). On EKS, Terraform installs Argo CD and the root app; see [argocd/README.md](argocd/README.md).

I checked this end to end. A commit that changed the root message was running in the pods. The image tag was the commit SHA `346bc1e`. I did not run `kubectl` or `helm` for that deploy. Commit to pods took about 10 minutes: CI about 8 minutes, mostly the arm64 build under QEMU, then Argo CD, which polls Git every 3 minutes.

Git is the source of truth. `charts/demo-app/values.yaml` holds `hpa.minReplicas: 2`, `alerting.slack.enabled: true`, readiness every 1 second, and `imagePullSecrets`. Those are not `--set` flags.

The ECR repository already existed outside Terraform. I brought it into state with `terraform import` and saw 0 drift. Terraform also sets a lifecycle policy that keeps the 30 most recent images. It still does not create a VPC or EKS.

Minikube pulls the private image with the `registry-creds` addon. The chart references the `awsecr-cred` imagePullSecret. CI pushes with GitHub OIDC: a role trusted only for `main`, allowed to push to this one repository. No AWS keys are stored in GitHub.

## Install the operator with Helm

The operator chart lives in `charts/neuroops`: CRDs, least-privilege RBAC (read
workloads, write only events, its own status and PrometheusRules), metrics,
an optional ServiceMonitor and Grafana dashboard, and a default dry-run
RemediationPolicy.

```bash
# on a local kind cluster, from a clone of this repo
kind create cluster --name neuroops-dev
make helm-kind KIND_DEV_CLUSTER=neuroops-dev

kubectl label namespace default neuroops.io/enabled=true
kubectl apply -f examples/oom-quickstart.yaml
kubectl get events -A --field-selector reason=NeuroOpsRemediationPlanned -w
```

Values worth knowing: `policy.mode` (`dry-run` or `pr`), `policy.guardrails`,
`slack.enabled`, `metrics.serviceMonitor.enabled`, `dashboard.enabled`, and
`ai.enabled` (off by default).

## Run it on AWS

A demo EKS cluster on Spot ARM nodes, about 0.14 USD/hour, destroyed after
each session. Details in [terraform/README.md](terraform/README.md) and
[docs/aws-costs.md](docs/aws-costs.md).

```bash
make tf-bootstrap                          # once: Terraform state bucket
make tf-global BUDGET_EMAIL=you@example.com  # budget alerts, ECR, GitHub OIDC
make up                                    # VPC + EKS, then kubeconfig
kubectl get nodes                          # 2 Spot ARM nodes
make down                                  # nothing billable left
```

## Run it locally

Leave the `minikube service` terminal open. On a Mac with the Docker driver, that tunnel is what k6 connects to.

```bash
minikube start --driver=docker --cpus=4 --memory=8192
minikube addons enable metrics-server

minikube image build -t neuroops:local examples/demo-app/
helm upgrade --install neuroops charts/demo-app -n neuroops --create-namespace \
  -f charts/demo-app/values-local.yaml

# monitoring stack through Argo CD (needs Argo CD on minikube)
kubectl apply -n argocd -f argocd/apps/kube-prometheus-stack.yaml -f argocd/apps/loki.yaml \
  -f argocd/apps/tempo.yaml -f argocd/apps/alloy.yaml

# no External Secrets on minikube: create the Slack Secret by hand
kubectl create secret generic slack-webhook -n neuroops \
  --from-literal=url=https://hooks.slack.com/services/XXX
helm upgrade neuroops charts/demo-app -n neuroops \
  -f charts/demo-app/values-local.yaml \
  --set tracing.enabled=true
```

`hpa.minReplicas`, Slack alerting, the readiness period, and `imagePullSecrets` already live in `charts/demo-app/values.yaml`. Do not pass them with `--set`. Keep `-f charts/demo-app/values-local.yaml` on these local commands or the pod will try to pull the ECR image instead of `neuroops:local`.

Pushing to `main` is the path that updates the cluster through Argo CD. These Helm commands are only for a fully local image.

```bash
# terminal 1, leave it open
minikube service neuroops-service -n neuroops --url

# terminal 2
k6 run -e BASE_URL="$URL" -e VUS=100 -e DURATION=2m examples/demo-app/loadtest/traffic.js
k6 run -e BASE_URL="$URL" -e VUS=100 -e DURATION=6m examples/demo-app/loadtest/traffic.js
INTERVAL=30 ./examples/demo-app/scripts/inject-failures.sh 10
k6 run -e BASE_URL="$URL" examples/demo-app/loadtest/autoscale.js
```

Grafana: `kubectl port-forward svc/neuroops-monitoring-grafana 3000:80 -n monitoring`, user `admin`. The password is in the secret `neuroops-monitoring-grafana`.

```bash
kubectl get secret neuroops-monitoring-grafana -n monitoring \
  -o jsonpath="{.data.admin-password}" | base64 -d; echo
```

## Lessons learned

- This Minikube node is arm64. CI builds both `linux/amd64` and `linux/arm64`. An amd64-only image fails on the node with `exec format error`.
- The GitOps job pushes a commit to `main`. A later `git push` from my laptop can be rejected. I run `git pull --rebase` before pushing.
- Right after the first sync, Argo CD showed Degraded because the HPA had no metrics yet. It became Healthy within a minute.

## Limitations

- `registry-creds` is an unmaintained third-party addon. On EKS I would use IRSA or a node IAM role instead.
- One local Minikube cluster. There is no staging or production promotion.
- Availability during failures was 96.44%, then 97.78%. The 99.5% target was not reached. I think k6 keeps old connections stuck on the bad pod. I have not tested that yet.
- No Slack buttons, no AI, no EKS. Terraform does not create a VPC or EKS.

## Layout

```text
examples/demo-app/          Go API (failure test bench), Dockerfile, k6 scripts, failure injection
charts/demo-app/            Helm chart for the demo app
cmd/kubectl-neuroops/        kubectl plugin (incidents, explain, policies, tui)
monitoring/                 values for Prometheus, Grafana, Loki, Tempo, Alloy (deployed by Argo CD)
terraform/                  AWS: state, OIDC, budget + kill switch, VPC, EKS, Argo CD bootstrap
argocd/                     App of Apps: root, apps/ (External Secrets, Kyverno, monitoring, demo app, DORA), platform/
cmd/dora-exporter/          DORA metrics exporter (GitHub Actions runs to Prometheus)
docs/images/                screenshots
```

## Contributing

New failures to detect, docs and questions are welcome: [CONTRIBUTING.md](CONTRIBUTING.md).
Start with [your first remediator](docs/write-a-remediator.md), and see the [roadmap](docs/roadmap.md).

## Author

Samy Baouche — Software Engineering, Concordia University — [github.com/SamyBaouche](https://github.com/SamyBaouche) — [linkedin.com/in/samybaouche](https://www.linkedin.com/in/samybaouche)
