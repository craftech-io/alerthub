-- Estado actual por fingerprint (una fila por instancia)
CREATE TABLE IF NOT EXISTS alert_state (
  fingerprint            text PRIMARY KEY,
  rule_uid               text NOT NULL,
  rule_name              text NOT NULL,
  last_status            text NOT NULL CHECK (last_status IN ('firing','resolved')),
  first_fired_at         timestamptz NOT NULL,
  last_change_at         timestamptz NOT NULL,
  open_started_at        timestamptz,
  open_duration_seconds  bigint NOT NULL DEFAULT 0,
  total_fires            bigint NOT NULL DEFAULT 0,
  namespace              text,
  deployment             text,
  pod                    text
);

CREATE INDEX IF NOT EXISTS ix_state_rule      ON alert_state (rule_uid);
CREATE INDEX IF NOT EXISTS ix_state_ns_dep    ON alert_state (namespace, deployment);
CREATE INDEX IF NOT EXISTS ix_state_status    ON alert_state (last_status);

-- Episodios (firing → resolved)
CREATE TABLE IF NOT EXISTS alert_episodes (
  episode_id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  fingerprint      text NOT NULL,
  rule_uid         text NOT NULL,
  rule_name        text NOT NULL,
  namespace        text,
  deployment       text,
  pod              text,
  started_at       timestamptz NOT NULL,
  resolved_at      timestamptz,
  duration_seconds bigint,
  severity         text,
  labels           jsonb
);

CREATE INDEX IF NOT EXISTS ix_ep_by_time      ON alert_episodes (started_at);
CREATE INDEX IF NOT EXISTS ix_ep_ns_dep       ON alert_episodes (namespace, deployment, started_at);
CREATE INDEX IF NOT EXISTS ix_ep_fp_started   ON alert_episodes (fingerprint, started_at);
