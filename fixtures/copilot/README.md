# GitHub Copilot billing fixtures

Hand-written responses in the shape documented at
https://docs.github.com/en/rest/billing/usage (AI credit usage report) and
https://docs.github.com/en/rest/copilot/copilot-user-management (seats),
REST API version 2026-03-10, checked 2026-12-03. Not recordings of a real
organization; every name and amount is made up.

- `seats.json`: `GET /orgs/{org}/copilot/billing/seats`.
- `usage_org_2026-11-20.json`, `usage_ana_2026-11-20.json`, `usage_bob_2026-11-20.json`:
  `GET /organizations/{org}/settings/billing/ai_credit/usage?year=2026&month=11&day=20[&user=…]`.
  The users' items cover all but $0.50 of the organization's.
- `usage_empty.json`: a day without usage.
