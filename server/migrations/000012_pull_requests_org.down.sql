DROP INDEX IF EXISTS pull_requests_org_merged_idx;
ALTER TABLE pull_requests DROP CONSTRAINT pull_requests_pkey;
ALTER TABLE pull_requests DROP COLUMN IF EXISTS author_is_bot;
ALTER TABLE pull_requests DROP COLUMN IF EXISTS org_id;
ALTER TABLE pull_requests ADD PRIMARY KEY (repo, number);
