# OpenAI organization Costs API fixtures

Hand-written responses in the shape documented in the API reference
(developers.openai.com/api/reference, organization users and costs; checked
2026-12-03). Not recordings of a real organization; every id and amount is
made up.

- `users.json`: `GET /v1/organization/users`.
- `costs_page1.json`, `costs_page2.json`: `GET /v1/organization/costs` grouped
  by `user_id`, `api_key_id` and `line_item`, daily buckets, two pages.
