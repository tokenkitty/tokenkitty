-- Anonymized OpenCode database: the tables and columns the parser touches,
-- with the shapes verified on OpenCode 1.1.65 to 1.17.9. Every content field
-- holds a CANARY_ string that must never reach an event.
CREATE TABLE session (
  id text PRIMARY KEY, project_id text NOT NULL, parent_id text, slug text NOT NULL, directory text NOT NULL,
  title text NOT NULL, version text NOT NULL, summary_diffs text, time_created integer NOT NULL, time_updated integer NOT NULL
);
CREATE TABLE message (
  id text PRIMARY KEY, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL
);
CREATE TABLE part (
  id text PRIMARY KEY, message_id text NOT NULL, session_id text NOT NULL, time_created integer NOT NULL, time_updated integer NOT NULL, data text NOT NULL
);

INSERT INTO session VALUES
  ('ses_fixture_new', 'prj_1', NULL, 'CANARY_SLUG', '/home/dev/CANARY_PATH_api', 'CANARY_SESSION_TITLE', '1.17.9', '[{"file":"CANARY_DIFF_FILE"}]', 1764500000000, 1764500900000),
  ('ses_fixture_old', 'prj_2', NULL, 'CANARY_SLUG_OLD', '/home/dev/CANARY_PATH_old', 'CANARY_SESSION_TITLE_OLD', '1.2.1', NULL, 1760000000000, 1760000900000);

INSERT INTO message VALUES
  -- a user message: never an event
  ('msg_fixture_user', 'ses_fixture_new', 1764500000000, 1764500000000,
   '{"role":"user","time":{"created":1764500000000},"summary":{"title":"CANARY_USER_SUMMARY","diffs":[]},"agent":"build","model":{"providerID":"anthropic","modelID":"claude-sonnet-4-6"},"system":"CANARY_USER_SYSTEM"}'),
  -- current format: reasoning is separate from visible output (total includes it)
  ('msg_fixture_new1', 'ses_fixture_new', 1764500001000, 1764500005000,
   '{"role":"assistant","time":{"created":1764500001000,"completed":1764500005000},"parentID":"msg_fixture_user","modelID":"claude-sonnet-4-6","providerID":"anthropic","mode":"build","agent":"build","path":{"cwd":"/home/dev/CANARY_PATH_api","root":"/home/dev/CANARY_PATH_root"},"cost":0.0123,"tokens":{"total":9350,"input":1000,"output":200,"reasoning":50,"cache":{"read":8000,"write":100}},"finish":"tool-calls","system":["CANARY_SYSTEM_PROMPT"]}'),
  -- an error after usage was recorded: still billed
  ('msg_fixture_new2', 'ses_fixture_new', 1764500010000, 1764500012000,
   '{"role":"assistant","time":{"created":1764500010000},"parentID":"msg_fixture_user","modelID":"claude-sonnet-4-6","providerID":"anthropic","path":{"cwd":"/home/dev/CANARY_PATH_api","root":"/"},"cost":0,"tokens":{"input":300,"output":20,"reasoning":0,"cache":{"read":9000,"write":0}},"error":{"name":"APIError","data":{"message":"CANARY_ERROR_MESSAGE"}}}'),
  -- still streaming: no usage yet
  ('msg_fixture_new3', 'ses_fixture_new', 1764500020000, 1764500020000,
   '{"role":"assistant","time":{"created":1764500020000},"modelID":"claude-sonnet-4-6","providerID":"anthropic","path":{"cwd":"/home/dev/CANARY_PATH_api","root":"/"},"cost":0,"tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}'),
  -- a gateway: OpenCode Zen serving a free model
  ('msg_fixture_new4', 'ses_fixture_new', 1764500030000, 1764500031000,
   '{"role":"assistant","time":{"created":1764500030000},"modelID":"MiniMax-M2.5-free","providerID":"opencode","path":{"cwd":"/home/dev/CANARY_PATH_api","root":"/"},"cost":0,"tokens":{"total":5500,"input":500,"output":0,"reasoning":0,"cache":{"read":5000,"write":0}}}'),
  -- older format: output already includes reasoning (total leaves reasoning out)
  ('msg_fixture_old1', 'ses_fixture_old', 1760000001000, 1760000002000,
   '{"role":"assistant","time":{"created":1760000001000},"modelID":"nemotron-3-super-free","providerID":"opencode","path":{"cwd":"/home/dev/CANARY_PATH_old","root":"/"},"cost":0,"tokens":{"total":4300,"input":2000,"output":300,"reasoning":100,"cache":{"read":2000,"write":0}}}'),
  -- older format, but output smaller than reasoning: it cannot include it
  ('msg_fixture_old2', 'ses_fixture_old', 1760000003000, 1760000004000,
   '{"role":"assistant","time":{"created":1760000003000},"modelID":"nemotron-3-super-free","providerID":"opencode","path":{"cwd":"/home/dev/CANARY_PATH_old","root":"/"},"cost":0,"tokens":{"total":1010,"input":1000,"output":10,"reasoning":40,"cache":{"read":0,"write":0}}}'),
  -- no path in the message: the session directory gives the repo
  ('msg_fixture_old3', 'ses_fixture_old', 1760000005000, 1760000006000,
   '{"role":"assistant","time":{"created":1760000005000},"modelID":"gpt-5.4","providerID":"openrouter","cost":0,"tokens":{"input":700,"output":70,"reasoning":0,"cache":{"read":0,"write":0}}}');

INSERT INTO part VALUES
  ('prt_fixture_1', 'msg_fixture_new1', 'ses_fixture_new', 1764500002000, 1764500002000, '{"type":"text","text":"CANARY_PART_TEXT"}'),
  ('prt_fixture_2', 'msg_fixture_new1', 'ses_fixture_new', 1764500003000, 1764500003000, '{"type":"tool","tool":"bash","state":{"input":{"command":"CANARY_COMMAND"},"output":"CANARY_TOOL_OUTPUT"}}');
