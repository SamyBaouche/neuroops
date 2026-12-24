# Error budget policy

Applies to the demo API (`api-availability`, 99.5% of requests succeed over
30 days, so the budget is 0.5%, about 3.6 hours of full outage a month).
Alerts and burn rates: [sre.md](sre.md).

## While budget remains
- Merges reach staging on their own; promotions to prod go out as canaries.
- Game days and chaos tests are allowed in staging at any time.

## When an alert fires
| Alert | Meaning | Response |
| --- | --- | --- |
| `SLOErrorBudgetBurnFast` (page) | 2% of the monthly budget in 1 hour | Stop promotions, follow the runbook now, roll back first, debug after |
| `SLOErrorBudgetBurnSlow` (ticket) | Budget gone in about 10 days at this rate | Find the cause within one working day |

## When more than 50% of the budget is spent
- Promotions to prod need a written reason in the promotion PR.
- The next sprint's top item is the biggest source of errors.

## When the budget is spent (100%)
- **Freeze**: no promotion to prod except fixes for reliability or security,
  until the 30-day window recovers above 25% of budget.
- A blameless postmortem for every incident that used more than 20% of the
  budget, with action items tracked as issues.
- NeuroOps stays in `pr` mode: during a freeze a human approves every change.

## Exceptions
Security fixes always ship. Budget spent by a dependency outside our control
(AWS region event) is noted in the postmortem but does not trigger the freeze.

Review this policy every quarter, or after any freeze.
