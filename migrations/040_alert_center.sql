-- Índices para Alert Center explorer/search/timeline
CREATE INDEX IF NOT EXISTS ix_episodes_status_started ON alert_episodes ((CASE WHEN resolved_at IS NULL THEN 'firing' ELSE 'resolved' END), started_at DESC);
CREATE INDEX IF NOT EXISTS ix_episodes_severity_started ON alert_episodes (severity, started_at DESC);
CREATE INDEX IF NOT EXISTS ix_episodes_cluster_started ON alert_episodes ((labels->>'cluster'), started_at DESC);
CREATE INDEX IF NOT EXISTS ix_episodes_service_started ON alert_episodes ((labels->>'service'), started_at DESC);
CREATE INDEX IF NOT EXISTS ix_events_fingerprint_start_received ON alert_events (fingerprint, starts_at, received_at);
CREATE INDEX IF NOT EXISTS ix_events_annotations_summary ON alert_events ((annotations->>'summary'));
CREATE INDEX IF NOT EXISTS ix_events_annotations_description ON alert_events ((annotations->>'description'));
