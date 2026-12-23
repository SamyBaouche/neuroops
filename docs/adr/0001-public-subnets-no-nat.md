# ADR 0001: Public subnets and no NAT gateway for the demo cluster

- Status: accepted
- Date: 2026-12-22

## Context

The AWS budget is 60 USD of credits. A NAT gateway costs about 0.045 USD/h
(about 33 USD/month) plus data processing, per AZ. Nodes in private subnets
need one to pull images and reach the EKS API, so a single NAT gateway would
cost more than the whole cluster runs per hour.

## Decision

Demo nodes run in **public subnets** with public IPv4 addresses. The VPC
still has two private subnets, empty, so production can move nodes there
without changing the CIDR plan.

Mitigations:

- The EKS API endpoint is public but limited to the admin's IP (`/32`, set
  by `make up`), with private access enabled for the nodes.
- No security group opens anything to `0.0.0.0/0`. Nodes use the EKS cluster
  security group; the VPC default security group has no rules.
- No load balancer: services are reached with `kubectl port-forward`.
- S3 traffic (ECR image layers) goes through a free gateway endpoint.
- The cluster is ephemeral: `make down` destroys it after each session.

## Consequences

Nodes are reachable from the internet on any port the cluster security
group opens, which is only node-to-node and control-plane traffic. Each node
pays for a public IPv4 address (0.005 USD/h).

## What production would do

- Nodes in private subnets, one NAT gateway per AZ (or IPv6 with an
  egress-only internet gateway).
- VPC interface endpoints for ECR, STS and CloudWatch to cut NAT traffic.
- Private-only EKS API endpoint, reached through a VPN or SSM.
- Ingress through an ALB with AWS WAF.
