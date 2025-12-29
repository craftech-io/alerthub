# Alerthub Helm Chart

This chart deploys all Alerthub components on Kubernetes: the API Deployment,
its Service/Ingress, optional PostgreSQL, and helper jobs for schema
initialization. Use the examples in [`../examples-values/`](../examples-values/)
as starting points and tune the values to match your environment.

## Prerequisites

- Helm 3.8 or newer
- Kubernetes 1.23+ (Ingress controller required if you expose the API)
- Access to a registry that hosts the Alerthub and PostgreSQL container images

## Quick start

1. Copy an example values file and adjust it to your needs:

   ```bash
   cp ../examples-values/values-grafana-managed.yaml my-values.yaml
   $EDITOR my-values.yaml
   ```

2. Install the chart:

   ```bash
   helm install alerthub ./chart-alerthub -f my-values.yaml \
     --namespace alerthub-demo --create-namespace
   ```

## Choosing how to provide credentials

Alerthub supports three credential flows. Pick the one that matches your
infrastructure and disable the others.

### 1) Auto-generated credentials (built-in PostgreSQL)

- Enable `credentials.autoGenerate.enabled` (default in `values-grafana-managed.yaml`
  and `values-grafana-selfhosted.yaml`). The chart renders a Secret with:
  - PostgreSQL credentials: `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`
  - HTTP Basic credentials for Grafana: `AUTH_BASIC_USER`, `AUTH_BASIC_PASS`
- Pair this with `postgres.enabled: true` to run the bundled PostgreSQL
  StatefulSet.
- Override `credentials.autoGenerate.secretName` to reuse an existing Secret
  name, or tweak password lengths under `credentials.autoGenerate.postgres` and
  `.basicAuth`.

### 2) External Secret with username/password (RDS-style)

- Use when the database credentials live in an external secret store and you
  only have `username` and `password`.
- Set `credentials.rds.enabled: true` and `credentials.rds.externalSecret.enabled:
  true`. Provide:
  - `credentials.rds.externalSecret.name`: existing Kubernetes Secret that holds
    `username` and `password`
  - `credentials.rds.externalSecret.connection`: non-sensitive details (`host`,
    `port`, `database`) used to assemble `DATABASE_URL` inside the pod
- The chart wires the Secret into the Deployment, injects the individual fields
  as env vars, and builds `DATABASE_URL` from them at runtime.
- Disable `postgres.enabled` to avoid deploying the bundled database.
- Example: [`values-rds.yaml`](../examples-values/values-rds.yaml).

### 3) Inline `DATABASE_URL`

- Use when you already have the full connection string.
- Set `credentials.rds.enabled: true`, `credentials.rds.databaseUrl.enabled: true`
  and provide `credentials.rds.databaseUrl.databaseUrl`.
- The chart creates a Secret with `DATABASE_URL` and injects only that env var
  into the Deployment (no per-field env vars are added).
- Disable `postgres.enabled` to skip the bundled database.
- Example: [`values-rds-inline.yaml`](../examples-values/values-rds-inline.yaml).

## Database initialization

- `initSql.enabled` mounts a ConfigMap with the SQL bootstrap files (baseline is
  embedded in the chart) and adds an init container to apply them. Override the
  file list under `initSql.files` when you bring your own migrations.
- To reuse an existing Secret that already exposes `DATABASE_URL`, point
  `initSql.databaseUrlSecret.name` to it.
- You can re-enable the legacy post-install Job via `initSql.job.enabled` when
  you prefer to run migrations outside the main pod.

## Ingress and service exposure

- `deployment.ingress` is a list, so you can declare multiple rules. Each entry
  supports `annotations`, `hosts`, `ingressClassName`, and `pathType` (default
  is `Prefix` in the examples).
- `postgres.service.loadBalancer.enabled` flips the PostgreSQL Service type to
  `LoadBalancer`; otherwise it stays `ClusterIP`.

## Files at a glance

- [`values.yaml`](./values.yaml): full list of available settings and defaults.
- [`../examples-values/values-grafana-managed.yaml`](../examples-values/values-grafana-managed.yaml):
  everything enabled with auto-generated credentials and bundled PostgreSQL.
- [`../examples-values/values-grafana-selfhosted.yaml`](../examples-values/values-grafana-selfhosted.yaml):
  similar to the managed example but ready to integrate with your own ingress
  settings.
- [`../examples-values/values-rds.yaml`](../examples-values/values-rds.yaml):
  RDS/external database using an ExternalSecret with username/password.
- [`../examples-values/values-rds-inline.yaml`](../examples-values/values-rds-inline.yaml):
  RDS/external database with an inline `DATABASE_URL`.
