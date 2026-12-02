-- Subscription and seat plan fees as real cost (D44).
--
-- plan_usage counts, per actor, tool, plan and month (in the reporting time
-- zone), the events paid by a plan. It is kept at ingest like usage_daily and
-- kept for good, so fees survive raw-event retention. plan_prices holds the
-- monthly plan prices from pricing.yaml; the server replaces them at startup.
-- Free plans (price 0) add no rows.
--
-- The effective cost then gains one fee per person, tool, plan and month
-- with usage, spread over the month's days (cost_basis 'plan_fee', real
-- cost, model 'plan:<name>'). Plans without a price add no fee. The
-- per-token value of plan usage stays visible as API-equivalent, now for
-- seat plans as well as subscriptions.
CREATE TABLE plan_usage (
  org_id uuid NOT NULL REFERENCES orgs (id),
  month date NOT NULL CHECK (extract(day from month) = 1),  -- first day of the month, reporting time zone
  actor_id uuid NOT NULL REFERENCES actors (id),
  tool text NOT NULL,
  plan text NOT NULL CHECK (plan ~ '^[a-z][a-z0-9_]{0,39}$'),
  billing_mode text NOT NULL CHECK (billing_mode IN ('subscription', 'seat')),
  event_count bigint NOT NULL DEFAULT 0,
  PRIMARY KEY (org_id, month, actor_id, tool, plan, billing_mode)
);

CREATE TABLE plan_prices (
  plan text NOT NULL CHECK (plan ~ '^[a-z][a-z0-9_]{0,39}$'),
  effective_from date NOT NULL,                -- 0001-01-01 means from the beginning
  monthly_usd numeric(14, 6) NOT NULL CHECK (monthly_usd >= 0),
  source text NOT NULL DEFAULT '',
  PRIMARY KEY (plan, effective_from)
);

-- events stored before this migration
INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count)
SELECT e.org_id, date_trunc('month', e.occurred_at AT TIME ZONE o.reporting_tz)::date, e.actor_id, e.tool, e.plan, e.billing_mode, count(*)
FROM usage_events e
JOIN orgs o ON o.id = e.org_id
WHERE e.plan <> '' AND e.billing_mode IN ('subscription', 'seat')
GROUP BY 1, 2, 3, 4, 5, 6;

CREATE OR REPLACE FUNCTION cost_daily_effective_between(p_org uuid, p_from date, p_to date)
RETURNS TABLE (
  org_id uuid, day date, person_id uuid, person_key text, actor_ids uuid[],
  tool text, repo text, model text, billing_mode text,
  cost_usd numeric, cost_basis text, is_api_equivalent boolean,
  input_tokens bigint, output_tokens bigint, cache_read_tokens bigint, cache_write_tokens bigint, reasoning_tokens bigint
)
LANGUAGE sql STABLE PARALLEL SAFE
AS $$
WITH r AS NOT MATERIALIZED (
  SELECT u.org_id AS o, u.day AS d, a.person_id AS pid,
         coalesce(a.person_id::text, 'actor:' || u.actor_id::text) AS pkey,
         u.tool AS t, u.origin, u.actor_id AS actor, u.repo AS rp, u.model AS m, u.billing_mode AS bm,
         u.input_tokens AS i, u.output_tokens AS ot, u.cache_read_tokens AS cr, u.cache_write_tokens AS cw, u.reasoning_tokens AS rs,
         u.cost_reported_usd + u.cost_estimated_usd AS cost,
         u.estimated_event_count + u.unpriced_event_count > 0 AS estimated,
         u.unpriced_event_count > 0 AS unpriced
  FROM usage_daily u
  JOIN actors a ON a.id = u.actor_id
  WHERE u.org_id = p_org AND u.day BETWEEN p_from AND p_to
),
-- every row with its group's API cost and whether the group has local rows
g AS NOT MATERIALIZED (
  SELECT r.*,
         coalesce(sum(r.cost) FILTER (WHERE r.origin = 'api') OVER grp, 0) AS api_cost,
         bool_or(r.origin = 'local') OVER grp AS has_local
  FROM r
  WINDOW grp AS (PARTITION BY r.o, r.d, r.pkey, r.t)
),
-- API cost per billing mode, for the groups whose cost the API decides
modes AS NOT MATERIALIZED (
  SELECT g.o, g.d, g.pkey, g.t, g.bm, sum(g.cost) AS cost, max(g.api_cost) AS total,
         array_agg(DISTINCT g.actor) AS actors
  FROM g
  WHERE g.origin = 'api' AND g.api_cost > 0 AND g.has_local
  GROUP BY g.o, g.d, g.pkey, g.t, g.bm
  HAVING sum(g.cost) > 0
),
-- local usage by repo and model in those groups, with its split weight
targets AS NOT MATERIALIZED (
  SELECT g.o, g.d, g.pid, g.pkey, g.t, g.rp, g.m,
         sum(g.i) AS i, sum(g.ot) AS ot, sum(g.cr) AS cr, sum(g.cw) AS cw, sum(g.rs) AS rs, sum(g.cost) AS cost,
         sum(g.i + g.ot + g.cw) AS weight_tokens, bool_or(g.unpriced) AS unpriced,
         array_agg(DISTINCT g.actor) AS actors
  FROM g
  WHERE g.origin = 'local' AND g.api_cost > 0
  GROUP BY g.o, g.d, g.pid, g.pkey, g.t, g.rp, g.m
),
weighted AS NOT MATERIALIZED (
  SELECT tg.*,
         CASE
           WHEN NOT bool_or(tg.unpriced) OVER grp AND sum(tg.cost) OVER grp > 0 THEN tg.cost::numeric
           WHEN sum(tg.weight_tokens) OVER grp > 0 THEN tg.weight_tokens::numeric
           ELSE 1::numeric
         END AS weight
  FROM targets tg
  WINDOW grp AS (PARTITION BY tg.o, tg.d, tg.pkey, tg.t)
),
shares AS NOT MATERIALIZED (
  SELECT w.*, w.weight / sum(w.weight) OVER (PARTITION BY w.o, w.d, w.pkey, w.t) AS share
  FROM weighted w
)
-- 1. API cost split across local rows
SELECT s.o, s.d, s.pid, s.pkey,
       (SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(s.actors || md.actors) AS x),
       s.t, s.rp, s.m, md.bm,
       md.cost * s.share,
       'api'::text,
       md.bm IN ('subscription', 'seat'),
       round(s.i * md.cost / md.total)::bigint,
       round(s.ot * md.cost / md.total)::bigint,
       round(s.cr * md.cost / md.total)::bigint,
       round(s.cw * md.cost / md.total)::bigint,
       round(s.rs * md.cost / md.total)::bigint
