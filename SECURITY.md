# Security policy

## Report a vulnerability

**Do not open a public issue.** Use
[a private report on GitHub](https://github.com/SamyBaouche/neuroops/security/advisories/new). If the page is not
available, write to samy.baouche@gmail.com with "NeuroOps security" in the subject.

Say what an attacker can do, the version, and the steps to reproduce it. Never send real
credentials.

This project is maintained by one person. You can expect a first answer within about a week, then
updates until a fix is released. You will be credited in the release notes if you want.

## Supported versions

Only the latest release gets fixes. The project is young: read the
[threat model](docs/threat-model.md) before running it on a cluster that matters.

## Of particular interest

- Making the operator change something outside the allowlist or above a guardrail
- Prompt injection that goes past the allowlist
- A secret that reaches the AI model, an event, a pull request or a log
- Reading a Secret outside the operator's namespace

## Verify what you install

Release images are signed. The commands are in [docs/delivery.md](docs/delivery.md).
