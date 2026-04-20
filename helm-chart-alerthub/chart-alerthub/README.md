# Chart de Helm de Alerthub

Este chart despliega todos los componentes necesarios para ejecutar **Alerthub** en Kubernetes:

- **API** (Deployment) y su **Service**
- **Ingress** opcional para exponer el servicio hacia afuera
- **PostgreSQL interna (opcional)** (cuando querés una instalación “todo en uno”)
- **PostgreSQL externa (opcional)** cuando querés una instalación con una base de datos externa
- Componentes auxiliares para **inicializar el esquema** de la base (SQL bootstrap / migraciones)

Para empezar rápido, usá los ejemplos de `../examples-values/` como base y ajustá los valores según tu entorno (Grafana Managed vs Self-hosted, Postgres embebido vs RDS, Ingress, etc.).


## Prerequisitos

- Helm 3.8 or newer
- Kubernetes 1.23+ (Ingress controller required if you expose the API)


## Quick start

1. Copiá un archivo de valores de ejemplo y adaptalo a tu entorno:

   ```bash
   cp ../examples-values/values-grafana-managed.yaml my-values.yaml
   $EDITOR my-values.yaml
   ```

2. Instalá el chart en el namespace que elijas:

   ```bash
   helm install alerthub ./chart-alerthub -f my-values.yaml \
     --namespace alerthub-demo --create-namespace
   ```

## Cómo elegir el flujo de credenciales

Alerthub soporta **tres formas** de manejar credenciales. Elegí la que mejor se adapte a tu infraestructura y **deshabilitá las demás** para evitar configuraciones redundantes.

### 1) Credenciales autogeneradas (PostgreSQL embebido)

- Habilitá `credentials.autoGenerate.enabled` (por defecto en `values-grafana-managed.yaml`
  y `values-grafana-selfhosted.yaml`). El chart genera un **Secret** con:
  - Credenciales de PostgreSQL: `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB`
  - Credenciales HTTP Basic para Grafana: `AUTH_BASIC_USER`, `AUTH_BASIC_PASS`
- Usalo junto con `postgres.enabled: true` para desplegar el PostgreSQL embebido (StatefulSet) incluido en el chart.
- Podés sobrescribir `credentials.autoGenerate.secretName` para reutilizar el nombre de un Secret existente, o ajustar longitudes/valores de contraseñas en `credentials.autoGenerate.postgres` y `.basicAuth`.
- El Secret autogenerado se marca con `helm.sh/resource-policy: keep` para evitar rotar la contraseña de PostgreSQL al desinstalar/reinstalar mientras se reutiliza el mismo PVC.

### 2) Secret externo con usuario/contraseña (estilo RDS)

- Usalo cuando las credenciales de base están en un **secreto externo** y solo disponés de `username` y `password`.
- Configurá `credentials.rds.enabled: true` y `credentials.rds.externalSecret.enabled: true`. Definí:
  - `credentials.rds.externalSecret.name`: Secret existente en Kubernetes que contiene `username` y `password`
  - `credentials.rds.externalSecret.connection`: datos no sensibles (`host`, `port`, `database`) usados para armar `DATABASE_URL` dentro del pod
- El chart conecta ese Secret al Deployment, inyecta los campos individuales como variables de entorno y construye `DATABASE_URL` en tiempo de ejecución.
- Deshabilitá `postgres.enabled` para evitar desplegar la base embebida.
- Ejemplo: [`values-rds.yaml`](../examples-values/values-rds.yaml).

### 3) `DATABASE_URL` inline

- Usalo cuando ya tenés la cadena de conexión completa.
- Configurá `credentials.rds.enabled: true`, `credentials.rds.databaseUrl.enabled: true`
  y definí `credentials.rds.databaseUrl.databaseUrl`.
- El chart crea un Secret con `DATABASE_URL` e inyecta únicamente esa variable en el Deployment (no se agregan variables por campo).
- Deshabilitá `postgres.enabled` para omitir la base embebida.
- Ejemplo: [`values-rds-inline.yaml`](../examples-values/values-rds-inline.yaml).

## Inicialización de base de datos

- `initSql.enabled` ejecuta las migraciones antes del arranque de la aplicación, corriendo `/app/alerthub migrate` y leyendo los archivos SQL desde `/app/migrations` dentro de la imagen de Alerthub.
- Para reutilizar un Secret existente que ya expone `DATABASE_URL`, configurar `initSql.databaseUrlSecret.name` apuntando a ese Secret.
- Se puede volver a habilitar el Job legacy post-install mediante `initSql.job.enabled` cuando se prefiera ejecutar las migraciones fuera del pod principal.


## Ingress y exposición del servicio

- `deployment.ingress` es una lista, por lo que podés declarar múltiples reglas. Cada entrada soporta `annotations`, `hosts`, `ingressClassName` y `pathType` (por defecto `Prefix` en los ejemplos).
- `postgres.service.loadBalancer.enabled` cambia el Service de PostgreSQL a tipo `LoadBalancer`; si está deshabilitado, se mantiene como `ClusterIP`.

## Archivos relevantes

- [`values.yaml`](./values.yaml): lista completa de opciones disponibles y valores por defecto.
- [`../examples-values/values-postgres-internal.yaml`](../examples-values/values-postgres-internal.yaml):ejemplo con credenciales autogeneradas y PostgreSQL embebido.
- [`../examples-values/values-rds.yaml`](../examples-values/values-rds.yaml):base externa (RDS) usando un Secret existente con usuario/contraseña.

## Troubleshooting

- Error `password authentication failed for user "alerthub"` en despliegues con `postgres.persistence.enabled: true`:
  - Verificá que el Secret de credenciales y el PVC pertenezcan al mismo ciclo de vida.
  - Si el PVC ya tenía una inicialización previa con otra contraseña, podés:
    - recuperar/restaurar el Secret original, o
    - borrar el PVC para reinicializar PostgreSQL desde cero (esto elimina datos).
