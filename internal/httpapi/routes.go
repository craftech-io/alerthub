package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"alerthub/internal/config"
	"alerthub/internal/fingerprint"
	"alerthub/internal/ingest"
	"alerthub/internal/store"
	"alerthub/pkg/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type amAlert struct {
	Status       string            `json:"status"`
	Labels       map[string]string `json:"labels"`
	Annotations  map[string]any    `json:"annotations"`
	StartsAt     time.Time         `json:"startsAt"`
	EndsAt       time.Time         `json:"endsAt"`
	GeneratorURL string            `json:"generatorURL"`
	Fingerprint  string            `json:"fingerprint"`
	Values       map[string]any    `json:"values"`
}

type amWrapper struct {
	ExternalURL string    `json:"externalURL"`
	Alerts      []amAlert `json:"alerts"`
}

var reRuleUID = regexp.MustCompile(`/alerting/grafana/([^/]+)/view`)

type timeZoneStore struct {
	mu   sync.RWMutex
	name string
	loc  *time.Location
}

type homeTrendItem struct {
	Day      string `json:"day"`
	DayLabel string `json:"day_label"`
	Total    int64  `json:"total"`
}

func newTimeZoneStore(defaultTimeZone string) *timeZoneStore {
	store := &timeZoneStore{}
	if err := store.Set(defaultTimeZone); err != nil {
		store.mu.Lock()
		store.name = "ART"
		store.loc = time.FixedZone("ART", -3*60*60)
		store.mu.Unlock()
	}
	return store
}

func (s *timeZoneStore) Set(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("timezone vacía")
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.name = name
	s.loc = loc
	s.mu.Unlock()
	return nil
}

func (s *timeZoneStore) Location() *time.Location {
	s.mu.RLock()
	loc := s.loc
	s.mu.RUnlock()
	if loc != nil {
		return loc
	}
	return time.FixedZone("ART", -3*60*60)
}

func (s *timeZoneStore) Name() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.name
}

