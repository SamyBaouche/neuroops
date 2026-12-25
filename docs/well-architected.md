# Well-Architected review

A self-review of the demo environment against the six pillars of the
[AWS Well-Architected Framework](https://docs.aws.amazon.com/wellarchitected/latest/framework/welcome.html),
done on 2026-12-25 by reading the code of this repository. It is not an AWS audit.

The environment is short-lived and has a 60 USD budget. Some gaps are choices, others are
work to do: the last column says which.

| Pillar | Summary |
| --- | --- |
| [Operational excellence](#operational-excellence) | Strong: everything is code, practiced with a game day |
| [Security](#security) | Good access control, weak audit trail |
| [Reliability](#reliability) | Fit for a demo, not for users |
| [Performance efficiency](#performance-efficiency) | Right size, not load-tested on AWS |
| [Cost optimization](#cost-optimization) | Strong: the strictest constraint of the project |
| [Sustainability](#sustainability) | Good, mostly thanks to the cost rules |

## Operational excellence

**In place**

- All infrastructure is Terraform, everything in the cluster comes from Git through Argo CD.
- Small changes: each merge deploys to staging, prod moves by an approved promotion.
- [Runbooks](runbooks/README.md), an [error budget policy](error-budget-policy.md), and a
  [game day](gameday/report-2026-12-24.md) run on EKS: 4 failures out of 4 detected. It also found
  three defects in our own dashboards.
- The four DORA metrics are measured from the pipeline.

| Gap | Risk | Plan |
| --- | --- | --- |
| One maintainer, no on-call | An alert at night waits | Accepted for a demo |
| MTTR is not measured yet, by hand or with NeuroOps | No proof that it helps | #32 |

## Security

**In place**

- No long-lived AWS key: GitHub uses OIDC, pods use Pod Identity, one role per job.
- The Kubernetes API accepts one IP address. No load balancer, no inbound rule from the internet.
- Images are scanned, signed and checked at admission. Secrets never enter Git or the
  Terraform state.
- The operator runs as non-root with a read-only filesystem, and cannot write to workloads.

| Gap | Risk | Plan |
| --- | --- | --- |
| **`main` is not a protected branch** | Whoever can push can deploy, without review | [Threat model](threat-model.md#t1-the-github-token-is-stolen), first fix to make |
| No CloudTrail trail, GuardDuty or VPC flow logs | An intrusion would be hard to investigate | #45 |
| EKS control plane logs are off | Same, for the Kubernetes API | #45 |
| No NetworkPolicy between namespaces | A compromised pod can reach all the others | To do with the production profile, #46 |
| Demo and everything else share one AWS account | One mistake can reach all resources | #44 |

## Reliability

**In place**

- Nodes and subnets in two AZs. Several Spot instance types, so that one shortage does not stop the cluster.
- Self-healing at three levels: probes, Argo CD self-heal, NeuroOps.
- Prod releases are canaries that roll back when the error ratio goes above 5%.
- Incident reports are kept in S3 for 30 days, outside the cluster.
- The state bucket is versioned and cannot be destroyed by Terraform.
- The whole environment is rebuilt from nothing in about 14 minutes, plus the sync. It is done regularly,
  because the cluster is deleted every night.

| Gap | Risk | Plan |
| --- | --- | --- |
| All nodes are Spot | AWS can take both in the same hour | On-demand base in the production profile, #46 |
| Prometheus and Loki write on node disks | Metrics and logs are lost with the node | Accepted: durable storage in #46 |
| No backup of cluster state | None today: Git and Secrets Manager hold everything | #74 when there is state |
| Open incidents and the AI budget are kept in memory | A restart of the operator forgets them | Accepted: no safety impact, MTTR samples are lost |
| One replica of the operator | Up to a few minutes without detection | Accepted: leader election is ready for a second one |

## Performance efficiency

**In place**

- ARM (Graviton) images and nodes. Requests and limits on the demo app and the operator.
- HPA on the demo app: 1 to 3 pods in staging, 4 to 8 in prod.
- Karpenter adds a Spot node when pods do not fit, within a limit of 6 vCPU, and removes it afterwards.
- VPC CNI prefix delegation: 110 pods per node. The first sizing allowed 8, and the
  install failed on it.

| Gap | Risk | Plan |
| --- | --- | --- |
| Load tests ran on a laptop, not on EKS | The real limits on AWS are unknown | #32 measures availability on EKS |
| AI requests are sent one at a time | A slow answer delays the next incident by up to 30 s | Accepted at this volume |

## Cost optimization

**In place**

- Budget alerts at 5, 15 and 25 USD, a kill switch at 35 USD, a job that deletes the cluster every night.
- About 0.16 USD per hour, about 1 USD per month between sessions.
- Spot, ARM, no NAT gateway, no load balancer, no extended support.
- AI: a rule goes first, then one request per incident, with a monthly cap.

| Gap | Risk | Plan |
| --- | --- | --- |
| OpenCost uses fixed prices | The numbers drift when the node type or the Spot price changes | Accepted: the bill is the reference |
| The kill switch deletes EKS clusters and EC2 instances only | Another forgotten resource would keep costing | Budget alerts still fire |
| Billing data arrives with up to a day of delay | Spend can pass the threshold before the switch | Threshold at 35 for 60 USD of credits |

## Sustainability

**In place**

- Nothing runs between sessions: a cluster used 20 hours a month exists 20 hours a month.
- Graviton processors, small nodes, short retention for logs and metrics.
- A small hosted model instead of a GPU that would wait for incidents.

| Gap | Risk | Plan |
| --- | --- | --- |
| Requests are not tuned from real usage | Some reserved CPU and memory is never used | OpenCost, #73 |

## What to fix first

1. Protect `main` (free, a few minutes, and the largest reduction of risk).
2. CloudTrail and EKS audit logs (#45).
3. Measure MTTR on EKS (#32): the project must prove its main claim.
