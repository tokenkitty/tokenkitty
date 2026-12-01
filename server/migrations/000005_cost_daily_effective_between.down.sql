-- Restores the view of migration 3.
DROP VIEW IF EXISTS cost_daily_effective;
DROP FUNCTION IF EXISTS cost_daily_effective_between(uuid, date, date);

-- cost_daily_effective: the cost of each person, tool and day counted once,
-- even when local logs and a vendor API both report it (D6, D14).
--
-- A group is (org, day, person, tool). An actor without a person is its own
-- pseudo-person ('actor:<id>'), so it is never merged into anyone's spend.
--
--   * API cost and local rows: the API total is the cost. It is split across
--     the local (repo, model) rows by their own cost, or by input + output +
--     cache_write tokens when any local row is unpriced or every local cost
--     is zero, or equally when there are no such tokens either. The API rows'
--     billing mode is kept; local tokens are shared between billing modes in
--     proportion to the API cost of each.
--   * Local rows and no API cost: the local rows, at their own cost.
--   * No local rows: the API rows as they are.
--
-- cost_usd is not rounded, so a group's split rows add up to its API total.
CREATE VIEW cost_daily_effective AS
WITH rows AS (
  SELECT u.org_id, u.day, a.person_id,
         coalesce(a.person_id::text, 'actor:' || u.actor_id::text) AS person_key,
         u.tool, u.origin, u.actor_id, u.repo, u.model, u.billing_mode,
         u.input_tokens, u.output_tokens, u.cache_read_tokens, u.cache_write_tokens, u.reasoning_tokens,
         u.cost_reported_usd + u.cost_estimated_usd AS cost,
         u.estimated_event_count + u.unpriced_event_count > 0 AS estimated,
         u.unpriced_event_count > 0 AS unpriced
  FROM usage_daily u
  JOIN actors a ON a.id = u.actor_id
),
groups AS (
  SELECT org_id, day, person_key, tool,
         coalesce(sum(cost) FILTER (WHERE origin = 'api'), 0) AS api_cost,
         bool_or(origin = 'local') AS has_local
  FROM rows
  GROUP BY org_id, day, person_key, tool
),
api AS (
  SELECT r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model, r.billing_mode,
         sum(r.input_tokens) AS input_tokens, sum(r.output_tokens) AS output_tokens,
         sum(r.cache_read_tokens) AS cache_read_tokens, sum(r.cache_write_tokens) AS cache_write_tokens,
         sum(r.reasoning_tokens) AS reasoning_tokens, sum(r.cost) AS cost,
         array_agg(DISTINCT r.actor_id) AS actor_ids
  FROM rows r
  WHERE r.origin = 'api'
  GROUP BY r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model, r.billing_mode
),
local AS (
  SELECT r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model, r.billing_mode,
         sum(r.input_tokens) AS input_tokens, sum(r.output_tokens) AS output_tokens,
         sum(r.cache_read_tokens) AS cache_read_tokens, sum(r.cache_write_tokens) AS cache_write_tokens,
         sum(r.reasoning_tokens) AS reasoning_tokens, sum(r.cost) AS cost,
         bool_or(r.estimated) AS estimated, bool_or(r.unpriced) AS unpriced,
         array_agg(DISTINCT r.actor_id) AS actor_ids
  FROM rows r
  WHERE r.origin = 'local'
  GROUP BY r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model, r.billing_mode
),
-- API cost per billing mode, for the groups whose cost the API decides
api_modes AS (
  SELECT r.org_id, r.day, r.person_key, r.tool, r.billing_mode,
         sum(r.cost) AS cost, g.api_cost AS total,
         array_agg(DISTINCT r.actor_id) AS actor_ids
  FROM rows r
  JOIN groups g USING (org_id, day, person_key, tool)
  WHERE r.origin = 'api' AND g.api_cost > 0 AND g.has_local
  GROUP BY r.org_id, r.day, r.person_key, r.tool, r.billing_mode, g.api_cost
  HAVING sum(r.cost) > 0
),
-- local usage by repo and model in those groups, with its split weight
targets AS (
  SELECT r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model,
         sum(r.input_tokens) AS input_tokens, sum(r.output_tokens) AS output_tokens,
         sum(r.cache_read_tokens) AS cache_read_tokens, sum(r.cache_write_tokens) AS cache_write_tokens,
         sum(r.reasoning_tokens) AS reasoning_tokens, sum(r.cost) AS cost,
         sum(r.input_tokens + r.output_tokens + r.cache_write_tokens) AS weight_tokens,
         bool_or(r.unpriced) AS unpriced,
         array_agg(DISTINCT r.actor_id) AS actor_ids
  FROM rows r
  JOIN groups g USING (org_id, day, person_key, tool)
  WHERE r.origin = 'local' AND g.api_cost > 0
  GROUP BY r.org_id, r.day, r.person_id, r.person_key, r.tool, r.repo, r.model
),
weighted AS (
  SELECT t.*,
         CASE
           WHEN NOT bool_or(t.unpriced) OVER grp AND sum(t.cost) OVER grp > 0 THEN t.cost::numeric
           WHEN sum(t.weight_tokens) OVER grp > 0 THEN t.weight_tokens::numeric
           ELSE 1::numeric
         END AS weight
  FROM targets t
  WINDOW grp AS (PARTITION BY t.org_id, t.day, t.person_key, t.tool)
),
shares AS (
  SELECT w.*, w.weight / sum(w.weight) OVER (PARTITION BY w.org_id, w.day, w.person_key, w.tool) AS share
  FROM weighted w
)
-- 1. API cost split across local rows
SELECT s.org_id, s.day, s.person_id, s.person_key,
       (SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(s.actor_ids || m.actor_ids) AS x) AS actor_ids,
       s.tool, s.repo, s.model, m.billing_mode,
       m.cost * s.share AS cost_usd,
       'api'::text AS cost_basis,
       m.billing_mode = 'subscription' AS is_api_equivalent,
       round(s.input_tokens * m.cost / m.total)::bigint AS input_tokens,
       round(s.output_tokens * m.cost / m.total)::bigint AS output_tokens,
       round(s.cache_read_tokens * m.cost / m.total)::bigint AS cache_read_tokens,
       round(s.cache_write_tokens * m.cost / m.total)::bigint AS cache_write_tokens,
       round(s.reasoning_tokens * m.cost / m.total)::bigint AS reasoning_tokens
