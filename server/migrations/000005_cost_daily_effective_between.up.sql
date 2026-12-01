-- The D6 effective cost as a function of a date range, so reports read only
-- the days they need. Every group is (org, day, person, tool), within one day,
-- so restricting the days first gives the same rows as filtering the view.
--
-- Same rules as migration 3 (see there and D39). The CTEs are NOT MATERIALIZED
-- so the planner estimates row counts from usage_daily's statistics; with
-- materialized CTEs it assumed one row and chose nested loops that took minutes
-- on a year of data for 50 people.
CREATE FUNCTION cost_daily_effective_between(p_org uuid, p_from date, p_to date)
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
       md.bm = 'subscription',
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
       g.bm = 'subscription',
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
       g.bm = 'subscription',
       sum(g.i)::bigint, sum(g.ot)::bigint, sum(g.cr)::bigint, sum(g.cw)::bigint, sum(g.rs)::bigint
FROM g
WHERE g.origin = 'api' AND NOT g.has_local
GROUP BY g.o, g.d, g.pid, g.pkey, g.t, g.rp, g.m, g.bm
$$;

-- The view stays the name for "every effective cost row": the function over
-- all days, for every org. Reports call the function with their range.
DROP VIEW cost_daily_effective;
CREATE VIEW cost_daily_effective AS
SELECT e.*
FROM orgs o
CROSS JOIN LATERAL cost_daily_effective_between(o.id, '-infinity'::date, 'infinity'::date) AS e;
