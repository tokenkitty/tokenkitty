# Anthropic Usage and Cost Analytics API fixtures

Hand-written responses in the shape documented at
https://platform.claude.com/docs/en/manage-claude/usage-cost-analytics-api and
the API reference (checked 2026-12-03, beta `analytics-usage-cost-2026-08-24`).
They are not recordings of a real organization: no live account was available.
Every identifier and amount is made up.

- `usage_page1.json`, `usage_page2.json`: `GET /v1/organizations/analytics/usage`
  grouped by actor, product and model in 1-hour buckets, split over two pages.
- `cost.json`: `GET /v1/organizations/analytics/cost` with the same grouping.
  Amounts are in fractional cents.
