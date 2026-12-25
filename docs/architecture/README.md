# AWS architecture

![NeuroOps on AWS](aws-architecture.png)

[SVG version](aws-architecture.svg) · drawn by [diagram.py](diagram.py)

One Terraform command (`make up`) creates everything inside the VPC box in
about 14 minutes. `make down`, or the kill switch, deletes it. What stays on
between sessions costs about 1 USD per month.

## The incident path

1. A pod fails in staging. The NeuroOps operator sees it through the Kubernetes API.
2. A rule plans the fix when the failure is known (OOMKill, bad image, stuck rollout).
3. The AI advisor (Amazon Bedrock) receives a redacted summary of the incident
   and returns the root cause, the evidence and the steps to fix it. When no rule
   covers the failure, it can also propose a change.
4. The change goes through the guardrails, then becomes a pull request. A human merges.
5. A JSON report of the incident goes to S3: evidence, decision, diagnosis, pull request. It stays after `make down` (`make reports`).
6. Argo CD deploys the merge. NeuroOps measures the time to recovery.

The AI never touches the cluster: it has no Kubernetes access and no tools. Its
only output is text and values from an allowlist.

## Main decisions

| Decision | Why | Trade-off | More |
| --- | --- | --- | --- |
| EKS, not ECS | The product is a Kubernetes operator | 0.10 USD/h for the control plane | [ADR 0005](../adr/0005-eks-not-ecs.md) |
| Public subnets, no NAT gateway | Saves about 32 USD/month per NAT | Nodes have public IPs, with no inbound rule | [ADR 0001](../adr/0001-public-subnets-no-nat.md) |
| Secrets Manager + External Secrets | Secrets survive `make down`, no keys in the cluster | 0.40 USD per secret per month | [ADR 0002](../adr/0002-secrets-manager-external-secrets.md) |
| Terraform for AWS, Argo CD for the rest | Clear ownership, drift is corrected | Two tools to learn | [ADR 0003](../adr/0003-argocd-bootstrapped-by-terraform.md) |
| Spot ARM nodes | About 70% cheaper than on-demand | A node can disappear with 2 minutes of notice | [Costs](../aws-costs.md) |
| Karpenter on a small base | A third node exists only when pods need it | One more controller to run | [ADR 0009](../adr/0009-karpenter-on-a-small-base.md) |
| Pull requests, not direct patches | Every change is reviewed and can be reverted | Slower than patching the cluster | [ADR 0006](../adr/0006-pull-requests-not-direct-patches.md) |
| Bedrock, not a self-hosted model | No GPU to run, pay per incident | Data leaves the cluster, so it is redacted first | [ADR 0007](../adr/0007-bedrock-not-self-hosted-model.md) |
| Argo CD, not Flux | A UI for the demo, Argo Rollouts for the canary | More memory than Flux | [ADR 0008](../adr/0008-argocd-not-flux.md) |

## Security

- **No AWS access keys.** GitHub Actions uses OIDC, pods use EKS Pod Identity.
- **One role per job.** ECR push is trusted for `main` only. Pull requests get a
  read-only role for `terraform plan`.
- **The API server** accepts a single IP address, the one that ran `make up`.
- **Only signed images** of this project run in its namespaces (cosign, Kyverno).
- **The operator is read-only** on workloads: it writes events, its own status and
  PrometheusRules, never a Deployment.

## What production would change

This is a demo environment, tuned for cost: about 0.16 USD per hour. The production profile
below would cost about 500 USD per month ([cost model](../aws-costs.md#three-ways-to-run-it-per-month)).

| Demo | Production |
| --- | --- |
| 2 AZs, public subnets | 3 AZs, private subnets, one NAT gateway per AZ |
| Access with `kubectl port-forward` | ALB with ACM certificate and WAF |
| Spot nodes only | On-demand base, Spot on top |
| Prometheus and Loki on node disks | Durable storage (EBS, S3) |
| One AWS account | One account per environment, with AWS Organizations and SCPs |

## Read next

- [All decision records](../adr/README.md)
- [Well-Architected review](../well-architected.md): the six pillars, and the known gaps
- [Threat model](../threat-model.md): what could go wrong, and what stops it
- [Cost model](../aws-costs.md)
