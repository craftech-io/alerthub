package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"alerthub/internal/config"
	"alerthub/internal/ingest"
	"alerthub/internal/store"
	"alerthub/pkg/models"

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

func RegisterRoutes(mux *http.ServeMux, cfg config.Config, db *pgxpool.Pool) {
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
      h1 { margin-top: 0; }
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
    <h1>Alertas activas</h1>
    <p>Las alertas que siguen en estado <em>firing</em> pueden cerrarse manualmente. Se agrega la marca "eliminacion manual" para distinguirlas.</p>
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
	<link href="https://fonts.googleapis.com/css2?family=Inter:wght@500;600&display=swap" rel="stylesheet">
    <style>
      :root { color-scheme: dark; }
      body { font-family: system-ui, sans-serif; padding: 2rem; background: #000000; color: #f9fafb; position: relative; min-height: 100vh; }
      .ok { color: #10b981; font-weight: 600; }
      a { color: #93c5fd; }
      .report-card { margin-top: 2rem; background: #111827; border-radius: 12px; padding: 1.75rem; box-shadow: 0 10px 40px rgba(0, 0, 0, 0.45); max-width: 520px; }
      .report-card h2 { margin: 0 0 0.75rem 0; font-size: 1.4rem; }
      .report-card p { margin: 0 0 1rem 0; color: #d1d5db; }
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
      button { margin-top: 1.25rem; background: #2563eb; color: white; border: none; border-radius: 999px; padding: 0.65rem 1.5rem; font-size: 1rem; font-weight: 600; cursor: pointer; transition: transform 0.2s ease, background 0.2s ease; box-shadow: 0 8px 20px rgba(37, 99, 235, 0.35); }
      button:hover { background: #1d4ed8; transform: translateY(-1px); }
          .header-logo {
                display: block;
                height: 128px;
                width: auto;
                margin-bottom: 0.75rem;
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
      });
    </script>
  </head>
  <body>
    <img class="header-logo" src="/static/branding/logo.png" alt="Logo de Alerthub" />
    <p class="ok">Cantidad de eventos registrados: {{TOTAL_EVENTS}}</p>
    <section class="report-card">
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
  </body>
</html>`
		html = strings.Replace(html, "{{TOTAL_EVENTS}}", fmt.Sprintf("%d", totalEvents), 1)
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
		handleAlertReport(w, r, db)
	})

	mux.HandleFunc("/admin/active-alerts", func(w http.ResponseWriter, r *http.Request) {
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
	})

	mux.HandleFunc("/admin/alerts/resolve", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		fp := strings.TrimSpace(r.URL.Query().Get("fingerprint"))
		if fp == "" {
			http.Error(w, "missing fingerprint", http.StatusBadRequest)
			return
		}

		if err := store.ResolveAlertManually(r.Context(), db, fp); err != nil {
			log.Printf("failed to resolve alert %s manually: %v", fp, err)
			http.Error(w, "cannot resolve alert", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"resolved"}`))
	})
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
			Source:   "alertmanager",
			RuleUID:  ruleUID,
			RuleName: ruleName,
			Status:   status,
			StartsAt: a.StartsAt, // time.Time (OK)
			EndsAt:   endsPtr,    // *time.Time (nil o valor)
			Labels:   a.Labels,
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
				if err := store.ApplyFiring(
					r.Context(), db,
					norm.Event.Fingerprint, norm.Event.StartsAt,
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
				var ends any
				if norm.Event.EndsAt != nil {
					ends = *norm.Event.EndsAt
				}
				if err := store.ApplyResolved(
					r.Context(), db,
					norm.Event.Fingerprint, norm.Event.StartsAt, ends,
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
