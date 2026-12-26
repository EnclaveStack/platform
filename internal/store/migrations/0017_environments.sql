-- enclave:rebuild
-- 0017_environments: portable environments (L2-017, L3-005 §13, ADR-066). The resources definition is 0016's with
-- the phase 'stopped' added. A project has a state, the live mark, and where its data was last copied from.

CREATE TABLE resources_new (
  id                   TEXT PRIMARY KEY,
  project              TEXT NOT NULL DEFAULT 'default' REFERENCES projects(name),
  kind                 TEXT NOT NULL CHECK (kind IN ('app', 'database', 'cache', 'bucket', 'secret', 'domain', 'job', 'backup', 'network', 'firewall', 'loadbalancer', 'zone', 'record', 'vm', 'volume', 'snapshot', 'queue', 'topic', 'search', 'transcoder', 'cdn', 'email', 'dashboard', 'alert', 'channel', 'logexport', 'secretstore', 'stack', 'tunnel', 'function')),
  name                 TEXT NOT NULL,
  spec_json            TEXT NOT NULL,
  secret_ciphertext    BLOB,
  generation           INTEGER NOT NULL,
  observed_generation  INTEGER NOT NULL DEFAULT 0,
  phase                TEXT NOT NULL CHECK (phase IN ('pending', 'provisioning', 'ready', 'updating', 'deleting', 'failed', 'stopped')),
  message              TEXT NOT NULL DEFAULT '',
  steps_json           TEXT NOT NULL DEFAULT '[]',
  outputs_json         TEXT NOT NULL DEFAULT '{}',
  owner_id             TEXT,
  attempts             INTEGER NOT NULL DEFAULT 0,
  requested_action     TEXT NOT NULL DEFAULT '' CHECK (requested_action IN ('', 'restart', 'redeploy', 'purge', 'refresh', 'move')),
  next_attempt_at      TEXT,
  last_transition_at   TEXT NOT NULL,
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL,
  serving_revision     INTEGER NOT NULL DEFAULT 0,
  next_run_at          TEXT,
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  machine_id           TEXT REFERENCES machines(id),
  stack_id             TEXT,
  UNIQUE (project, kind, name)
);

INSERT INTO resources_new SELECT id, project, kind, name, spec_json, secret_ciphertext, generation, observed_generation, phase, message,
  steps_json, outputs_json, owner_id, attempts, requested_action, next_attempt_at, last_transition_at, created_at, updated_at,
  serving_revision, next_run_at, consecutive_failures, machine_id, stack_id
FROM resources;

DROP TABLE resources;
ALTER TABLE resources_new RENAME TO resources;

CREATE INDEX resources_due ON resources(phase, next_attempt_at);
CREATE INDEX resources_kind_created ON resources(kind, created_at, id);
CREATE INDEX resources_project_kind ON resources(project, kind, created_at, id);
CREATE INDEX resources_owner ON resources(owner_id);
CREATE INDEX resources_next_run ON resources(next_run_at) WHERE next_run_at IS NOT NULL;
CREATE INDEX resources_machine ON resources(machine_id);
CREATE INDEX resources_stack ON resources(stack_id) WHERE stack_id IS NOT NULL;

ALTER TABLE projects ADD COLUMN state TEXT NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'paused', 'stopped'));
ALTER TABLE projects ADD COLUMN live INTEGER NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN copied_from TEXT NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN copied_at TEXT;
