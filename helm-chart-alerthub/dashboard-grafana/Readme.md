# 📊 Grafana Dashboards for PostgreSQL Alerting Data

This repository provides reusable Grafana dashboards designed to visualize alert data stored in a PostgreSQL database used by Grafana Alerting.

---

## 🧠 Background

When using **Grafana Alerting** with **PostgreSQL** as the data storage backend, Grafana stores alert lifecycle information across **three main tables** within the `public` schema:

- `alert_events`: stores each firing/resolved alert event.
- `alert_episodes`: groups repeated alert events for the same rule.
- `alert_state`: represents the current status of active alerts.

This setup allows building powerful dashboards to analyze alert history, detect patterns, and improve alert quality.

---

## 📂 Folder Structure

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
A dashboard showing all columns of the three PostgreSQL alert tables. Useful to understand how Grafana Alerting stores data.

![Captura del dashboard Tables Inspector](./examples-screenshot/tables-inspector.png)

📎 **Tip: Inspect Available Tables and Columns**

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
This dashboard displays all alert events without any filtering. It's ideal for auditing alerts across all namespaces and labels.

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

### 3️⃣ Exclude Alerts with Specific Labels (e.g., `queue`)

This dashboard shows all alerts **except** those that include the `queue` label.  
It's useful when you want to analyze alert history but ignore alerts related to specific systems (e.g., queuing systems or async pipelines).

📸 **Preview:**

![Captura del dashboard Alert History without Queue](./examples-screenshot/alert-history-without-queue.png)

🔗 **Dashboard JSON:** `alert-history-without-queue.json`

📄 **Query Logic Explained:**

- `queue IS NULL`: filters out any alerts that **include** the `queue` label.
- `DISTINCT ON (fingerprint)`: groups multiple repeated alerts (episodes) by their fingerprint, keeping only the most recent event.
- The use of `COALESCE(NULLIF(nodepool, ''), deployment)` allows flexibility between labels depending on which is present.
- The filters `${rule_name}` and `${deployment}` are optional variables you can control from the dashboard UI.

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

### 4️⃣ Only Show Alerts that Include a Specific Label (e.g., `queue`)

This dashboard shows only alerts that **do** contain the `queue` label.  
It’s ideal for monitoring or debugging queue-specific issues independently from the rest of the alerting noise.

📸 **Preview:**

![Captura del dashboard Only Queue Alerts](./examples-screenshot/only-queue-alerts.png)

🔗 **Dashboard JSON:** `only-queue-alerts.json`

📄 **Query Logic Explained:**

- `queue IS NOT NULL`: selects only alerts that include the `queue` label.
- `DISTINCT ON (fingerprint)`: ensures that only the most recent alert event is shown per fingerprint.
- `COALESCE(NULLIF(nodepool, ''), deployment)` makes the query flexible in case either `nodepool` or `deployment` is used.
- `${rule_name}` and `${deployment}` are dashboard variables that allow filtering results interactively.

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


## 💡 Use Cases & Ideas

- Explore historical alerts grouped by label, namespace, team, or service.
- Identify noisy alerts using the `total_fires` field from `alert_state`.
- Create dashboards filtered by severity (`labels.severity`) or source cluster.
- Cross-reference alert fingerprint with logs or traces.
