-- Añade columna derivada para nodepool y su índice
alter table alert_events
  add column if not exists nodepool text generated always as ((labels->>'nodepool')) stored;

create index if not exists ix_events_nodepool on alert_events (nodepool);
