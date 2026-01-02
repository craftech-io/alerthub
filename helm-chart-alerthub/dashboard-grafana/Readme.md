# 📊 Dashboards de Grafana para datos de alertas en PostgreSQL

Este repositorio incluye dashboards reutilizables de **Grafana** diseñados para visualizar y analizar alertas almacenadas en una base de datos **PostgreSQL** (usada como backend de persistencia para eventos de **Grafana Alerting**).

---

## 🧠 Contexto

Cuando se utiliza **Grafana Alerting** con **PostgreSQL** como almacenamiento, Grafana registra el ciclo de vida de las alertas en **tres tablas principales** dentro del esquema `public`:

- `alert_events`: almacena cada evento de alerta (por ejemplo `firing` y `resolved`).
- `alert_episodes`: agrupa eventos repetidos de una misma alerta/regla a lo largo del tiempo.
- `alert_state`: representa el estado actual de las alertas activas (lo “vigente” en este momento).

Con esta estructura es posible construir dashboards potentes para **auditar historial**, **detectar patrones**, y **mejorar la calidad de alertas** (ruido vs señal) a partir de datos reales.

---

## 📂 Estructura de Carpetas

```plaintext
dashboard-grafana/
├── Readme.md
├── examples-dashboard/
│   ├── full-alert-history.json
│   ├── alert-history-without-queue.json
│   ├── only-queue-alerts.json
│   └── tables-inspector.json
└── examples-screenshot/
    ├── tables-inspector.png
    ├── full-alert-history.png
    ├── alert-history-without-queue.png
    └── only-queue-alerts.png
```

---

## 📋 Dashboard Overviews

### 1️⃣ Tables Inspector Dashboard
Un dashboard que muestra todas las columnas de las tres tablas de alertas en PostgreSQL. Es útil para entender cómo Grafana Alerting almacena los datos.

![Captura del dashboard Tables Inspector](./examples-screenshot/tables-inspector.png)

📎 **Tip: tablas y columnas disponibles**

**List tables:**

```sql
SELECT table_schema, table_name
FROM information_schema.tables
WHERE table_schema = 'public';
```

**List columns of a table:**
```sql
SELECT column_name, data_type
FROM information_schema.columns
WHERE table_name = 'alert_events';
```

### 2️⃣ Full Alert History
Este dashboard muestra todos los eventos de alerta sin aplicar ningún tipo de filtro. Es ideal para auditar alertas a través de todos los namespaces y labels.

![Captura del dashboard Full Alert History](./examples-screenshot/full-alert-history.png)

🔗 **Dashboard JSON:** `full-alert-history.json`

**Sample SQL:**
```sql
SELECT 
  received_at,
  fingerprint,
  rule_name,
  status,
  starts_at,
  ends_at,
  labels,
  annotations
FROM public.alert_events
ORDER BY received_at DESC
LIMIT 50;

```

### 3️⃣ Excluir alertas con labels específicos (por ejemplo, `queue`)

Este dashboard muestra todas las alertas **excepto** aquellas que incluyen el label `queue`.  
Es útil cuando querés analizar el historial de alertas pero **ignorando** las relacionadas a ciertos sistemas (por ejemplo colas de mensajería o pipelines asíncronos).

📸 **Preview:**

![Captura del dashboard Alert History without Queue](./examples-screenshot/alert-history-without-queue.png)

🔗 **Dashboard JSON:** `alert-history-without-queue.json`

📄 **Lógica de la consulta (Query) explicada:**

- `queue IS NULL`: excluye las alertas que **incluyen** el label `queue`.
- `DISTINCT ON (fingerprint)`: agrupa alertas repetidas (episodios) por su `fingerprint`, conservando solo el evento más reciente.
- El uso de `COALESCE(NULLIF(nodepool, ''), deployment)` permite flexibilidad entre labels, utilizando el que esté presente.
- Los filtros `${rule_name}` y `${deployment}` son variables opcionales que podés controlar desde la UI del dashboard.

📄 **SQL Query:**

```sql
WITH last_by_fp AS (
  SELECT DISTINCT ON (fingerprint)
    fingerprint, status, queue, received_at,
    COALESCE(NULLIF(nodepool, ''), deployment) AS deployment
  FROM alert_events
  WHERE queue IS NULL
    AND rule_name ILIKE COALESCE(NULLIF('${rule_name:raw}', ''), '%')
    AND COALESCE(NULLIF(nodepool, ''), deployment) ILIKE COALESCE(NULLIF('${deployment:raw}', ''), '%')
  ORDER BY fingerprint, received_at DESC
)
SELECT COUNT(*)::int AS firing_count
FROM last_by_fp
WHERE status = 'firing'
  AND deployment IS NOT NULL;
```

### 4️⃣ Mostrar solo alertas que incluyan un label específico (por ejemplo, `queue`)

Este dashboard muestra únicamente las alertas que **sí** contienen el label `queue`.  
Es ideal para monitorear o depurar problemas específicos de colas de mensajería, aislándolos del resto del “ruido” de alertas.

📸 **Preview:**

![Captura del dashboard Only Queue Alerts](./examples-screenshot/only-queue-alerts.png)

🔗 **Dashboard JSON:** `only-queue-alerts.json`

📄 **Lógica de la consulta (Query) explicada:**

- `queue IS NOT NULL`: selecciona solo las alertas que incluyen el label `queue`.
- `DISTINCT ON (fingerprint)`: asegura que se muestre únicamente el evento más reciente por cada `fingerprint`.
- `COALESCE(NULLIF(nodepool, ''), deployment)` vuelve la consulta flexible en caso de que se use `nodepool` o `deployment`.
- `${rule_name}` y `${deployment}` son variables del dashboard que permiten filtrar resultados de forma interactiva.


📄 **SQL Query:**

```sql
WITH last_by_fp AS (
  SELECT DISTINCT ON (fingerprint)
    fingerprint, status, queue, received_at,
    COALESCE(NULLIF(nodepool, ''), deployment) AS deployment
  FROM alert_events
  WHERE queue IS NOT NULL
    AND rule_name ILIKE COALESCE(NULLIF('${rule_name:raw}', ''), '%')
    AND COALESCE(NULLIF(nodepool, ''), deployment) ILIKE COALESCE(NULLIF('${deployment:raw}', ''), '%')
  ORDER BY fingerprint, received_at DESC
)
SELECT COUNT(*)::int AS firing_count
FROM last_by_fp
WHERE status = 'firing'
  AND deployment IS NOT NULL;
```


## 💡 Casos de uso e ideas

- Explorar alertas históricas agrupadas por label, namespace, equipo (`team`) o servicio (`service`).
- Identificar alertas ruidosas usando el campo `total_fires` de `alert_state`.
- Crear dashboards filtrados por severidad (`labels.severity`) o por clúster de origen.
- Cruzar el `fingerprint` de una alerta con logs (Loki) o trazas (Tempo) para acelerar el análisis.

