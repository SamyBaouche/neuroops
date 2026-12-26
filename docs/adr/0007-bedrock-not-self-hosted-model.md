# ADR 0007: Amazon Bedrock by default, not a self-hosted model

- Status: accepted
- Date: 2026-12-25

## Context

The AI advisor ([ADR 0004](0004-ai-advisor-not-actor.md)) sends one request per incident: a
few thousand tokens, a few times a day at most. The model must be reachable from the
cluster without storing an API key.

## Options

| | Bedrock, Nova 2 Lite | Model on a GPU node | External API with a key |
| --- | --- | --- | --- |
| Cost with no incident | 0 | about 1 USD/h (g5.xlarge) | 0 |
| Cost per incident | about 0.0008 USD (measured) | included | similar |
| Authentication | IAM, Pod Identity | none, in the cluster | a key to store and rotate |
| Data leaves the cluster | Yes, to AWS | No | Yes, to a third party |
| To operate | Nothing | GPU drivers, model server, scaling | Nothing |

## Decision

**Bedrock with Amazon Nova 2 Lite.** The IAM role of the operator may call this one model
and nothing else.

**Ollama** is the second backend, for clusters whose data must stay inside. Both implement the
same Go interface, so the rest of the code does not know which one answers.

### The numbers

`make eval` sent 7 incidents for 0.0053 USD, so 0.00076 USD each. One hour of g5.xlarge
on-demand (1.006 USD) pays for about **1,300 incidents** on Bedrock. A GPU node running all month
(about 730 USD) would need close to a million incidents a month to be cheaper.

## Consequences

- Logs leave the cluster, so they are redacted first. Redaction works on patterns and can
  miss an unusual format.
- The model can change or be retired by AWS. `make eval` is run before changing it.
- A `us.` inference profile can route a request to several US regions. A company with a
  data residency rule would use a single-region model, or Ollama.
- The Ollama backend was evaluated with `qwen2.5:7b`: 4 of 7, against 7 of 7 for Nova 2 Lite, and it obeyed a prompt
  injection ([results](../results.md#the-same-incidents-on-a-local-model)). A small local model needs a stricter policy.

## When this choice would be wrong

With strict data residency, no internet access, or a GPU that is already paid for.
