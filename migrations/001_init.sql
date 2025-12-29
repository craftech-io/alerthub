-- habilitar funciones necesarias
create extension if not exists pgcrypto; -- gen_random_uuid

create table if not exists alert_events (
  event_id uuid primary key default gen_random_uuid(),
  received_at timestamptz not null default now(),
  source text not null,
  rule_uid text not null,
  rule_name text not null,
  fingerprint text not null,
  status text not null check (status in ('firing','resolved')),
  starts_at timestamptz not null,
  ends_at timestamptz,
  labels jsonb not null,
  annotations jsonb,
  panel_url text,
  -- columnas derivadas para filtros (generated)
  cluster    text generated always as ((labels->>'cluster')) stored,
  namespace  text generated always as ((labels->>'namespace')) stored,
  pod        text generated always as ((labels->>'pod')) stored,
  nodepool   text generated always as ((labels->>'nodepool')) stored,
  deployment text generated always as ((labels->>'deployment')) stored,
  queue      text generated always as ((labels->>'queue')) stored,
  vhost      text generated always as ((labels->>'vhost')) stored,
  severity   text generated always as ((labels->>'severity')) stored,
  -- categoría opcional (por ahora null; la podemos setear app-side más adelante)
  category   text
);

-- DEDUPE fuerte por instancia (fingerprint) + status + inicio
do $$
begin
  if not exists (
    select 1 from pg_indexes where indexname = 'ux_event_dedupe'
  ) then
    execute 'create unique index ux_event_dedupe on alert_events (source, fingerprint, status, starts_at)';
  end if;
end $$;

create index if not exists ix_events_received_at on alert_events (received_at);
create index if not exists ix_events_rule_uid    on alert_events (rule_uid);
create index if not exists ix_events_ns_deploy   on alert_events (namespace, deployment);
create index if not exists ix_events_ns_pod      on alert_events (namespace, pod);
create index if not exists ix_events_nodepool    on alert_events (nodepool);
create index if not exists ix_events_category    on alert_events (category);
