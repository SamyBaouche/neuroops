# ADR 0010: A self-hosted model that starts from zero

- Status: accepted
- Date: 2026-12-29

## Context

[ADR 0007](0007-bedrock-not-self-hosted-model.md) chose Bedrock, and said when this would be wrong: data that may not leave the
cluster. A small model on a laptop answered 4 recorded incidents out of 7 and obeyed a prompt injection. A larger one needs a GPU,
which costs about 1 USD per hour on-demand and is idle almost all the time: incidents are rare.

## Options

| | GPU always on | Scale to zero, the request waits | Scale to zero, the incident waits |
| --- | --- | --- | --- |
| Cost with no incident | About 730 USD per month | 0 | 0 |
| First diagnosis | Seconds | Minutes | Minutes |
| Extra component | None | KEDA and its HTTP proxy | KEDA |
| What the operator does meanwhile | | Blocked on one request | Goes on with the other incidents |

## Decision

**The incident waits, not the request.** NeuroOps reports the failure at once, without the AI. It counts the incidents that need a
diagnosis in a metric. KEDA reads it and starts vLLM, Karpenter adds the GPU node. NeuroOps asks again every 20 seconds, and
reports a second time with the diagnosis.

- **vLLM**, through the OpenAI API: the same backend works with any compatible server.
- **Only when it matters.** A failure that a rule can fix never starts a GPU.
- **One GPU at most**, a limit of the Karpenter NodePool. Spot first.
- **Bedrock stays the default.** This is an option (`make gpu-on`).

## Consequences

- The operator still does not scale anything itself: it publishes a number, KEDA acts.
- The first diagnosis takes minutes. For a few incidents a day this is acceptable, for a busy cluster it is not.
- Each start downloads the image and the model again, about 20 GB. A copy of the model in S3, or a disk snapshot, would be faster.
- The API of the model has no password: any pod of the cluster can call it. Use `ai.openaiKeySecret` and a network policy on a
  shared cluster.
- The answer must follow a JSON schema that the server enforces. This removes invalid answers, not wrong ones.

## When this choice would be wrong

With incidents all day long, keep one server on. Without a data rule, Bedrock is cheaper and has nothing to operate.
