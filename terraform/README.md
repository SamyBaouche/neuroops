# Terraform

```
terraform/
├── bootstrap/      S3 bucket for remote state (local state, run once)
├── envs/
│   ├── global/     always on, about 0 USD: budget, ECR, GitHub OIDC roles
│   └── demo/       ephemeral, about 0.14 USD/h: VPC + EKS, created and destroyed on demand
└── modules/
    ├── network/    VPC on 2 AZs, no NAT gateway
    ├── eks/        EKS (latest standard-support version), Spot ARM node group
    ├── addons/     EKS add-ons: VPC CNI, CoreDNS, kube-proxy, Pod Identity agent, metrics-server
    └── iam/        GitHub Actions OIDC provider and least-privilege roles
```

Everything runs from the repo root with make, using your current AWS CLI
credentials:

| Command | What it does |
| --- | --- |
| `make tf-bootstrap` | Create the state bucket `neuroops-tfstate-<account-id>` (once) |
| `make tf-global BUDGET_EMAIL=you@example.com` | Budget alerts, ECR `neuroops`, GitHub OIDC roles |
| `make up` | Create the demo VPC + EKS cluster and write your kubeconfig |
| `make down` | Destroy the demo cluster: nothing billable left |
| `make kubeconfig` | Point kubectl at the demo cluster |

State is in S3 with native locking (`use_lockfile = true`, Terraform 1.10+), so
no DynamoDB table is needed. Costs and design choices: [docs/aws-costs.md](../docs/aws-costs.md)
and [docs/adr](../docs/adr).