func RegisterRoutes(mux *http.ServeMux, cfg config.Config, db *pgxpool.Pool) {
	timezones := newTimeZoneStore(cfg.TimeZone)
	staticFS := http.FileServer(http.Dir("web/static"))
	mux.Handle("/static/", http.StripPrefix("/static/", staticFS))

	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		html := `<!DOCTYPE html>
<html lang="es">
  <head>
    <meta charset="UTF-8" />
    <title>Administrar alertas</title>
    <style>
      :root { color-scheme: dark; }
      body { font-family: system-ui, sans-serif; padding: 2rem; background: #0b1220; color: #f9fafb; }
      .back-link { display:inline-flex; align-items:center; gap:6px; text-decoration:none; background:#111827; border:1px solid #334155; color:#cbd5e1; padding:6px 10px; border-radius:999px; font-size:12px; margin-bottom: 1rem; }
      .back-link:hover { border-color:#60a5fa; color:#e2e8f0; background:#0f172a; }
      .admin-header { display:flex; align-items:flex-start; justify-content:space-between; gap:1rem; flex-wrap:wrap; margin-bottom: 0.5rem; }
      .title-wrap { min-width: 280px; }
      h1 { margin: 0; }
      .subtitle { margin: 0.45rem 0 0 0; color: #cbd5e1; max-width: 56rem; }
      .timezone-card { display:flex; align-items:center; gap:0.5rem; flex-wrap:wrap; padding:0.65rem 0.75rem; border:1px solid #334155; border-radius:12px; background:#111827; box-shadow: inset 0 1px 0 rgba(255,255,255,0.03); }
      .timezone-card label { font-size: 0.82rem; color: #93c5fd; font-weight: 600; }
      .timezone-card select { min-width: 290px; max-width: 380px; padding: 0.42rem 0.52rem; border-radius: 8px; border:1px solid #334155; background:#0f172a; color:#e5e7eb; }
      .timezone-card button { background: #2563eb; color: white; border: 1px solid #3b82f6; border-radius: 0.45rem; padding: 0.38rem 0.65rem; cursor: pointer; font-weight: 600; font-size: 0.8rem; }
      .timezone-card button:hover { background: #1d4ed8; border-color: #60a5fa; }
      .timezone-current { font-size: 0.78rem; color:#93c5fd; width: 100%; margin-top: 0.1rem; }
      table { width: 100%; border-collapse: collapse; margin-top: 1rem; }
      th, td { padding: 0.75rem 0.5rem; border-bottom: 1px solid #1f2937; text-align: left; }
      th { background: #111827; }
      tr:nth-child(even) td { background: #0f172a; }
      code { background: #111827; padding: 0.2rem 0.35rem; border-radius: 0.35rem; }
      button { background: #ef4444; color: white; border: none; border-radius: 0.5rem; padding: 0.5rem 0.9rem; cursor: pointer; font-weight: 600; }
      button:hover { background: #dc2626; }
      .status { margin-top: 0.75rem; font-size: 0.95rem; }
      .status--ok { color: #22c55e; }
      .status--error { color: #fca5a5; }
    </style>
  </head>
  <body>
    <a class="back-link" href="/">← Back to Home</a>
    <header class="admin-header">
      <div class="title-wrap">
        <h1>Alertas activas</h1>
        <p class="subtitle">Las alertas que siguen en estado <em>firing</em> pueden cerrarse manualmente. Se agrega la marca "eliminacion manual" para distinguirlas.</p>
      </div>
      <section class="timezone-card" aria-label="Configuración de zona horaria">
        <label for="tz-select">Zona horaria</label>
        <select id="tz-select"></select>
        <button type="button" onclick="saveTimezone()">Guardar</button>
        <small id="tz-current" class="timezone-current"></small>
      </section>
    </header>
    <div class="status" id="status"></div>
    <table aria-label="Alertas activas">
      <thead>
        <tr>
          <th>Tiempo activo</th>
          <th>Fingerprint</th>
          <th>Nombre</th>
          <th>Descripci&oacute;n</th>
          <th>Acciones</th>
        </tr>
      </thead>
      <tbody id="alert-body">
        <tr><td colspan="5">Cargando alertas...</td></tr>
      </tbody>
    </table>

    <script>
      function formatDuration(seconds) {
        const mins = Math.floor(seconds / 60);
        const hours = Math.floor(mins / 60);
        const days = Math.floor(hours / 24);
        if (days > 0) return days + 'd ' + (hours % 24) + 'h';
        if (hours > 0) return hours + 'h ' + (mins % 60) + 'm';
        if (mins > 0) return mins + 'm';
        return Math.max(0, Math.floor(seconds)) + 's';
      }

      async function loadAlerts() {
        const body = document.getElementById('alert-body');
        body.innerHTML = '<tr><td colspan="5">Cargando alertas...</td></tr>';
        try {
          const res = await fetch('/admin/active-alerts');
          if (!res.ok) throw new Error('No se pudieron cargar las alertas');
          const data = await res.json();
          const alerts = data.alerts || [];
          if (!alerts.length) {
            body.innerHTML = '<tr><td colspan="5">No hay alertas activas</td></tr>';
            return;
          }
          body.innerHTML = alerts.map(function(a) {
            return '<tr>' +
              '<td>' + formatDuration(a.duration_seconds) + '</td>' +
              '<td><code>' + a.fingerprint + '</code></td>' +
              '<td>' + a.rule_name + '</td>' +
              '<td>' + (a.description || '—') + '</td>' +
              '<td><button data-fp="' + a.fingerprint + '" onclick="resolveAlert(this.dataset.fp)">Resolver manualmente</button></td>' +
            '</tr>';
          }).join('');
        } catch (err) {
          body.innerHTML = '<tr><td colspan="5">' + err.message + '</td></tr>';
        }
      }

      let timezoneCatalog = [];

      function getTimezoneOffsetLabel(zone) {
        try {
          const parts = new Intl.DateTimeFormat('en-US', {
            timeZone: zone,
            hour: '2-digit',
            minute: '2-digit',
            timeZoneName: 'shortOffset',
            hour12: false
          }).formatToParts(new Date());
          const tzPart = parts.find(function(part) { return part.type === 'timeZoneName'; });
          if (!tzPart || !tzPart.value) return 'UTC±00:00';
          const normalized = tzPart.value.replace('GMT', 'UTC');
          return normalized === 'UTC' ? 'UTC±00:00' : normalized;
        } catch (err) {
          return 'UTC';
        }
      }

      function offsetLabelToMinutes(offsetLabel) {
        const match = (offsetLabel || '').match(/^UTC([+-])(\d{1,2})(?::(\d{2}))?$/);
        if (!match) return 0;
        const sign = match[1] === '-' ? -1 : 1;
        const hours = parseInt(match[2], 10) || 0;
        const mins = parseInt(match[3] || '0', 10) || 0;
        return sign * ((hours * 60) + mins);
      }

      function timezoneDisplayName(zone) {
        return zone.replace(/_/g, ' ').split('/').slice(-2).join(' / ');
      }

      function populateTimezoneOptions(selectedTimezone) {
        const select = document.getElementById('tz-select');
        const defaults = [
          'UTC',
          'America/New_York',
          'America/Chicago',
          'America/Denver',
          'America/Los_Angeles',
          'America/Bogota',
          'America/Lima',
          'America/Santiago',
          'America/Argentina/Buenos_Aires',
          'America/Sao_Paulo',
          'Europe/Madrid'
        ];
        let zones = defaults.slice();
        if (typeof Intl !== 'undefined' && typeof Intl.supportedValuesOf === 'function') {
          try {
            const supported = Intl.supportedValuesOf('timeZone');
            if (Array.isArray(supported) && supported.length) {
              zones = supported;
            }
          } catch (err) {
            // usa defaults
          }
        }

        if (selectedTimezone && !zones.includes(selectedTimezone)) {
          zones = [selectedTimezone].concat(zones);
        }

        timezoneCatalog = zones.map(function(zone) {
          const offset = getTimezoneOffsetLabel(zone);
          const label = offset + ' · ' + timezoneDisplayName(zone);
          const offsetMinutes = offsetLabelToMinutes(offset);
          return { zone: zone, label: label, offsetMinutes: offsetMinutes };
        });

        timezoneCatalog.sort(function(a, b) {
          const aNeg = a.offsetMinutes < 0;
          const bNeg = b.offsetMinutes < 0;
          if (aNeg && bNeg) return b.offsetMinutes - a.offsetMinutes;
          if (aNeg !== bNeg) return aNeg ? -1 : 1;
          if (a.offsetMinutes !== b.offsetMinutes) return a.offsetMinutes - b.offsetMinutes;
          return a.zone.localeCompare(b.zone);
        });

        select.innerHTML = timezoneCatalog.map(function(item) {
          const safeZone = item.zone.replace(/"/g, '&quot;');
          const safeLabel = item.label.replace(/"/g, '&quot;');
          const selected = item.zone === selectedTimezone ? ' selected' : '';
          return '<option value="' + safeZone + '"' + selected + '>' + safeLabel + ' (' + safeZone + ')</option>';
        }).join('');

        if (!select.value && timezoneCatalog.length) {
          select.value = timezoneCatalog[0].zone;
        }
      }

      async function loadTimezone() {
        try {
          const res = await fetch('/admin/settings/timezone');
          if (!res.ok) throw new Error('No se pudo cargar la zona horaria');
          const data = await res.json();
          populateTimezoneOptions(data.timezone || '');
          const currentZone = data.timezone || '-';
          const currentOffset = currentZone && currentZone !== '-' ? ' (' + getTimezoneOffsetLabel(currentZone) + ')' : '';
          document.getElementById('tz-current').textContent = 'Actual: ' + currentZone + currentOffset;
        } catch (err) {
          document.getElementById('tz-current').textContent = err.message;
        }
      }

      async function saveTimezone() {
        const statusEl = document.getElementById('status');
        statusEl.textContent = '';
        const timezone = (document.getElementById('tz-select').value || '').trim();
        try {
          const res = await fetch('/admin/settings/timezone', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ timezone })
          });
          if (!res.ok) {
            const msg = await res.text();
            throw new Error(msg || 'No se pudo guardar la zona horaria');
          }
          const data = await res.json();
          populateTimezoneOptions(data.timezone || '');
          const offset = data.timezone ? ' (' + getTimezoneOffsetLabel(data.timezone) + ')' : '';
          document.getElementById('tz-current').textContent = 'Actual: ' + (data.timezone || '-') + offset;
          statusEl.textContent = 'Zona horaria actualizada a ' + (data.timezone || '-') + offset;
          statusEl.className = 'status status--ok';
        } catch (err) {
          statusEl.textContent = err.message;
          statusEl.className = 'status status--error';
        }
      }

      async function resolveAlert(fingerprint) {
        const statusEl = document.getElementById('status');
        statusEl.textContent = '';
        try {
          const res = await fetch('/admin/alerts/resolve?fingerprint=' + encodeURIComponent(fingerprint), { method: 'POST' });
          if (!res.ok) {
            const msg = await res.text();
            throw new Error(msg || 'No se pudo resolver la alerta');
          }
          statusEl.textContent = 'Alerta ' + fingerprint + ' marcada como resuelta (eliminacion manual).';
          statusEl.className = 'status status--ok';
          loadAlerts();
        } catch (err) {
          statusEl.textContent = err.message;
          statusEl.className = 'status status--error';
        }
      }

      loadTimezone();
      loadAlerts();
      setInterval(loadAlerts, 30000);
    </script>
  </body>
</html>`

		_, _ = w.Write([]byte(html))
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		totalEvents, err := store.CountAlertEvents(r.Context(), db)
		if err != nil {
			log.Printf("failed to fetch total alert events: %v", err)
			totalEvents = 0
		}

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		html := `<!DOCTYPE html>
<html lang="es">
  <head>
    <meta charset="utf-8" />
    <title>Estado de Alerthub</title>
	<link href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=Space+Grotesk:wght@500;600;700&display=swap" rel="stylesheet">
    <style>
      :root { color-scheme: dark; }
      body { font-family: Inter, system-ui, sans-serif; padding: 2rem; background: radial-gradient(circle at 20% 10%, #0f172a 0%, #060a12 38%, #04070d 100%); color: #f8fafc; position: relative; min-height: 100vh; letter-spacing: 0.01em; }
      a { color: #7dd3fc; }
      .home-layout { display: grid; grid-template-columns: minmax(300px, 1fr) minmax(400px, 560px); gap: 0.9rem; align-items: stretch; min-height: calc(100vh - 4rem); }
      .home-left { display: flex; }
      .home-right { display: flex; flex-direction: column; gap: 1.25rem; justify-content: flex-start; height: 100%; }
      .glass-card { background: linear-gradient(135deg, rgba(15, 23, 42, 0.72), rgba(15, 23, 42, 0.48)); border: 1px solid rgba(125, 211, 252, 0.2); border-radius: 16px; box-shadow: 0 20px 60px rgba(2, 6, 23, 0.55); backdrop-filter: blur(14px); -webkit-backdrop-filter: blur(14px); }
      .summary-panel { width: 100%; height: 100%; padding: 1.1rem; display: flex; flex-direction: column; gap: 0.95rem; position: relative; background: transparent; border: 1px solid transparent; box-shadow: none; backdrop-filter: none; -webkit-backdrop-filter: none; overflow: visible; }
      .summary-panel::before { content: ""; position: absolute; left: 0; right: 0; top: 0; bottom: calc(-1 * var(--alerthub-border-shift, 0px)); border-radius: 16px; border: 1px solid rgba(125, 211, 252, 0.2); background: linear-gradient(135deg, rgba(15, 23, 42, 0.72), rgba(15, 23, 42, 0.48)); box-shadow: 0 20px 60px rgba(2, 6, 23, 0.55); pointer-events: none; z-index: 0; }
      .summary-panel > * { position: relative; z-index: 1; }
      .brand-row { display: flex; align-items: center; gap: 0.85rem; margin-bottom: 0.2rem; }
      .brand-logo { display: block; height: 54px; width: auto; filter: drop-shadow(0 0 16px rgba(56, 189, 248, 0.25)); }
      .brand-title { margin: 0; font-family: "Space Grotesk", Inter, sans-serif; font-size: 1.35rem; font-weight: 700; color: #f0f9ff; letter-spacing: 0.015em; }
      .brand-subtitle { margin: 0; color: #94a3b8; font-size: 0.9rem; }
      .summary-window { margin: 0; color: #cbd5e1; font-size: 0.85rem; text-transform: uppercase; letter-spacing: 0.09em; display: flex; align-items: center; gap: 0.6rem; }
      .summary-window select { background: rgba(15, 23, 42, 0.9); border: 1px solid rgba(125, 211, 252, 0.25); border-radius: 999px; color: #cfefff; font-size: 0.8rem; padding: 0.3rem 0.7rem; min-width: 150px; }
      .overview-grid { display: grid; gap: 0.6rem; grid-template-columns: repeat(2, minmax(140px, 1fr)); max-width: 340px; }
      .overview-item { background: rgba(15, 23, 42, 0.7); border: 1px solid rgba(148, 163, 184, 0.24); border-radius: 12px; padding: 0.75rem; }
      .overview-item-label { margin: 0; color: #94a3b8; font-size: 0.76rem; text-transform: uppercase; letter-spacing: 0.08em; }
      .overview-item-value { margin: 0.35rem 0 0 0; font-family: "Space Grotesk", Inter, sans-serif; font-size: 1.25rem; font-weight: 700; color: #e2e8f0; }
      .chart-panel { background: rgba(15, 23, 42, 0.62); border: 1px solid rgba(125, 211, 252, 0.18); border-radius: 12px; padding: 0.85rem; height: 760px; display: flex; flex-direction: column; overflow: hidden; }
      .chart-panel h3 { margin: 0 0 0.35rem 0; font-family: "Space Grotesk", Inter, sans-serif; color: #e0f2fe; }
      .chart-hint { margin: 0 0 0.7rem 0; font-size: 0.76rem; color: #94a3b8; }
      .daily-chart { height: 220px; border: 1px solid rgba(148, 163, 184, 0.2); border-radius: 10px; padding: 0.65rem; overflow-x: auto; overflow-y: hidden; display: flex; align-items: flex-end; gap: 0.5rem; background: rgba(15, 23, 42, 0.88); }
      .bar-wrap { min-width: 42px; display: flex; flex-direction: column; align-items: center; gap: 0.34rem; }
      .bar-wrap.is-clickable { cursor: pointer; }
      .bar-wrap.is-selected .bar-fill { outline: 2px solid rgba(251, 191, 36, 0.95); box-shadow: 0 0 10px rgba(251, 191, 36, 0.55); }
      .bar-wrap.is-selected .bar-label { color: #fde68a; font-weight: 700; }
      .bar-value { font-size: 0.72rem; color: #ecfeff; font-family: "Space Grotesk", Inter, sans-serif; font-weight: 700; line-height: 1; text-shadow: 0 1px 2px rgba(2, 6, 23, 0.9); pointer-events: none; user-select: none; }
      .bar-column { width: 26px; height: 170px; display: flex; align-items: flex-end; }
      .bar-fill { width: 100%; min-height: 20px; border-radius: 6px 6px 2px 2px; background: linear-gradient(180deg, #22d3ee 0%, #3b82f6 70%, #4338ca 100%); box-shadow: 0 0 8px rgba(56, 189, 248, 0.4); display: flex; align-items: center; justify-content: center; }
      .bar-label { font-size: 0.62rem; color: #94a3b8; transform: rotate(-38deg); transform-origin: top center; white-space: nowrap; margin-top: 0.3rem; }
      .chart-empty { color: #64748b; font-style: italic; font-size: 0.85rem; }
      .history-header { margin: 0.95rem 0 0.45rem 0; display: flex; align-items: center; justify-content: space-between; gap: 0.5rem; }
      .history-title { margin: 0; font-family: "Space Grotesk", Inter, sans-serif; color: #cfefff; font-size: 0.98rem; }
      .history-count { color: #94a3b8; font-size: 0.76rem; letter-spacing: 0.02em; }
      .history-list { width: 100%; height: 520px; overflow-y: auto; overflow-x: hidden; border-radius: 10px; border: 1px solid rgba(148, 163, 184, 0.2); }
      .history-table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 0.72rem; }
      .history-table th { text-align: left; color: #94a3b8; font-weight: 600; padding: 0.32rem 0.4rem; border-bottom: 1px solid rgba(148, 163, 184, 0.22); white-space: nowrap; }
      .history-table td { padding: 0.36rem 0.4rem; color: #cbd5e1; border-bottom: 1px solid rgba(148, 163, 184, 0.14); vertical-align: top; }
      .history-table td:nth-child(1), .history-table th:nth-child(1) { width: 24%; }
      .history-table td:nth-child(2), .history-table th:nth-child(2) { width: 26%; }
      .history-table td:nth-child(3), .history-table th:nth-child(3) { width: 34%; }
      .history-table td:nth-child(4), .history-table th:nth-child(4) { width: 16%; }
      .history-clip { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; display: block; }
      .history-action { position: relative; display: inline-flex; max-width: 100%; }
      .history-link-btn { appearance: none; background: transparent; border: none; color: #cbd5e1; padding: 0; margin: 0; width: auto; text-align: left; cursor: pointer; font-size: inherit; font-family: inherit; }
      .history-link-btn:hover { color: #e2e8f0; text-decoration: underline; }
      .history-menu { display: none; position: absolute; left: 0; top: calc(100% + 4px); min-width: 170px; background: #0f172a; border: 1px solid rgba(125, 211, 252, 0.3); border-radius: 8px; padding: 0.3rem; z-index: 10; }
      .history-menu.open { display: flex; flex-direction: column; gap: 0.2rem; }
      .history-menu a { color: #e2e8f0; text-decoration: none; font-size: 0.72rem; padding: 0.35rem 0.45rem; border-radius: 6px; }
      .history-menu a:hover { background: rgba(59, 130, 246, 0.22); color: #dbeafe; }
      .status-pill { display: inline-flex; align-items: center; justify-content: center; padding: 0.1rem 0.45rem; border-radius: 999px; font-size: 0.64rem; font-weight: 700; text-transform: uppercase; letter-spacing: 0.04em; }
      .status-firing { background: rgba(239, 68, 68, 0.2); color: #fecaca; border: 1px solid rgba(248, 113, 113, 0.35); }
      .status-resolved { background: rgba(16, 185, 129, 0.18); color: #a7f3d0; border: 1px solid rgba(52, 211, 153, 0.32); }
      .active-alerts-card, .quick-search-card, .report-card { padding: 1.2rem 1.3rem; max-width: 560px; width: 100%; }
      .active-head { display: flex; flex-direction: column; align-items: flex-start; gap: 0.5rem; margin-bottom: 0.7rem; text-align: left; }
      .active-head h2 { margin: 0; font-family: "Space Grotesk", Inter, sans-serif; font-size: 1.1rem; }
      .firing-pill { display: inline-flex; align-items: center; justify-content: center; background: rgba(127, 29, 29, 0.55); border: 1px solid rgba(248, 113, 113, 0.45); border-radius: 999px; padding: 0.35rem 0.9rem; min-width: 90px; }
      .firing-pill strong { font-family: "Space Grotesk", Inter, sans-serif; color: #ef4444; font-size: 1.5rem; line-height: 1; }
      .active-table-wrap { border: 1px solid rgba(148, 163, 184, 0.2); border-radius: 10px; overflow: hidden; }
      .active-table-scroll { max-height: 160px; overflow-y: auto; }
      .active-table { width: 100%; border-collapse: collapse; table-layout: fixed; font-size: 0.76rem; }
      .active-table th, .active-table td { padding: 0.4rem 0.5rem; border-bottom: 1px solid rgba(148, 163, 184, 0.16); text-align: left; }
      .active-table th { color: #94a3b8; font-weight: 600; background: rgba(15, 23, 42, 0.9); }
      .active-table td { color: #e2e8f0; }
      .active-table th:nth-child(1), .active-table td:nth-child(1) { width: 50%; }
      .active-table th:nth-child(2), .active-table td:nth-child(2) { width: 30%; }
      .active-table th:nth-child(3), .active-table td:nth-child(3) { width: 20%; text-align: right; color: #fca5a5; font-family: "Space Grotesk", Inter, sans-serif; }
      .active-empty { padding: 0.8rem; color: #64748b; font-style: italic; font-size: 0.85rem; }
      .quick-search-head { display: flex; justify-content: space-between; align-items: center; gap: 0.75rem; flex-wrap: wrap; }
      .quick-search-head h2, .report-card h2 { margin: 0; font-family: "Space Grotesk", Inter, sans-serif; font-size: 1.1rem; letter-spacing: 0.01em; }
      .quick-search-head .nav-link { margin: 0; }
      .quick-search-card p, .report-card p { margin: 0.55rem 0 0.9rem 0; color: #cbd5e1; font-size: 0.9rem; }
      .report-card { margin-top: auto; }
      .search-bubbles { display: grid; grid-template-columns: 1fr 180px; gap: 0.75rem; }
      .search-bubble { border: 1px solid #334155; border-radius: 999px; background: #1f2937; color: #f9fafb; padding: 0.7rem 1rem; font-size: 0.95rem; width: 100%; box-sizing: border-box; }
      .quick-search-card button { margin-top: 1rem; }
      .nav-link { display:inline-block; margin: 0.25rem 0 0.85rem; color:#7dd3fc; font-weight:600; text-decoration:none; }
      .form-row { display: flex; gap: 1rem; flex-wrap: wrap; }
      .form-row + .form-row { margin-top: 1rem; }
      .field { display: flex; flex-direction: column; flex: 1 1 140px; gap: 1rem; }
      label { font-weight: 600; margin-bottom: 0.35rem; color: #f9fafb; }
      select { font-size: 1rem; padding: 0.55rem 0.75rem; border-radius: 0.5rem; border: 1px solid #374151; background: #1f2937; color: #f9fafb; min-width: 130px; }
      select:disabled { opacity: 0.6; cursor: not-allowed; }
      .range-selector { border: 1px solid #374151; border-radius: 0.75rem; padding: 1rem; background: #1b2533; display: flex; flex-direction: column; gap: 0.75rem; }
      .range-selector-title { margin: 0; font-weight: 600; color: #f9fafb; }
      .range-selector-hint { margin: 0; font-size: 0.85rem; color: #9ca3af; }
      .range-selector-options { display: flex; flex-wrap: wrap; gap: 1.25rem; }
      .range-option { flex: 1 1 220px; display: flex; flex-direction: column; gap: 0.75rem; padding: 0.25rem 0; min-width: 180px; }
      .radio-option { display: flex; align-items: center; gap: 0.5rem; font-weight: 600; }
      .radio-option label { margin-bottom: 0; }
      .custom-range { display: none; gap: 0.75rem; flex-wrap: wrap; }
      .custom-field { display: flex; flex-direction: column; flex: 1 1 160px; position: relative; }
      .tab-selector { border: 1px solid #374151; border-radius: 0.75rem; padding: 1rem; background: #1b2533; display: flex; flex-direction: column; gap: 0.9rem; }
      .tab-selector-title { margin: 0; font-weight: 600; color: #f9fafb; }
      .tab-selector-mode { display: flex; gap: 0.75rem; flex-wrap: wrap; }
      .tab-selector-grid { display: none; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 0.5rem 0.75rem; }
      .tab-selector-grid.tab-selector-grid--visible { display: grid; }
      .checkbox-option { display: flex; align-items: center; gap: 0.5rem; color: #e5e7eb; font-weight: 500; }
      .checkbox-option input { width: 1rem; height: 1rem; accent-color: #2563eb; }
      .tab-selector-hint { margin: 0; font-size: 0.85rem; color: #9ca3af; }
      input[type="date"], .custom-date-input { font-size: 1rem; padding: 0.55rem 0.75rem; border-radius: 0.5rem; border: 1px solid #374151; background: #1f2937; color: #f9fafb; min-width: 130px; }
      .native-date-input { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; pointer-events: none; }
      button { margin-top: 1.25rem; background: linear-gradient(120deg, #2563eb, #4f46e5); color: white; border: none; border-radius: 999px; padding: 0.6rem 1.2rem; font-size: 0.95rem; font-weight: 600; cursor: pointer; transition: transform 0.2s ease, filter 0.2s ease; box-shadow: 0 10px 24px rgba(37, 99, 235, 0.35); }
      button:hover { filter: brightness(1.1); transform: translateY(-1px); }
      .header-logo {
        display: block;
        height: 128px;
        width: auto;
        margin-bottom: 0.75rem;
      }
      .home-top-meta { position: fixed; top: 0.8rem; right: 2rem; font-size: 0.7rem; color: #94a3b8; display: inline-flex; align-items: center; gap: 0.5rem; z-index: 30; }
      .home-top-meta .meta-chip { display: inline-flex; align-items: center; gap: 0.35rem; min-height: 30px; padding: 0.35rem 0.7rem; border-radius: 999px; border: 1px solid rgba(125, 211, 252, 0.22); background: rgba(15, 23, 42, 0.78); color: #7dd3fc; font-weight: 600; text-decoration: none; box-sizing: border-box; }
      .home-top-meta a.meta-chip:hover { text-decoration: none; background: rgba(15, 23, 42, 0.95); border-color: rgba(125, 211, 252, 0.4); }
      .home-top-meta .meta-chip--muted { color: #cbd5e1; }
      .home-top-meta .repo-icon, .home-top-meta .meta-icon { width: 12px; height: 12px; flex: 0 0 12px; }
      @media (max-width: 980px) {
        .home-layout { grid-template-columns: 1fr; min-height: auto; }
        .home-right { justify-content: flex-start; }
        .overview-grid { grid-template-columns: 1fr; }
        .report-card { margin-top: 0; }
        .search-bubbles { grid-template-columns: 1fr; }
        .home-top-meta { position: static; margin-bottom: 0.5rem; }
      }
    </style>
    <script>
      const DISPLAY_DATE_PATTERN = /^(\d{1,2})\/(\d{1,2})\/(\d{4})$/;
      const ISO_DATE_PATTERN = /^(\d{4})-(\d{2})-(\d{2})$/;

      function buildDate(year, monthIndex, day) {
        if (Number.isNaN(day) || Number.isNaN(monthIndex) || Number.isNaN(year) || monthIndex < 0 || monthIndex > 11 || day < 1 || day > 31) {
          return null;
        }
        const date = new Date(year, monthIndex, day);
        if (date.getFullYear() !== year || date.getMonth() !== monthIndex || date.getDate() !== day) {
          return null;
        }
        return date;
      }

      const TAB_OPTIONS = [
        { value: 'summary', label: 'Resumen' },
        { value: 'top-alerts', label: 'Top Alertas' },
        { value: 'top-days', label: 'Alertas diarias' },
        { value: 'alert-durations', label: 'Duracion de Alertas' },
        { value: 'alert-history', label: 'Historial de Alertas' },
      ];

      function parseDisplayDate(value) {
        if (!value) {
          return null;
        }
        const match = value.trim().match(DISPLAY_DATE_PATTERN);
        if (!match) {
          return null;
        }
        const day = parseInt(match[1], 10);
        const monthIndex = parseInt(match[2], 10) - 1;
        const year = parseInt(match[3], 10);
        return buildDate(year, monthIndex, day);
      }

      function parseISODate(value) {
        if (!value) {
          return null;
        }
        const match = value.trim().match(ISO_DATE_PATTERN);
        if (!match) {
          return null;
        }
        const year = parseInt(match[1], 10);
        const monthIndex = parseInt(match[2], 10) - 1;
        const day = parseInt(match[3], 10);
        return buildDate(year, monthIndex, day);
      }

      function formatDisplayDate(date) {
        const day = String(date.getDate()).padStart(2, '0');
        const month = String(date.getMonth() + 1).padStart(2, '0');
        const year = date.getFullYear();
        return day + '/' + month + '/' + year;
      }

      function formatISODate(date) {
        const day = String(date.getDate()).padStart(2, '0');
        const month = String(date.getMonth() + 1).padStart(2, '0');
        const year = date.getFullYear();
        return year + '-' + month + '-' + day;
      }

      function normalizeCustomInput(displayInput, nativeInput) {
        if (!displayInput) {
          return null;
        }
        const parsed = parseDisplayDate(displayInput.value);
        if (parsed) {
          displayInput.value = formatDisplayDate(parsed);
          if (nativeInput) {
            nativeInput.value = formatISODate(parsed);
          }
          return parsed;
        }
        return null;
      }

      function openNativePicker(nativeInput) {
        if (!nativeInput) {
          return;
        }
        if (typeof nativeInput.showPicker === 'function') {
          nativeInput.showPicker();
        } else {
          nativeInput.focus();
          nativeInput.click();
        }
      }

      function descargarReporte(event) {
        event.preventDefault();
        const url = new URL(window.location.origin + '/reports/alerts');
        const mode = document.querySelector('input[name="range-mode"]:checked');
        const select = document.getElementById('report-range');
        const startInput = document.getElementById('report-start');
        const endInput = document.getElementById('report-end');
        const startNativeInput = document.getElementById('report-start-native');
        const endNativeInput = document.getElementById('report-end-native');
        const tabMode = document.querySelector('input[name="tab-mode"]:checked');
        const tabCheckboxes = document.querySelectorAll('input[name="report-tab"]');

        if (!mode) {
          return;
        }

        if (mode.value === 'recent') {
          if (select) {
            url.searchParams.set('days', select.value);
          }
        } else {
          const rawStart = startInput ? startInput.value.trim() : '';
          const rawEnd = endInput ? endInput.value.trim() : '';
          if (!rawStart || !rawEnd) {
            alert('Selecciona la fecha de inicio y fin para generar el reporte.');
            return;
          }
          const normalizedStart = normalizeCustomInput(startInput, startNativeInput);
          const normalizedEnd = normalizeCustomInput(endInput, endNativeInput);
          let startDate = startNativeInput ? parseISODate(startNativeInput.value) : null;
          let endDate = endNativeInput ? parseISODate(endNativeInput.value) : null;
          if (!startDate && normalizedStart) {
            startDate = normalizedStart;
          }
          if (!endDate && normalizedEnd) {
            endDate = normalizedEnd;
          }
          if (!startDate || !endDate) {
            startDate = parseDisplayDate(rawStart);
            endDate = parseDisplayDate(rawEnd);
          }
          if (!startDate || !endDate) {
            alert('Ingresa fechas válidas en formato DD/MM/AAAA.');
            return;
          }
          if (startDate > endDate) {
            alert('La fecha de inicio no puede ser posterior a la fecha de fin.');
            return;
          }
          url.searchParams.set('from', formatISODate(startDate));
          url.searchParams.set('to', formatISODate(endDate));
        }

        if (tabMode && tabMode.value === 'custom' && tabCheckboxes && tabCheckboxes.length > 0) {
          const selectedTabs = [];
          Array.prototype.forEach.call(tabCheckboxes, function (checkbox) {
            if (checkbox.checked) {
              selectedTabs.push(checkbox.value);
            }
          });
          if (selectedTabs.length === 0) {
            alert('Selecciona al menos una pestaña para descargar.');
            return;
          }
          selectedTabs.forEach(function (tab) {
            url.searchParams.append('tabs', tab);
          });
        }

        window.location.href = url.toString();
      }

      function irBusquedaAlertCenter(event) {
        event.preventDefault();
        const alerta = document.getElementById('quick-alert-name');
        const estado = document.getElementById('quick-alert-status');
        const url = new URL(window.location.origin + '/alerts');
        if (alerta && alerta.value.trim()) {
          url.searchParams.set('alert_name', alerta.value.trim());
        }
        if (estado && estado.value.trim()) {
          url.searchParams.set('status', estado.value.trim());
        }
        window.location.href = url.toString();
      }

      function fillQuickSearchDatalist(items) {
        const dl = document.getElementById('quick-alert-name-opts');
        if (!dl) {
          return;
        }
        dl.innerHTML = '';
        (items || []).slice(0, 10).forEach(function (value) {
          const option = document.createElement('option');
          option.value = value;
          dl.appendChild(option);
        });
      }

      async function loadQuickAlertNameSuggestions(term) {
        const url = '/api/alerts/filter-options?alert_name_like=' + encodeURIComponent(term || '');
        const response = await fetch(url);
        if (response.status !== 200) {
          return;
        }
        const data = await response.json();
        fillQuickSearchDatalist(data.alert_names || []);
      }

      function setOverviewValue(id, value) {
        const node = document.getElementById(id);
        if (node) {
          node.textContent = String(value || 0);
        }
      }

      let overviewHistoryRows = [];
      let selectedDailyTrendDay = '';

      function applyDailyTrendHistoryFilter() {
        if (!selectedDailyTrendDay) {
          renderHistoryTable(overviewHistoryRows);
          return;
        }
        const filtered = (overviewHistoryRows || []).filter(function (row) {
          return (row.day_key || '') === selectedDailyTrendDay && (row.status || '').toLowerCase() === 'firing';
        });
        renderHistoryTable(filtered);
      }

      function renderDailyChart(rows) {
        const container = document.getElementById('overview-daily-chart');
        if (!container) {
          return;
        }
        container.innerHTML = '';
        if (!rows || rows.length === 0) {
          const empty = document.createElement('div');
          empty.className = 'chart-empty';
          empty.textContent = 'Sin datos para este rango';
          container.appendChild(empty);
          return;
        }
        const maxValue = rows.reduce(function (max, row) {
          return Math.max(max, Number(row.total || 0));
        }, 0);
        rows.forEach(function (row) {
          const total = Number(row.total || 0);
          const dayLabel = row.day_label || row.day || '';
          const dayKey = row.day || '';
          const wrap = document.createElement('div');
          wrap.className = 'bar-wrap is-clickable';
          if (selectedDailyTrendDay && selectedDailyTrendDay === dayKey) {
            wrap.classList.add('is-selected');
          }
          wrap.title = dayLabel + ': ' + total + ' alertas';

          const column = document.createElement('div');
          column.className = 'bar-column';
          const fill = document.createElement('div');
          fill.className = 'bar-fill';
          const height = maxValue > 0 ? Math.max((total / maxValue) * 100, 4) : 0;
          fill.style.height = height + '%';
          fill.setAttribute('aria-label', dayLabel + ', ' + total + ' alertas');
          const value = document.createElement('div');
          value.className = 'bar-value';
          value.textContent = String(total);
          fill.appendChild(value);
          column.appendChild(fill);

          const label = document.createElement('div');
          label.className = 'bar-label';
          label.textContent = dayLabel;

          wrap.addEventListener('click', function () {
            if (selectedDailyTrendDay === dayKey) {
              selectedDailyTrendDay = '';
            } else {
              selectedDailyTrendDay = dayKey;
            }
            renderDailyChart(rows);
            applyDailyTrendHistoryFilter();
          });

          wrap.appendChild(column);
          wrap.appendChild(label);
          container.appendChild(wrap);
        });
      }

      function renderHistoryTable(rows) {
        const container = document.getElementById('overview-alert-history');
        const counter = document.getElementById('history-events-count');
        if (counter) {
          counter.textContent = 'Eventos: ' + String((rows || []).length);
        }
        if (!container) {
          return;
        }
        container.innerHTML = '';
        if (!rows || rows.length === 0) {
          const empty = document.createElement('div');
          empty.className = 'chart-empty';
          empty.textContent = 'Sin alertas en este rango';
          container.appendChild(empty);
          return;
        }
        const table = document.createElement('table');
        table.className = 'history-table';
        const thead = document.createElement('thead');
        thead.innerHTML = '<tr><th>Time</th><th>Alerta</th><th>Descripción</th><th>Estado</th></tr>';
        table.appendChild(thead);
        const tbody = document.createElement('tbody');
        rows.forEach(function (row, index) {
          const tr = document.createElement('tr');
          const statusClass = (row.status || '').toLowerCase() === 'resolved' ? 'status-resolved' : 'status-firing';
          const menuID = 'history-menu-' + index;
          const alertName = row.alert_name || '-';
          const relatedURL = '/alerts?alert_name=' + encodeURIComponent(alertName);
          const eventURL = row.episode_id ? '/alerts/' + row.episode_id : relatedURL;

          tr.innerHTML = '<td><span class="history-clip">' + (row.timestamp || '-') + '</span></td>' +
                         '<td></td>' +
                         '<td><span class="history-clip">' + (row.description || '-') + '</span></td>' +
                         '<td><span class="status-pill ' + statusClass + '">' + ((row.status || '-').toUpperCase()) + '</span></td>';

          const alertCell = tr.children[1];
          const wrapper = document.createElement('div');
          wrapper.className = 'history-action';

          const button = document.createElement('button');
          button.type = 'button';
          button.className = 'history-link-btn history-clip';
          button.textContent = alertName;
          button.setAttribute('onclick', "toggleHistoryMenu(event, '" + menuID + "')");

          const menu = document.createElement('div');
          menu.className = 'history-menu';
          menu.id = menuID;
          menu.innerHTML = '<a href="' + eventURL + '">Ir a evento</a><a href="' + relatedURL + '">Related episodes</a>';

          wrapper.appendChild(button);
          wrapper.appendChild(menu);
          alertCell.appendChild(wrapper);
          tbody.appendChild(tr);
        });
        table.appendChild(tbody);
        container.appendChild(table);
      }

      function toggleHistoryMenu(event, menuID) {
        if (event) {
          event.preventDefault();
          event.stopPropagation();
        }
        const menu = document.getElementById(menuID);
        if (!menu) {
          return;
        }
        const openMenus = document.querySelectorAll('.history-menu.open');
        openMenus.forEach(function (m) {
          if (m.id !== menuID) {
            m.classList.remove('open');
          }
        });
        menu.classList.toggle('open');
      }

      function syncAlerthubWithReportBottom() {
        const summaryPanel = document.querySelector('.summary-panel');
        const reportCard = document.querySelector('.report-card');
        if (!summaryPanel || !reportCard) {
          return;
        }
        if (window.innerWidth <= 980) {
          summaryPanel.style.setProperty('--alerthub-border-shift', '0px');
          return;
        }
        const summaryBottom = summaryPanel.getBoundingClientRect().bottom;
        const reportBottom = reportCard.getBoundingClientRect().bottom;
        const delta = reportBottom - summaryBottom;
        summaryPanel.style.setProperty('--alerthub-border-shift', delta + 'px');
      }

      function renderActiveAlertsTable(rows) {
        const container = document.getElementById('active-alerts-table');
        if (!container) {
          return;
        }
        container.innerHTML = '';
        if (!rows || rows.length === 0) {
          const empty = document.createElement('div');
          empty.className = 'active-empty';
          empty.textContent = 'No hay alertas firing activas.';
          container.appendChild(empty);
          return;
        }
        const table = document.createElement('table');
        table.className = 'active-table';
        table.innerHTML = '<thead><tr><th>Alerta</th><th>Time</th><th>Estado</th></tr></thead>';
        const body = document.createElement('tbody');
        rows.forEach(function (row) {
          const tr = document.createElement('tr');
	          tr.innerHTML = '<td><a class="history-clip" href="' + (row.url || '/alerts?status=firing&active_only=1') + '">' + (row.name || '-') + '</a></td><td>' + (row.time || '-') + '</td><td>FIRING</td>';
          body.appendChild(tr);
        });
        table.appendChild(body);
        container.appendChild(table);
      }

      async function loadActiveAlerts() {
        try {
          const response = await fetch('/api/home/active-alerts');
          if (response.status !== 200) {
            return;
          }
          const data = await response.json();
          setOverviewValue('active-firing-total', data.firing_total);
          renderActiveAlertsTable(data.alerts || []);
          syncAlerthubWithReportBottom();
        } catch (error) {
          // no-op
        }
      }

      async function loadHomeOverview() {
        try {
          const rangeSelect = document.getElementById('overview-window-select');
          const windowValue = rangeSelect ? rangeSelect.value : '30d';
          const response = await fetch('/api/home/overview?window=' + encodeURIComponent(windowValue));
          if (response.status !== 200) {
            return;
          }
          const data = await response.json();
          setOverviewValue('overview-firing-alerts', data.firing_alerts);
          setOverviewValue('overview-resolved-alerts', data.resolved_alerts);
          if (rangeSelect && data.window_key) {
            rangeSelect.value = data.window_key;
          }
          overviewHistoryRows = data.alert_history || [];
          if (selectedDailyTrendDay) {
            const dayStillExists = (data.daily_trend || []).some(function (item) {
              return (item.day || '') === selectedDailyTrendDay;
            });
            if (!dayStillExists) {
              selectedDailyTrendDay = '';
            }
          }
          renderDailyChart(data.daily_trend);
          applyDailyTrendHistoryFilter();
          syncAlerthubWithReportBottom();
        } catch (error) {
          // no-op: se mantiene el estado inicial si falla la carga
        }
      }

      function toggleRangeFields() {
        const mode = document.querySelector('input[name="range-mode"]:checked');
        const select = document.getElementById('report-range');
        const customFields = document.getElementById('custom-range-fields');

        if (!mode || !select || !customFields) {
          return;
        }

        if (mode.value === 'recent') {
          select.disabled = false;
          customFields.style.display = 'none';
        } else {
          select.disabled = true;
          customFields.style.display = 'flex';
        }
      }

      function toggleTabSelectionMode() {
        const mode = document.querySelector('input[name="tab-mode"]:checked');
        const options = document.getElementById('report-tab-options');

        if (!options) {
          return;
        }

        const checkboxes = options.querySelectorAll('input[name="report-tab"]');
        if (mode && mode.value === 'custom') {
          options.classList.add('tab-selector-grid--visible');
          Array.prototype.forEach.call(checkboxes, function (checkbox) {
            checkbox.checked = checkbox.value === 'summary';
          });
        } else {
          options.classList.remove('tab-selector-grid--visible');
          Array.prototype.forEach.call(checkboxes, function (checkbox) {
            checkbox.checked = true;
          });
        }
      }

      function renderTabOptions() {
        const options = document.getElementById('report-tab-options');
        if (!options) {
          return;
        }

        options.innerHTML = '';
        TAB_OPTIONS.forEach(function (option) {
          const label = document.createElement('label');
          label.className = 'checkbox-option';

          const input = document.createElement('input');
          input.type = 'checkbox';
          input.name = 'report-tab';
          input.value = option.value;
          input.checked = true;

          const span = document.createElement('span');
          span.textContent = option.label;

          label.appendChild(input);
          label.appendChild(span);

          options.appendChild(label);
        });
      }

      document.addEventListener('DOMContentLoaded', function () {
        renderTabOptions();

        const rangeRadios = document.querySelectorAll('input[name="range-mode"]');
        rangeRadios.forEach(function (input) {
          input.addEventListener('change', toggleRangeFields);
        });

        const tabModeRadios = document.querySelectorAll('input[name="tab-mode"]');
        tabModeRadios.forEach(function (input) {
          input.addEventListener('change', toggleTabSelectionMode);
        });

        toggleTabSelectionMode();

        const startInput = document.getElementById('report-start');
        const endInput = document.getElementById('report-end');
        const startNativeInput = document.getElementById('report-start-native');
        const endNativeInput = document.getElementById('report-end-native');
        if (startInput && endInput && startNativeInput && endNativeInput) {
          const today = new Date();
          endInput.value = formatDisplayDate(today);
          endNativeInput.value = formatISODate(today);
          const past = new Date(today);
          past.setDate(past.getDate() - 7);
          startInput.value = formatDisplayDate(past);
          startNativeInput.value = formatISODate(past);

          [startNativeInput, endNativeInput].forEach(function (input) {
            input.setAttribute('lang', 'es-ES');
          });

          const updateDisplayFromNative = function (nativeEl, displayEl) {
            if (!nativeEl || !displayEl) {
              return;
            }
            const sync = function () {
              const parsed = parseISODate(nativeEl.value);
              if (parsed) {
                displayEl.value = formatDisplayDate(parsed);
              }
            };
            nativeEl.addEventListener('change', function () {
              sync();
              displayEl.dataset.skipPicker = 'true';
              displayEl.focus({ preventScroll: true });
              setTimeout(function () {
                displayEl.dataset.skipPicker = '';
              }, 0);
            });
            nativeEl.addEventListener('input', sync);
          };

          updateDisplayFromNative(startNativeInput, startInput);
          updateDisplayFromNative(endNativeInput, endInput);

          const attachDisplayNormalization = function (displayEl, nativeEl) {
            if (!displayEl || !nativeEl) {
              return;
            }
            displayEl.addEventListener('blur', function () {
              normalizeCustomInput(displayEl, nativeEl);
            });
            displayEl.addEventListener('change', function () {
              normalizeCustomInput(displayEl, nativeEl);
            });
          };

          attachDisplayNormalization(startInput, startNativeInput);
          attachDisplayNormalization(endInput, endNativeInput);

          const attachPickerTrigger = function (displayEl, nativeEl) {
            if (!displayEl || !nativeEl) {
              return;
            }
            const trigger = function () {
              if (displayEl.dataset.skipPicker === 'true') {
                displayEl.dataset.skipPicker = '';
                return;
              }
              openNativePicker(nativeEl);
            };
            displayEl.addEventListener('focus', trigger);
            displayEl.addEventListener('click', trigger);
            displayEl.addEventListener('keydown', function (event) {
              if (event.key === 'Enter' || event.key === ' ') {
                event.preventDefault();
                normalizeCustomInput(displayEl, nativeEl);
                openNativePicker(nativeEl);
              } else if (event.key === 'ArrowDown') {
                event.preventDefault();
                openNativePicker(nativeEl);
              }
            });
          };

          attachPickerTrigger(startInput, startNativeInput);
          attachPickerTrigger(endInput, endNativeInput);
        }

        toggleRangeFields();

        const quickAlertInput = document.getElementById('quick-alert-name');
        if (quickAlertInput) {
          quickAlertInput.addEventListener('input', function () {
            loadQuickAlertNameSuggestions(quickAlertInput.value);
          });
          loadQuickAlertNameSuggestions('');
        }

        loadHomeOverview();
        loadActiveAlerts();
        syncAlerthubWithReportBottom();
        document.addEventListener('click', function () {
          const openMenus = document.querySelectorAll('.history-menu.open');
          openMenus.forEach(function (menu) {
            menu.classList.remove('open');
          });
        });

        const overviewWindow = document.getElementById('overview-window-select');
        if (overviewWindow) {
          overviewWindow.addEventListener('change', loadHomeOverview);
        }
        window.addEventListener('resize', syncAlerthubWithReportBottom);
        if (typeof ResizeObserver !== 'undefined') {
          const reportCard = document.querySelector('.report-card');
          if (reportCard) {
            const observer = new ResizeObserver(syncAlerthubWithReportBottom);
            observer.observe(reportCard);
          }
        }
      });
    </script>
  </head>
  <body>
    <div class="home-top-meta">
      <a class="meta-chip" href="/alerts">
        <svg class="meta-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="11" cy="11" r="7"></circle>
          <path d="m21 21-4.35-4.35"></path>
        </svg>
        <span>Alert center</span>
      </a>
      <a class="meta-chip" href="/admin">
        <svg class="meta-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <circle cx="12" cy="12" r="3"></circle>
          <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.65 1.65 0 0 0 4.6 15a1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.65 1.65 0 0 0 8.92 4.6H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.65 1.65 0 0 0 19.4 9c.36.49.83.83 1.42 1H21a2 2 0 1 1 0 4h-.18a1.65 1.65 0 0 0-1.42 1z"></path>
        </svg>
        <span>Admin</span>
      </a>
      <a class="meta-chip" href="https://github.com/craftech-io/alerthub" target="_blank" rel="noopener noreferrer">
        <img class="repo-icon" src="https://github.githubassets.com/favicons/favicon.svg" alt="GitHub" />
        <span>GitHub</span>
      </a>
      <span class="meta-chip meta-chip--muted">{{APP_VERSION}}</span>
    </div>
    <main class="home-layout">
      <section class="home-left">
        <section class="summary-panel glass-card">
          <div class="brand-row">
            <img class="brand-logo" src="/static/branding/logo.png" alt="Logo de Alerthub" />
	            <div>
	              <h1 class="brand-title">Alerthub</h1>
	              <p class="brand-subtitle">Centro operativo para monitorear alertas en tiempo real, detectar incidentes críticos y tomar acciones rápidas desde un solo lugar.</p>
	            </div>
	          </div>
          <p class="summary-window">Resumen general
            <select id="overview-window-select">
              <option value="1d">Último 1 día</option>
              <option value="7d">Últimos 7 días</option>
              <option value="14d">Últimos 14 días</option>
	              <option value="30d" selected>Últimos 30 días</option>
	              <option value="3m">Últimos 3 meses</option>
	              <option value="6m">Últimos 6 meses</option>
	              <option value="all">Todas</option>
	            </select>
	          </p>
	          <div class="overview-grid">
	            <article class="overview-item">
	              <p class="overview-item-label">Alertas firing</p>
	              <p class="overview-item-value" id="overview-firing-alerts">0</p>
	            </article>
	            <article class="overview-item">
	              <p class="overview-item-label">Alertas resolved</p>
	              <p class="overview-item-value" id="overview-resolved-alerts">0</p>
	            </article>
	          </div>
	          <section class="chart-panel">
	              <h3>Alertas por día</h3>
	              <div id="overview-daily-chart" class="daily-chart"><div class="chart-empty">Cargando...</div></div>
                <div class="history-header">
	                <h4 class="history-title">Historial de alertas</h4>
	                <span id="history-events-count" class="history-count">Eventos: 0</span>
                </div>
	              <div id="overview-alert-history" class="history-list"><div class="chart-empty">Cargando...</div></div>
	          </section>
	        </section>
      </section>
      <section class="home-right">
        <section class="active-alerts-card glass-card">
          <div class="active-head">
            <h2>Alertas Firing actuales</h2>
            <span class="firing-pill"><strong id="active-firing-total">0</strong></span>
          </div>
          <div class="active-table-wrap">
            <div class="active-table-scroll" id="active-alerts-table">
              <div class="active-empty">Cargando alertas firing...</div>
            </div>
          </div>
	          <button type="button" onclick="window.location='/alerts?status=firing&active_only=1'">Búsqueda de alertas firing</button>
        </section>
        <section class="quick-search-card glass-card">
          <div class="quick-search-head">
            <h2>Búsqueda rápida de Alertas</h2>
            <a class="nav-link" href="/alerts">Ir a Alert Center →</a>
          </div>
          <p>Encuentra alertas puntuales por nombre y estado para llegar más rápido al Alert Center.</p>
          <form onsubmit="irBusquedaAlertCenter(event)">
            <div class="search-bubbles">
              <input class="search-bubble" id="quick-alert-name" type="text" placeholder="Nombre de la alerta" list="quick-alert-name-opts" />
              <datalist id="quick-alert-name-opts"></datalist>
              <select class="search-bubble" id="quick-alert-status">
                <option value="">Estado</option>
                <option value="firing">firing</option>
                <option value="resolved">resolved</option>
              </select>
            </div>
            <button type="submit">Búsqueda en Alert Center</button>
          </form>
        </section>
        <section class="report-card glass-card">
          <h2>Descargar informe de alertas</h2>
          <p>Genera un resumen listo para auditorías con los principales indicadores de tus alertas.</p>
          <form onsubmit="descargarReporte(event)">
        <div class="form-row">
          <div class="field">
            <div class="range-selector">
              <p class="range-selector-title">📆 Rango de fechas del informe</p>
              <div class="range-selector-options">
                <div class="range-option">
                  <div class="radio-option">
                    <input type="radio" id="range-mode-recent" name="range-mode" value="recent" checked />
                    <label for="range-mode-recent">Últimos</label>
                  </div>
                  <select id="report-range" name="range">
                    <option value="7">7 días</option>
                    <option value="14">14 días</option>
                    <option value="30">30 días</option>
                    <option value="90">3 meses</option>
                    <option value="180">6 meses</option>
                    <option value="365">1 año</option>
                  </select>
                </div>
                <div class="range-option">
                  <div class="radio-option">
                    <input type="radio" id="range-mode-custom" name="range-mode" value="custom" />
                    <label for="range-mode-custom">Personalizada</label>
                  </div>
                  <div class="custom-range" id="custom-range-fields">
                    <div class="custom-field">
                      <label for="report-start">Desde</label>
                      <input type="text" id="report-start" name="from" class="custom-date-input" placeholder="dd/mm/aaaa" inputmode="numeric" maxlength="10" autocomplete="off" />
                      <input type="date" id="report-start-native" class="native-date-input" aria-hidden="true" tabindex="-1" lang="es-ES" autocomplete="off" />
                    </div>
                    <div class="custom-field">
                      <label for="report-end">Hasta</label>
                      <input type="text" id="report-end" name="to" class="custom-date-input" placeholder="dd/mm/aaaa" inputmode="numeric" maxlength="10" autocomplete="off" />
                      <input type="date" id="report-end-native" class="native-date-input" aria-hidden="true" tabindex="-1" lang="es-ES" autocomplete="off" />
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>
          <div class="form-row">
            <div class="field">
              <div class="tab-selector">
                <p class="tab-selector-title">📄 Secciones del informe</p>
                <div class="tab-selector-mode">
                  <div class="radio-option">
                    <input type="radio" id="tab-mode-all" name="tab-mode" value="all" checked />
                    <label for="tab-mode-all">Todas</label>
                  </div>
                  <div class="radio-option">
                    <input type="radio" id="tab-mode-custom" name="tab-mode" value="custom" />
                    <label for="tab-mode-custom">Personalizada</label>
                  </div>
                </div>
                <div class="tab-selector-grid" id="report-tab-options"></div>
              </div>
            </div>
          </div>
            <button type="submit">Descargar reporte</button>
          </form>
        </section>
      </section>
    </main>
  </body>
</html>`
		html = strings.Replace(html, "{{TOTAL_EVENTS}}", fmt.Sprintf("%d", totalEvents), 1)
		html = strings.Replace(html, "{{APP_VERSION}}", cfg.AppVersion, 1)
		_, _ = w.Write([]byte(html))
	})

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	mux.HandleFunc("/api/v1/alerts", func(w http.ResponseWriter, r *http.Request) {
		handleAMAlerts(w, r, cfg, db)
	})
	mux.HandleFunc("/api/v2/alerts", func(w http.ResponseWriter, r *http.Request) {
		handleAMAlerts(w, r, cfg, db)
	})
	mux.HandleFunc("/reports/alerts", func(w http.ResponseWriter, r *http.Request) {
		handleAlertReport(w, r, db, timezones)
	})
	mux.HandleFunc("/api/home/overview", func(w http.ResponseWriter, r *http.Request) {
		handleHomeOverview(w, r, db, timezones)
	})
	mux.HandleFunc("/admin/active-alerts", func(w http.ResponseWriter, r *http.Request) {
		handleAdminActiveAlerts(w, r, db)
	})
	mux.HandleFunc("/api/home/active-alerts", func(w http.ResponseWriter, r *http.Request) {
		handleHomeActiveAlerts(w, r, db, timezones)
	})
	mux.HandleFunc("/admin/alerts/resolve", func(w http.ResponseWriter, r *http.Request) {
		handleAdminResolve(w, r, db)
	})
	mux.HandleFunc("/admin/alerts/reconcile-episodes", func(w http.ResponseWriter, r *http.Request) {
		handleAdminReconcileEpisodes(w, r, db)
	})
	mux.HandleFunc("/admin/settings/timezone", func(w http.ResponseWriter, r *http.Request) {
		handleAdminTimezoneSetting(w, r, timezones)
	})
	registerAlertCenterRoutes(mux, db)
}

