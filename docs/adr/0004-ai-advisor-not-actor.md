# ADR 0004: the AI advises, rules and humans act

- Status: accepted
- Date: 2026-12-24

## Context

Rules fix the common failures, but refuse the others: a wrong probe, a bad
environment variable, a missing Secret. A language model is good at reading logs
and a diff. It is also sometimes wrong, and it reads logs that anyone can write to.

## Decision

- The model is called **after** the rules, on one path, with no tools and no cluster access.
- A rule's fix always wins. The AI adds the explanation.
- Without a rule, an AI change needs 70% confidence, an allowlisted key and value,
  the policy guardrails and a human merge.
- **Amazon Bedrock with Nova 2 Lite** by default: IAM through Pod Identity, no API key
  to store, less than one US cent per incident. **Ollama** for data that must stay inside.
- The Bedrock request is signed in about 60 lines instead of adding the AWS SDK. A test
  compares the signature with botocore's.

## Consequences

- Turning the AI off changes nothing in detection or in the rules.
- The confidence is the model's own claim, not a probability. `make eval` measures the
  real accuracy on recorded incidents.

## Alternatives considered

- **An agent with kubectl access**: more autonomous, but a wrong answer or an injected
  log line becomes an outage.
- **Self-hosted model on GPU**: private, but a GPU node is paid by the hour, and this
  cluster has a few incidents a day.
- **AI for everything**: slower, paid and less predictable than a rule for an OOMKill.
