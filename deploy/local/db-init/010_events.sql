-- Tabla principal de eventos crudos
CREATE TABLE IF NOT EXISTS alert_events (
  event_id     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  received_at  timestamptz NOT NULL DEFAULT now(),
  source       text NOT NULL,
  rule_uid     text NOT NULL,
  rule_name    text NOT NULL,
  fingerprint  text NOT NULL,
  status       text NOT NULL CHECK (status IN ('firing','resolved')),
  starts_at    timestamptz NOT NULL,
  ends_at      timestamptz,
  labels       jsonb NOT NULL,
  annotations  jsonb,
  panel_url    text,
  -- columnas generadas (si es tabla nueva se crean acá)
  cluster      text GENERATED ALWAYS AS ((labels->>'cluster')) STORED,
  namespace    text GENERATED ALWAYS AS ((labels->>'namespace')) STORED,
  pod          text GENERATED ALWAYS AS ((labels->>'pod')) STORED,
  nodepool     text GENERATED ALWAYS AS ((labels->>'nodepool')) STORED,
  deployment   text GENERATED ALWAYS AS ((labels->>'deployment')) STORED,
  queue        text GENERATED ALWAYS AS ((labels->>'queue')) STORED,
  vhost        text GENERATED ALWAYS AS ((labels->>'vhost')) STORED,
  severity     text GENERATED ALWAYS AS ((labels->>'severity')) STORED,
  -- opcionales útiles (por si es tabla nueva)
  category       text,
  alertname      text,
  title          text,
  vendor_fp      text,
  generator_url  text,
  external_url   text,
  values         jsonb,
  raw_payload    jsonb
);

-- Asegurar columnas OPCIONALES si la tabla ya existía sin ellas
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS alertname      text,
  ADD COLUMN IF NOT EXISTS title          text,
  ADD COLUMN IF NOT EXISTS vendor_fp      text,
  ADD COLUMN IF NOT EXISTS generator_url  text,
  ADD COLUMN IF NOT EXISTS external_url   text,
  ADD COLUMN IF NOT EXISTS values         jsonb,
  ADD COLUMN IF NOT EXISTS raw_payload    jsonb,
  ADD COLUMN IF NOT EXISTS category       text;

-- Asegurar columnas GENERADAS si la tabla ya existía sin ellas
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS cluster    text GENERATED ALWAYS AS ((labels->>'cluster')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS namespace  text GENERATED ALWAYS AS ((labels->>'namespace')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS pod        text GENERATED ALWAYS AS ((labels->>'pod')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS nodepool   text GENERATED ALWAYS AS ((labels->>'nodepool')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS deployment text GENERATED ALWAYS AS ((labels->>'deployment')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS queue      text GENERATED ALWAYS AS ((labels->>'queue')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS vhost      text GENERATED ALWAYS AS ((labels->>'vhost')) STORED;
ALTER TABLE alert_events
  ADD COLUMN IF NOT EXISTS severity   text GENERATED ALWAYS AS ((labels->>'severity')) STORED;

-- Índice ÚNICO para dedupe
CREATE UNIQUE INDEX IF NOT EXISTS ux_event_dedupe
  ON alert_events (source, fingerprint, status, starts_at);

-- Índices de soporte
CREATE INDEX IF NOT EXISTS ix_events_received_at ON alert_events (received_at);
CREATE INDEX IF NOT EXISTS ix_events_rule_uid    ON alert_events (rule_uid);
CREATE INDEX IF NOT EXISTS ix_events_ns_deploy   ON alert_events (namespace, deployment);
CREATE INDEX IF NOT EXISTS ix_events_ns_pod      ON alert_events (namespace, pod);
CREATE INDEX IF NOT EXISTS ix_events_nodepool    ON alert_events (nodepool);
CREATE INDEX IF NOT EXISTS ix_events_category    ON alert_events (category);
CREATE INDEX IF NOT EXISTS ix_events_alertname   ON alert_events (alertname);
CREATE INDEX IF NOT EXISTS ix_events_vendor_fp   ON alert_events (vendor_fp);
CREATE INDEX IF NOT EXISTS ix_events_labels_gin ON alert_events USING GIN (labels jsonb_path_ops);
CREATE INDEX IF NOT EXISTS ix_events_rule_time ON alert_events (rule_uid, received_at DESC);