func handleHomeActiveAlerts(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, timezones *timeZoneStore) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	alerts, err := store.ListActiveAlerts(r.Context(), db)
	if err != nil {
		log.Printf("failed to list active alerts for home: %v", err)
		http.Error(w, "query error", http.StatusInternalServerError)
		return
	}

	type item struct {
		Name string `json:"name"`
		Time string `json:"time"`
		URL  string `json:"url"`
	}

	items := make([]item, 0, len(alerts))
	location := timezones.Location()
	for _, row := range alerts {
		name := strings.TrimSpace(row.RuleName)
		if name == "" {
			name = "(sin nombre)"
		}
		items = append(items, item{
			Name: name,
			Time: row.StartedAt.In(location).Format("15:04 02/01/2006"),
			URL:  "/alerts?status=firing&active_only=1&alert_name=" + url.QueryEscape(name),
		})
	}

	payload := map[string]any{
		"firing_total": int64(len(alerts)),
		"alerts":       items,
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func handleHomeOverview(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool, timezones *timeZoneStore) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	windowKey := strings.TrimSpace(r.URL.Query().Get("window"))
	if windowKey == "" {
		windowKey = "30d"
	}
	now := time.Now().UTC()
	since := now.AddDate(0, 0, -30)
	windowLabel := "Últimos 30 días"
	switch windowKey {
	case "1d":
		since = now.AddDate(0, 0, -1)
		windowLabel = "Último 1 día"
	case "7d":
		since = now.AddDate(0, 0, -7)
		windowLabel = "Últimos 7 días"
	case "14d":
		since = now.AddDate(0, 0, -14)
		windowLabel = "Últimos 14 días"
	case "30d":
		since = now.AddDate(0, 0, -30)
		windowLabel = "Últimos 30 días"
	case "3m":
		since = now.AddDate(0, -3, 0)
		windowLabel = "Últimos 3 meses"
	case "6m":
		since = now.AddDate(0, -6, 0)
		windowLabel = "Últimos 6 meses"
	case "all":
		since = time.Unix(0, 0).UTC()
		windowLabel = "Todas"
	default:
		windowKey = "30d"
	}

	type historyItem struct {
		EpisodeID   string `json:"episode_id"`
		DayKey      string `json:"day_key"`
		Timestamp   string `json:"timestamp"`
		AlertName   string `json:"alert_name"`
		Description string `json:"description"`
		Status      string `json:"status"`
	}

	reportData, err := store.FetchAlertReport(
		r.Context(),
		db,
		since,
		now,
		0,
		10,
		10,
		timezones.Name(),
	)
	if err != nil {
		http.Error(w, "query error", http.StatusInternalServerError)
		return
	}

	overview, err := store.FetchAlertOverview(
		r.Context(),
		db,
		store.AlertCenterFilter{From: &since, To: &now},
	)
	if err != nil {
		http.Error(w, "query error", http.StatusInternalServerError)
		return
	}

	location := timezones.Location()
	dailyTrend := buildHomeDailyTrend(reportData.Events, since, now, location)

	history := make([]historyItem, 0, len(reportData.Events))
	for _, item := range reportData.Events {
		alertName := strings.TrimSpace(item.RuleName)
		if alertName == "" {
			alertName = "(sin nombre)"
		}
		description := strings.TrimSpace(item.Description)
		if description == "" {
			description = "-"
		}
		history = append(history, historyItem{
			EpisodeID:   item.EpisodeID,
			DayKey:      item.ReceivedAt.In(location).Format("2006-01-02"),
			Timestamp:   item.ReceivedAt.In(location).Format("15:04 02/01/2006"),
			AlertName:   alertName,
			Description: description,
			Status:      item.Status,
		})
	}

	payload := map[string]any{
		"firing_alerts":      overview.FiringInRange,
		"resolved_alerts":    overview.ResolvedInRange,
		"daily_trend":        dailyTrend,
		"alert_history":      history,
		"window_description": windowLabel,
		"window_key":         windowKey,
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func buildHomeDailyTrend(events []store.AlertReportEvent, since, until time.Time, location *time.Location) []homeTrendItem {
	dayTotals := make(map[string]int64)
	for _, item := range events {
		if !strings.EqualFold(item.Status, "firing") {
			continue
		}
		dayKey := item.ReceivedAt.In(location).Format("2006-01-02")
		dayTotals[dayKey]++
	}

	items := make([]homeTrendItem, 0, len(dayTotals))
	startDay := since.In(location)
	startDay = time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, location)
	endDay := until.In(location)
	endDay = time.Date(endDay.Year(), endDay.Month(), endDay.Day(), 0, 0, 0, 0, location)
	for day := startDay; !day.After(endDay); day = day.AddDate(0, 0, 1) {
		dayKey := day.Format("2006-01-02")
		total := dayTotals[dayKey]
		if total == 0 {
			continue
		}
		items = append(items, homeTrendItem{
			Day:      dayKey,
			DayLabel: day.Format("02/01"),
			Total:    total,
		})
	}

	return items
}

func handleAdminTimezoneSetting(w http.ResponseWriter, r *http.Request, timezones *timeZoneStore) {
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"timezone": timezones.Name()})
		return
	case http.MethodPost:
		var payload struct {
			TimeZone string `json:"timezone"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, "body inválido", http.StatusBadRequest)
			return
		}
		if err := timezones.Set(payload.TimeZone); err != nil {
			http.Error(w, "timezone inválida (ej: America/Argentina/Buenos_Aires)", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"timezone": timezones.Name()})
		return
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleAdminActiveAlerts(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	alerts, err := store.ListActiveAlerts(r.Context(), db)
	if err != nil {
		log.Printf("failed to list active alerts: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"alerts": alerts})
}

func handleAdminResolve(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	fingerprint := strings.TrimSpace(r.URL.Query().Get("fingerprint"))
	if fingerprint == "" {
		http.Error(w, "missing fingerprint", http.StatusBadRequest)
		return
	}

	if err := store.ResolveAlertManually(r.Context(), db, fingerprint); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "alert not found", http.StatusNotFound)
			return
		}
		log.Printf("failed to resolve alert manually: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status":      "resolved",
		"fingerprint": fingerprint,
	})
}

func handleAdminReconcileEpisodes(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	result, err := store.ReconcileEpisodesFromEvents(r.Context(), db)
	if err != nil {
		log.Printf("failed to reconcile episodes: %v", err)
		http.Error(w, "reconcile error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func handleAMAlerts(w http.ResponseWriter, r *http.Request, cfg config.Config, db *pgxpool.Pool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Auth: Basic (CP Alertmanager) y/o Bearer
	if cfg.BasicUser != "" || cfg.AuthBearer != "" {
		ok := false
		if cfg.BasicUser != "" {
			if u, p, has := r.BasicAuth(); has && u == cfg.BasicUser && p == cfg.BasicPass {
				ok = true
			}
		}
		if !ok && cfg.AuthBearer != "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") && strings.TrimPrefix(auth, "Bearer ") == cfg.AuthBearer {
				ok = true
			}
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="alerthub"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
	}

	body, err := io.ReadAll(r.Body)
	if err != nil || len(body) == 0 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// Soporta array plano y wrapper
	var arr []amAlert
	if err := json.Unmarshal(body, &arr); err != nil || len(arr) == 0 {
		var wrap amWrapper
		if err2 := json.Unmarshal(body, &wrap); err2 == nil && len(wrap.Alerts) > 0 {
			arr = wrap.Alerts
		}
	}
	if len(arr) == 0 {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}

	for _, a := range arr {
		// Derivar status si viene vacío (AM API no siempre envía "status")
		status := a.Status
		if status == "" {
			if a.EndsAt.IsZero() || a.EndsAt.Year() <= 1 {
				status = "firing"
			} else {
				status = "resolved"
			}
		}

		// Puntero opcional para EndsAt (*time.Time)
		var endsPtr *time.Time
		if !a.EndsAt.IsZero() && a.EndsAt.Year() > 1 {
			t := a.EndsAt.UTC()
			endsPtr = &t
		}

		// rule_uid robusto
		ruleUID := a.Labels["rule_uid"]
		if ruleUID == "" {
			if v := a.Labels["__alert_rule_uid__"]; v != "" {
				ruleUID = v
			}
		}
		if ruleUID == "" {
			if v := a.Labels["uid"]; v != "" {
				ruleUID = v
			}
		}
		if ruleUID == "" && a.GeneratorURL != "" {
			if m := reRuleUID.FindStringSubmatch(a.GeneratorURL); len(m) == 2 {
				ruleUID = m[1]
			}
		}
		if ruleUID == "" {
			ruleUID = a.Labels["alertname"]
		}

		ruleName := a.Labels["alertname"]
		if ruleName == "" {
			ruleName = "unknown"
		}

		log.Printf(
			"received alert status=%s rule=%s rule_uid=%s labels=%v annotations=%v",
			status, ruleName, ruleUID, a.Labels, a.Annotations,
		)

		// Completar cluster si falta
		if _, ok := a.Labels["cluster"]; !ok {
			if cfg.ClusterName != "" {
				if a.Labels == nil {
					a.Labels = map[string]string{}
				}
				a.Labels["cluster"] = cfg.ClusterName
			} else if v := a.Labels["node"]; v != "" {
				if a.Labels == nil {
					a.Labels = map[string]string{}
				}
				a.Labels["cluster"] = v
			}
		}

		in := models.AlertWebhook{
			Source:      "alertmanager",
			RuleUID:     ruleUID,
			RuleName:    ruleName,
			Fingerprint: a.Fingerprint,
			Status:      status,
			StartsAt:    a.StartsAt, // time.Time (OK)
			EndsAt:      endsPtr,    // *time.Time (nil o valor)
			Labels:      a.Labels,
			Annotations: map[string]any{
				"description":  a.Annotations["description"],
				"summary":      a.Annotations["summary"],
				"generatorURL": a.GeneratorURL,
				"values":       a.Values, // si luego parseás __values__, mejor en Normalize
			},
			PanelURL: a.GeneratorURL,
		}
		if !a.EndsAt.IsZero() && a.EndsAt.Year() > 1 {
			t := a.EndsAt.UTC()
			in.EndsAt = &t
		}

		norm, err := ingest.Normalize(in, "alertmanager")
		if err != nil {
			http.Error(w, "normalize error", http.StatusBadRequest)
			return
		}
		legacyFingerprint, _, _ := fingerprint.Build(in.RuleUID, in.Labels)

		inserted, err := store.InsertEvent(r.Context(), db, norm.Event)
		if err != nil {
			log.Printf("InsertEvent error: %v", err)
		}

		if inserted {
			// labels “planas” para state/episodes
			ns := in.Labels["namespace"]
			dep := in.Labels["deployment"]
			pod := in.Labels["pod"]

			switch norm.Event.Status {
			case "firing":
				lifecycleFingerprint, fpErr := store.ResolveLifecycleFingerprint(
					r.Context(), db, norm.Event.Fingerprint, legacyFingerprint, norm.Event.StartsAt,
				)
				if fpErr != nil {
					log.Printf("ResolveLifecycleFingerprint (firing) error: %v", fpErr)
					lifecycleFingerprint = norm.Event.Fingerprint
				}
				if err := store.ApplyFiring(
					r.Context(), db,
					lifecycleFingerprint, norm.Event.StartsAt,
					norm.Event.RuleUID, norm.Event.RuleName,
					ns, dep, pod, norm.Event.Labels, // JSON []byte
				); err != nil {
					log.Printf("ApplyFiring error: %v", err)
				} else {
					log.Printf(
						"alert firing namespace=%s deployment=%s pod=%s rule=%s",
						ns, dep, pod, norm.Event.RuleName,
					)
				}
			case "resolved":
				lifecycleFingerprint, fpErr := store.ResolveLifecycleFingerprint(
					r.Context(), db, norm.Event.Fingerprint, legacyFingerprint, norm.Event.StartsAt,
				)
				if fpErr != nil {
					log.Printf("ResolveLifecycleFingerprint (resolved) error: %v", fpErr)
					lifecycleFingerprint = norm.Event.Fingerprint
				}
				var ends any
				if norm.Event.EndsAt != nil {
					ends = *norm.Event.EndsAt
				}
				if err := store.ApplyResolved(
					r.Context(), db,
					lifecycleFingerprint, norm.Event.StartsAt, ends,
				); err != nil {
					log.Printf("ApplyResolved error: %v", err)
				} else {
					log.Printf(
						"alert resolved namespace=%s deployment=%s pod=%s rule=%s",
						ns, dep, pod, norm.Event.RuleName,
					)
				}
			}
		}

	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_, _ = w.Write([]byte(`{"status":"accepted"}`))
}
