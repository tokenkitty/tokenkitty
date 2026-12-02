-- The subscription or seat plan that paid for an event, such as claude_pro
-- or chatgpt_plus (D43). Empty when the plan is not known.
ALTER TABLE usage_events
  ADD COLUMN plan text NOT NULL DEFAULT '' CHECK (plan ~ '^([a-z][a-z0-9_]{0,39})?$');
