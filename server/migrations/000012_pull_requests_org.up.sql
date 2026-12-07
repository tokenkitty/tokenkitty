-- Merged PRs for cost per merged PR (M4.2, D60). The table from migration 1 is
-- empty until now, so it can take an org and a new key. repo uses the event
-- repo form (github.com/owner/name, lowercase); author_login is the GitHub
-- login, lowercase, matched to the github_login actor "github:<login>" (D17).
-- Only metadata is kept: no titles, bodies or code.
ALTER TABLE pull_requests DROP CONSTRAINT pull_requests_pkey;
ALTER TABLE pull_requests ADD COLUMN org_id uuid NOT NULL REFERENCES orgs (id);
ALTER TABLE pull_requests ADD COLUMN author_is_bot boolean NOT NULL DEFAULT false;
ALTER TABLE pull_requests ADD PRIMARY KEY (org_id, repo, number);
CREATE INDEX pull_requests_org_merged_idx ON pull_requests (org_id, merged_at);