FROM shares s
JOIN modes md ON md.o = s.o AND md.d = s.d AND md.pkey = s.pkey AND md.t = s.t

UNION ALL

-- 2. local rows at their own cost, where there is no API cost
SELECT g.o, g.d, g.pid, g.pkey, array_agg(DISTINCT g.actor ORDER BY g.actor),
       g.t, g.rp, g.m, g.bm,
       sum(g.cost),
       CASE WHEN bool_or(g.estimated) THEN 'local_estimated' ELSE 'local_reported' END,
       g.bm IN ('subscription', 'seat'),
       sum(g.i)::bigint, sum(g.ot)::bigint, sum(g.cr)::bigint, sum(g.cw)::bigint, sum(g.rs)::bigint
FROM g
WHERE g.origin = 'local' AND g.api_cost = 0
GROUP BY g.o, g.d, g.pid, g.pkey, g.t, g.rp, g.m, g.bm

UNION ALL

-- 3. API rows as they are, where there are no local rows
SELECT g.o, g.d, g.pid, g.pkey, array_agg(DISTINCT g.actor ORDER BY g.actor),
       g.t, g.rp, g.m, g.bm,
       sum(g.cost),
       'api',
       g.bm IN ('subscription', 'seat'),
       sum(g.i)::bigint, sum(g.ot)::bigint, sum(g.cr)::bigint, sum(g.cw)::bigint, sum(g.rs)::bigint
FROM g
WHERE g.origin = 'api' AND NOT g.has_local
GROUP BY g.o, g.d, g.pid, g.pkey, g.t, g.rp, g.m, g.bm

UNION ALL

-- 4. plan fees: one monthly fee per person, tool, plan and month with usage
--    on the plan, spread evenly over the days of that month (D44)
SELECT f.org_id, d::date, f.pid, f.pkey, f.actors,
       f.tool, '', 'plan:' || f.plan, f.bm,
       price.monthly_usd / extract(day from (f.month + interval '1 month' - interval '1 day'))::numeric,
       'plan_fee',
       false,
       0::bigint, 0::bigint, 0::bigint, 0::bigint, 0::bigint
FROM (
  SELECT pu.org_id, a.person_id AS pid, coalesce(a.person_id::text, 'actor:' || pu.actor_id::text) AS pkey,
         pu.tool, pu.plan, pu.month, min(pu.billing_mode) AS bm,
         array_agg(DISTINCT pu.actor_id ORDER BY pu.actor_id) AS actors
  FROM plan_usage pu
  JOIN actors a ON a.id = pu.actor_id
  WHERE pu.org_id = p_org AND pu.event_count > 0
    AND pu.month <= p_to AND pu.month + interval '1 month' > p_from
  GROUP BY pu.org_id, a.person_id, coalesce(a.person_id::text, 'actor:' || pu.actor_id::text), pu.tool, pu.plan, pu.month
) f
CROSS JOIN LATERAL (
  SELECT pp.monthly_usd FROM plan_prices pp
  WHERE pp.plan = f.plan AND pp.effective_from <= f.month
  ORDER BY pp.effective_from DESC LIMIT 1
) price
CROSS JOIN LATERAL generate_series(
  greatest(f.month, p_from)::timestamp,
  least((f.month + interval '1 month' - interval '1 day')::date, p_to)::timestamp,
  interval '1 day') AS d
WHERE price.monthly_usd > 0   -- a free plan adds no fee row
$$;