FROM shares s
JOIN api_modes m USING (org_id, day, person_key, tool)

UNION ALL

-- 2. local rows at their own cost, where there is no API cost
SELECT l.org_id, l.day, l.person_id, l.person_key,
       (SELECT array_agg(x ORDER BY x) FROM unnest(l.actor_ids) AS x),
       l.tool, l.repo, l.model, l.billing_mode,
       l.cost,
       CASE WHEN l.estimated THEN 'local_estimated' ELSE 'local_reported' END,
       l.billing_mode = 'subscription',
       l.input_tokens, l.output_tokens, l.cache_read_tokens, l.cache_write_tokens, l.reasoning_tokens
FROM local l
JOIN groups g USING (org_id, day, person_key, tool)
WHERE g.api_cost = 0

UNION ALL

-- 3. API rows as they are, where there are no local rows
SELECT a.org_id, a.day, a.person_id, a.person_key,
       (SELECT array_agg(x ORDER BY x) FROM unnest(a.actor_ids) AS x),
       a.tool, a.repo, a.model, a.billing_mode,
       a.cost,
       'api',
       a.billing_mode = 'subscription',
       a.input_tokens, a.output_tokens, a.cache_read_tokens, a.cache_write_tokens, a.reasoning_tokens
FROM api a
JOIN groups g USING (org_id, day, person_key, tool)
WHERE NOT g.has_local;
