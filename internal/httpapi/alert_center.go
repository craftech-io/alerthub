package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"alerthub/internal/store"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func registerAlertCenterRoutes(mux *http.ServeMux, db *pgxpool.Pool) {
	mux.HandleFunc("/alerts", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(alertCenterIndexHTML))
	})
	mux.HandleFunc("/alerts/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(alertCenterDetailHTML))
	})
	mux.HandleFunc("/api/alerts/episodes", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		filter, opts, err := parseAlertCenterQuery(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		res, err := store.ListAlertEpisodes(r.Context(), db, filter, opts)
		if err != nil {
			http.Error(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(res)
	})
	mux.HandleFunc("/api/alerts/episodes/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/api/alerts/episodes/")
		if id == "" {
			http.Error(w, "missing episode id", http.StatusBadRequest)
			return
		}
		detail, err := store.GetAlertEpisodeDetail(r.Context(), db, id)
		if err != nil {
			if err == pgx.ErrNoRows {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			http.Error(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(detail)
	})
	mux.HandleFunc("/api/alerts/overview", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		filter, _, err := parseAlertCenterQuery(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		o, err := store.FetchAlertOverview(r.Context(), db, filter)
		if err != nil {
			http.Error(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(o)
	})
	mux.HandleFunc("/api/alerts/filter-options", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		alertNameLike := strings.TrimSpace(r.URL.Query().Get("alert_name_like"))
		options, err := store.FetchAlertFilterOptions(r.Context(), db, alertNameLike)
		if err != nil {
			http.Error(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(options)
	})
	mux.HandleFunc("/api/alerts/export.csv", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		filter, _, err := parseAlertCenterQuery(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rows, err := store.ExportAlertEpisodes(r.Context(), db, filter)
		if err != nil {
			http.Error(w, "query error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", "attachment; filename=\"alert-center-export.csv\"")
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{"episode_id", "rule_name", "status", "severity", "cluster", "namespace", "deployment", "pod", "service", "category", "started_at", "resolved_at", "last_seen_at", "event_count", "fingerprint"})
		for _, row := range rows {
			resolvedAt := ""
			if row.ResolvedAt != nil {
				resolvedAt = row.ResolvedAt.Format(time.RFC3339)
			}
			_ = cw.Write([]string{row.EpisodeID, row.RuleName, row.Status, row.Severity, row.Cluster, row.Namespace, row.Deployment, row.Pod, row.Service, row.Category, row.StartedAt.Format(time.RFC3339), resolvedAt, row.LastSeenAt.Format(time.RFC3339), strconv.FormatInt(row.EventCount, 10), row.Fingerprint})
		}
		cw.Flush()
	})
}

func parseAlertCenterQuery(r *http.Request) (store.AlertCenterFilter, store.AlertCenterListOptions, error) {
	q := r.URL.Query()
	filter := store.AlertCenterFilter{
		Query:           strings.TrimSpace(q.Get("q")),
		Status:          strings.TrimSpace(q.Get("status")),
		Severity:        strings.TrimSpace(q.Get("severity")),
		AlertName:       strings.TrimSpace(q.Get("alert_name")),
		AlertNamePrefix: strings.TrimSpace(q.Get("alert_name_prefix")),
		Cluster:         strings.TrimSpace(q.Get("cluster")),
		Namespace:       strings.TrimSpace(q.Get("namespace")),
		Deployment:      strings.TrimSpace(q.Get("deployment")),
		Pod:             strings.TrimSpace(q.Get("pod")),
		Service:         strings.TrimSpace(q.Get("service")),
		Category:        strings.TrimSpace(q.Get("category")),
		Source:          strings.TrimSpace(q.Get("source")),
		ActiveOnly:      strings.TrimSpace(q.Get("active_only")) == "1",
	}
	if filter.Status != "" && filter.Status != "firing" && filter.Status != "resolved" {
		return filter, store.AlertCenterListOptions{}, fmt.Errorf("invalid status")
	}
	fromStr := strings.TrimSpace(q.Get("from"))
	if fromStr != "" {
		v, err := time.Parse(time.RFC3339, fromStr)
		if err != nil {
			if d, err2 := time.Parse("2006-01-02", fromStr); err2 == nil {
				v = d
			} else {
				return filter, store.AlertCenterListOptions{}, fmt.Errorf("invalid from")
			}
		}
		u := v.UTC()
		filter.From = &u
	}
	toStr := strings.TrimSpace(q.Get("to"))
	if toStr != "" {
		v, err := time.Parse(time.RFC3339, toStr)
		if err != nil {
			if d, err2 := time.Parse("2006-01-02", toStr); err2 == nil {
				v = d.Add(23*time.Hour + 59*time.Minute + 59*time.Second)
			} else {
				return filter, store.AlertCenterListOptions{}, fmt.Errorf("invalid to")
			}
		}
		u := v.UTC()
		filter.To = &u
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return filter, store.AlertCenterListOptions{}, fmt.Errorf("from must be <= to")
	}

	opts := store.AlertCenterListOptions{
		SortBy:      q.Get("sort_by"),
		SortDir:     q.Get("sort_dir"),
		GroupByRule: strings.TrimSpace(q.Get("group_by_rule")) == "1",
		UseEpisodes: strings.TrimSpace(q.Get("use_episodes")) == "1",
	}
	if v := strings.TrimSpace(q.Get("page")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return filter, opts, fmt.Errorf("invalid page")
		}
		opts.Page = n
	}
	if v := strings.TrimSpace(q.Get("page_size")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return filter, opts, fmt.Errorf("invalid page_size")
		}
		opts.PageSize = n
	}
	return filter, store.NormalizeListOptions(opts), nil
}

const alertCenterIndexHTML = `<!doctype html>
<html>
<head>
  <meta charset="utf-8"/>
  <title>Alert Center</title>
  <style>
    body{background:#0b0f14;color:#e5e7eb;font-family:Inter,system-ui;padding:20px}
    a{color:#93c5fd}
    .back-link{display:inline-flex;align-items:center;gap:6px;text-decoration:none;background:#111827;border:1px solid #334155;color:#cbd5e1;padding:6px 10px;border-radius:999px;font-size:12px}
    .back-link:hover{border-color:#60a5fa;color:#e2e8f0;background:#0f172a}
    .top{display:flex;gap:8px;flex-wrap:wrap}
    .card{background:#111827;padding:12px;border-radius:10px;min-width:160px}
    .filters{display:grid;grid-template-columns:repeat(auto-fit,minmax(170px,1fr));gap:8px;margin:12px 0}
    .filter-field{display:flex;flex-direction:column;gap:4px}
    .filter-field label{font-size:10px;color:#94a3b8}
    input,select{background:#1f2937;border:1px solid #334155;color:#e5e7eb;padding:8px;border-radius:6px;font-size:12px;width:100%;box-sizing:border-box}
    .action-btn{background:#1f2937;border:1px solid #334155;color:#e5e7eb;padding:6px 10px;border-radius:6px;font-size:11px;width:auto;transition:box-shadow .12s ease,border-color .12s ease,transform .06s ease}
    .action-btn:hover{border-color:#60a5fa}
    .action-btn:active{transform:translateY(1px);box-shadow:0 0 0 2px rgba(96,165,250,.35), inset 0 0 0 1px rgba(148,163,184,.35)}
    .action-btn.is-active{box-shadow:0 0 0 2px rgba(96,165,250,.35), inset 0 0 0 1px rgba(148,163,184,.35);border-color:#60a5fa}
    .apply-btn-active{background:#991b1b;border-color:#ef4444}
    .overview-actions{margin:10px 0 14px 0}
    .overview-actions .action-btn{font-size:12px;padding:8px 12px}
    table{width:100%;border-collapse:collapse;font-size:13px}
    th,td{border-bottom:1px solid #1f2937;padding:8px;text-align:left}
    .pill{padding:2px 8px;border-radius:999px;font-weight:600}
    .firing{background:#7f1d1d;color:#fecaca}
    .resolved{background:#064e3b;color:#a7f3d0}
    .sev-critical{color:#fecaca}
    .sev-warning{color:#fde68a}
    .sev-info{color:#bfdbfe}
    .rule-cell{max-width:220px;white-space:normal;word-break:break-word}
    .desc-cell{max-width:420px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  </style>
</head>
<body>
  <a class="back-link" href="/">← Back to Home</a>
  <h1>Alert Center</h1>
  <div class="filters">
    <div class="filter-field">
      <label for="search_alerts">Search alerts</label>
      <input id="search_alerts" list="search_alerts_opts" placeholder="Search alerts"/>
      <datalist id="search_alerts_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="status">Status</label>
      <select id="status"><option value="">All status</option><option>firing</option><option>resolved</option></select>
    </div>
    <div class="filter-field">
      <label for="severity">Severity</label>
      <input id="severity" list="severity_opts" placeholder="Severity"/><datalist id="severity_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="cluster">Cluster</label>
      <input id="cluster" list="cluster_opts" placeholder="Cluster"/><datalist id="cluster_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="namespace">Namespace</label>
      <input id="namespace" list="namespace_opts" placeholder="Namespace"/><datalist id="namespace_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="deployment">Deployment</label>
      <input id="deployment" list="deployment_opts" placeholder="Deployment"/><datalist id="deployment_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="pod">Pod</label>
      <input id="pod" list="pod_opts" placeholder="Pod"/><datalist id="pod_opts"></datalist>
    </div>
    <div class="filter-field">
      <label for="from">From</label>
      <input id="from" type="date"/>
    </div>
    <div class="filter-field">
      <label for="to">To</label>
      <input id="to" type="date"/>
    </div>
  </div>
  <div class="top">
    <button id="apply-btn" class="action-btn" onclick="loadData(1)">Apply Filters</button>
    <button class="action-btn" onclick="downloadCsv()">Export CSV</button>
    <button id="clear-filters-btn" class="action-btn" onclick="clearAllFilters()">Clear all filters</button>
  </div>
  <h3>Overview</h3><div id="overview" class="top"></div>
  <div class="overview-actions">
    <button id="active-filter-btn" class="action-btn" type="button" onclick="filterActiveAlerts()">Filtrar alertas activas</button>
    <button id="group-by-rule-btn" class="action-btn" type="button" onclick="toggleGroupByRule()">Filtrar por top alertas</button>
    <button id="duration-filter-btn" class="action-btn" type="button" onclick="toggleDurationFilter()">Filtrar por duración agrupada</button>
    <button id="individual-duration-filter-btn" class="action-btn" type="button" onclick="toggleIndividualDurationFilter()">Filtrar por duración individual</button>
  </div>
  <h3>Resultados</h3>
  <table><thead><tr><th><button class="action-btn" type="button" title="Nombre de la regla que disparó la alerta" onclick="setSort('rule_name')">Rule <span id="sort-rule_name"></span></button></th><th><button class="action-btn" type="button" title="Estado actual del episodio (firing o resolved)" onclick="setSort('status')">Status <span id="sort-status"></span></button></th><th title="Descripción de la alerta">Descripción</th><th><button class="action-btn" type="button" title="Cluster asociado al episodio" onclick="setSort('cluster')">Cluster <span id="sort-cluster"></span></button></th><th><button class="action-btn" type="button" title="Namespace asociado al episodio" onclick="setSort('namespace')">Namespace <span id="sort-namespace"></span></button></th><th><button class="action-btn" type="button" title="Deployment asociado al episodio" onclick="setSort('deployment')">Deployment <span id="sort-deployment"></span></button></th><th><button class="action-btn" type="button" title="Pod asociado al episodio" onclick="setSort('pod')">Pod <span id="sort-pod"></span></button></th><th><button class="action-btn" type="button" title="Inicio del episodio" onclick="setSort('started_at')">Started <span id="sort-started_at"></span></button></th><th id="events-col-header"><button id="metric-sort-btn" class="action-btn" type="button" title="Cantidad de alertas en firing por regla (solo Top alertas)" onclick="setSort('event_count')">Alertas firing <span id="sort-event_count"></span></button></th><th id="duration-col-header" style="display:none"><button id="duration-sort-btn" class="action-btn" type="button" title="Duración total de alertas por regla" onclick="setSort('duration')">Duración total de alertas <span id="sort-duration"></span></button></th></tr></thead><tbody id="rows"></tbody></table>
  <div class="top"><button id="prev">Prev</button><span id="page"></span><button id="next">Next</button></div>
  <script>
    let currentPage=1;let totalPages=1;let sortBy='started_at';let sortDir='desc';let alertCenterTimezone='UTC';
    const initialParams=new URLSearchParams(window.location.search);let activeOnly=initialParams.get('active_only')==='1';let groupByRule=initialParams.get('group_by_rule')==='1';let useEpisodes=initialParams.get('use_episodes')==='1';
    let activeFilterSnapshot=activeOnly?{values:{search_alerts:'',status:'',severity:'',cluster:'',namespace:'',deployment:'',pod:'',from:'',to:''},activeOnly:false,groupByRule,useEpisodes,sortBy:'started_at',sortDir:'desc'}:null;
    let groupByRuleSnapshot=groupByRule?{values:{search_alerts:'',status:'',severity:'',cluster:'',namespace:'',deployment:'',pod:'',from:'',to:''},activeOnly,groupByRule:false,useEpisodes:false,sortBy:'started_at',sortDir:'desc'}:null;
    let durationFilterSnapshot=null;
    let individualDurationSnapshot=useEpisodes?{values:{search_alerts:'',status:'',severity:'',cluster:'',namespace:'',deployment:'',pod:'',from:'',to:''},activeOnly,groupByRule,useEpisodes:false,sortBy:'started_at',sortDir:'desc'}:null;
    const fields=['search_alerts','status','severity','cluster','namespace','deployment','pod','from','to'];
    function queryString(withPage=true){const p=new URLSearchParams();for(const f of fields){const v=document.getElementById(f).value.trim();if(!v)continue;if(f==='search_alerts'){p.set('alert_name',v);}else{p.set(f,v);}}if(activeOnly){p.set('active_only','1');}if(groupByRule){p.set('group_by_rule','1');}if(useEpisodes){p.set('use_episodes','1');}p.set('sort_by',sortBy);p.set('sort_dir',sortDir);if(withPage){p.set('page',currentPage);p.set('page_size',25)}return p.toString()}
    function fillDatalist(id,items){const dl=document.getElementById(id);if(!dl)return;dl.innerHTML='';(items||[]).slice(0,10).forEach(v=>{const o=document.createElement('option');o.value=v;dl.appendChild(o);});}
    function hasQuickFilterActive(){return !!activeFilterSnapshot||!!groupByRuleSnapshot||!!durationFilterSnapshot||!!individualDurationSnapshot;}
    function updateApplyButtonState(){const hasActive=fields.some(f=>document.getElementById(f).value.trim()!=='');document.getElementById('apply-btn').classList.toggle('apply-btn-active',hasActive);renderClearFiltersButtonState();}
    function renderClearFiltersButtonState(){const btn=document.getElementById('clear-filters-btn');if(!btn)return;const hasFieldFilters=fields.some(f=>document.getElementById(f).value.trim()!=='');const enabled=hasFieldFilters||hasQuickFilterActive();btn.classList.toggle('apply-btn-active',enabled);btn.classList.toggle('is-active',enabled);}
    async function loadFilterOptions(){const r=await fetch('/api/alerts/filter-options');if(r.status!==200)return;const d=await r.json();fillDatalist('severity_opts',d.severities);fillDatalist('cluster_opts',d.clusters);fillDatalist('namespace_opts',d.namespaces);fillDatalist('deployment_opts',d.deployments);fillDatalist('pod_opts',d.pods);}
    async function loadAlertNameSuggestions(term){const url='/api/alerts/filter-options?alert_name_like='+encodeURIComponent(term||'');const r=await fetch(url);if(r.status!==200)return;const d=await r.json();fillDatalist('search_alerts_opts',d.alert_names);}
    async function loadOverview(){const res=await fetch('/api/alerts/overview?'+queryString(false));const d=await res.json();const c=document.getElementById('overview');c.innerHTML='';[['Active',d.active_alerts],['Firing in range',d.firing_in_range],['Resolved in range',d.resolved_in_range],['Episodes',d.total_episodes]].forEach(x=>{const div=document.createElement('div');div.className='card';div.innerHTML='<b>'+x[0]+'</b><div>'+x[1]+'</div>';c.appendChild(div);});}
    function sevClass(s){if(!s)return '';if(s.includes('critical'))return 'sev-critical';if(s.includes('warn'))return 'sev-warning';return 'sev-info'}
    async function loadConfiguredTimezone(){try{const res=await fetch('/admin/settings/timezone');if(!res.ok)return;const data=await res.json();if(data&&data.timezone){alertCenterTimezone=data.timezone;}}catch(_){/* no-op */}}
    function fmtDate(value){return new Date(value).toLocaleString('es-AR',{hour12:false,timeZone:alertCenterTimezone});}
    function clampDescription(value){const txt=(value||'').trim();if(!txt)return '-';return txt.length>65?txt.slice(0,65)+'…':txt;}
    function toggleRuleMenu(event,episodeId,ruleName){event.preventDefault();event.stopPropagation();document.querySelectorAll('.rule-menu').forEach(m=>m.remove());const menu=document.createElement('div');menu.className='rule-menu';menu.style.position='fixed';menu.style.zIndex='9999';menu.style.background='#111827';menu.style.border='1px solid #334155';menu.style.borderRadius='8px';menu.style.padding='8px';menu.style.display='flex';menu.style.flexDirection='column';menu.style.gap='6px';const relatedURL='/alerts?alert_name='+encodeURIComponent(ruleName);const eventURL=episodeId?('/alerts/'+episodeId):relatedURL;menu.innerHTML='<a href="'+eventURL+'" style="color:#93c5fd;text-decoration:none;">Ir a episodio</a><a href="'+relatedURL+'" style="color:#93c5fd;text-decoration:none;">Episodios relacionados</a>';document.body.appendChild(menu);menu.style.left=Math.min(window.innerWidth-240,event.clientX)+'px';menu.style.top=Math.min(window.innerHeight-120,event.clientY)+'px';setTimeout(()=>{document.addEventListener('click',()=>menu.remove(),{once:true});},0);}
    function formatDurationHMS(value){const n=Number(value);if(!Number.isFinite(n)||n<=0)return '00:00:00';const totalSeconds=Math.round(n*3600);const hh=Math.floor(totalSeconds/3600);const mm=Math.floor((totalSeconds%3600)/60);const ss=totalSeconds%60;const pad=(v)=>String(v).padStart(2,'0');return pad(hh)+':'+pad(mm)+':'+pad(ss);}
    function renderMetricHeader(){const metricBtn=document.getElementById('metric-sort-btn');if(!metricBtn)return;const durationEnabled=!!durationFilterSnapshot;if(durationEnabled){metricBtn.setAttribute('title','Cantidad total de alertas por regla');metricBtn.setAttribute('onclick',"setSort('event_count')");metricBtn.innerHTML='Alertas <span id=\"sort-event_count\"></span>';}else{metricBtn.setAttribute('title','Cantidad de alertas en firing por regla (solo Top alertas)');metricBtn.setAttribute('onclick',"setSort('event_count')");metricBtn.innerHTML='Alertas firing <span id=\"sort-event_count\"></span>';}}
    function renderDurationHeader(){const btn=document.getElementById('duration-sort-btn');if(!btn)return;if(individualDurationSnapshot){btn.setAttribute('title','Duración individual por alerta');btn.innerHTML='Duración de alerta <span id=\"sort-duration\"></span>';}else{btn.setAttribute('title','Duración total de alertas por regla');btn.innerHTML='Duración total de alertas <span id=\"sort-duration\"></span>';}}
    async function loadData(page){currentPage=page;const res=await fetch('/api/alerts/episodes?'+queryString(true));const d=await res.json();totalPages=d.total_pages||1;document.getElementById('page').innerText='Page '+d.page+' / '+totalPages+' (total '+d.total+')';document.getElementById('prev').disabled=currentPage<=1;document.getElementById('next').disabled=currentPage>=totalPages;const tbody=document.getElementById('rows');tbody.innerHTML='';const averageDurationEnabled=!!durationFilterSnapshot;const individualDurationEnabled=!!individualDurationSnapshot;const eventsHeader=document.getElementById('events-col-header');if(eventsHeader){eventsHeader.style.display=groupByRule?'':'none';}const durationHeader=document.getElementById('duration-col-header');if(durationHeader){durationHeader.style.display=((groupByRule&&averageDurationEnabled)||individualDurationEnabled)?'':'none';}renderMetricHeader();renderDurationHeader();(d.items||[]).forEach(r=>{const tr=document.createElement('tr');const cells=[];const ruleCell=document.createElement('td');ruleCell.className='rule-cell';const link=document.createElement('a');link.href='#';link.textContent=r.rule_name||'';link.addEventListener('click',(ev)=>toggleRuleMenu(ev,r.episode_id||'',r.rule_name||''));ruleCell.appendChild(link);cells.push(ruleCell);const statusCell=document.createElement('td');statusCell.innerHTML='<span class="pill '+r.status+'">'+r.status+'</span>';cells.push(statusCell);const descCell=document.createElement('td');descCell.className='desc-cell';const rawDescription=(r.description||'').trim();descCell.textContent=clampDescription(rawDescription);descCell.title=rawDescription||'-';cells.push(descCell);const clusterCell=document.createElement('td');clusterCell.textContent=r.cluster||'-';cells.push(clusterCell);const nsCell=document.createElement('td');nsCell.textContent=r.namespace||'-';cells.push(nsCell);const depCell=document.createElement('td');depCell.textContent=r.deployment||'-';cells.push(depCell);const podCell=document.createElement('td');podCell.textContent=r.pod||'-';cells.push(podCell);const startedCell=document.createElement('td');startedCell.textContent=fmtDate(r.started_at);cells.push(startedCell);const eventsCell=document.createElement('td');eventsCell.textContent=groupByRule?String(r.event_count):'-';if(!groupByRule){eventsCell.style.display='none';}cells.push(eventsCell);const durationCell=document.createElement('td');if(groupByRule&&averageDurationEnabled){durationCell.textContent=formatDurationHMS(r.duration_hrs);}else if(individualDurationEnabled){durationCell.textContent=(r.status==='resolved')?formatDurationHMS(r.duration_hrs):'-';}else{durationCell.textContent='-';}if(!((groupByRule&&averageDurationEnabled)||individualDurationEnabled)){durationCell.style.display='none';}cells.push(durationCell);cells.forEach(td=>tr.appendChild(td));tbody.appendChild(tr);});await loadOverview();updateApplyButtonState();renderGroupButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();}
    function downloadCsv(){window.location='/api/alerts/export.csv?'+queryString(false)}
    function getViewState(){const values={};fields.forEach(f=>{const el=document.getElementById(f);values[f]=el?el.value:'';});return {values,activeOnly,groupByRule,useEpisodes,sortBy,sortDir};}
    function applyViewState(state){if(!state)return;fields.forEach(f=>{const el=document.getElementById(f);if(el){el.value=state.values[f]||'';}});activeOnly=!!state.activeOnly;groupByRule=!!state.groupByRule;useEpisodes=!!state.useEpisodes;sortBy=state.sortBy||'started_at';sortDir=state.sortDir||'desc';}
    function clearAllFilters(){fields.forEach(f=>{const el=document.getElementById(f);if(el){el.value='';}});activeOnly=false;groupByRule=false;useEpisodes=false;activeFilterSnapshot=null;groupByRuleSnapshot=null;durationFilterSnapshot=null;individualDurationSnapshot=null;sortBy='started_at';sortDir='desc';renderSortIndicators();updateApplyButtonState();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();loadData(1);}
    function filterActiveAlerts(){if(activeFilterSnapshot){applyViewState(activeFilterSnapshot);activeFilterSnapshot=null;renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);return;}activeFilterSnapshot=getViewState();durationFilterSnapshot=null;individualDurationSnapshot=null;groupByRuleSnapshot=null;activeOnly=true;groupByRule=false;useEpisodes=false;sortBy='started_at';sortDir='desc';renderSortIndicators();renderActiveFilterButtonState();renderGroupButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);}
    function toggleGroupByRule(){if(groupByRuleSnapshot){applyViewState(groupByRuleSnapshot);groupByRuleSnapshot=null;renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);return;}groupByRuleSnapshot=getViewState();activeFilterSnapshot=null;durationFilterSnapshot=null;individualDurationSnapshot=null;activeOnly=false;groupByRule=true;useEpisodes=false;sortBy='event_count';sortDir='desc';renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);}
    function toggleDurationFilter(){if(durationFilterSnapshot){applyViewState(durationFilterSnapshot);durationFilterSnapshot=null;renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);return;}durationFilterSnapshot=getViewState();activeFilterSnapshot=null;groupByRuleSnapshot=null;individualDurationSnapshot=null;activeOnly=false;groupByRule=true;useEpisodes=true;sortBy='duration';sortDir='desc';renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);}
    function toggleIndividualDurationFilter(){if(individualDurationSnapshot){applyViewState(individualDurationSnapshot);individualDurationSnapshot=null;renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);return;}individualDurationSnapshot=getViewState();activeFilterSnapshot=null;groupByRuleSnapshot=null;durationFilterSnapshot=null;activeOnly=false;groupByRule=false;useEpisodes=true;sortBy='duration';sortDir='desc';renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();updateApplyButtonState();loadData(1);}
    function renderGroupButtonState(){const btn=document.getElementById('group-by-rule-btn');const enabled=!!groupByRuleSnapshot;if(btn){btn.textContent='Filtrar por top alertas';btn.classList.toggle('apply-btn-active',enabled);btn.classList.toggle('is-active',enabled);}}
    function renderActiveFilterButtonState(){const btn=document.getElementById('active-filter-btn');const enabled=!!activeFilterSnapshot;if(btn){btn.textContent='Filtrar alertas activas';btn.classList.toggle('is-active',enabled);btn.classList.toggle('apply-btn-active',enabled);}}
    function renderDurationFilterButtonState(){const btn=document.getElementById('duration-filter-btn');const enabled=!!durationFilterSnapshot;if(btn){btn.textContent='Filtrar por duración agrupada';btn.classList.toggle('is-active',enabled);btn.classList.toggle('apply-btn-active',enabled);}}
    function renderIndividualDurationFilterButtonState(){const btn=document.getElementById('individual-duration-filter-btn');const enabled=!!individualDurationSnapshot;if(btn){btn.textContent='Filtrar por duración individual';btn.classList.toggle('is-active',enabled);btn.classList.toggle('apply-btn-active',enabled);}}
    function renderSortIndicators(){['rule_name','status','severity','cluster','namespace','deployment','pod','started_at','event_count','duration'].forEach(col=>{const el=document.getElementById('sort-'+col);if(el){el.textContent=(sortBy===col?(sortDir==='asc'?'↑':'↓'):'↕');}});}
    function setSort(column){if(sortBy===column){sortDir=sortDir==='asc'?'desc':'asc';}else{sortBy=column;sortDir='asc';}renderSortIndicators();loadData(1);}
    function initFiltersFromQuery(){const p=new URLSearchParams(window.location.search);const alertName=p.get('alert_name')||p.get('alert_name_prefix')||'';const status=p.get('status')||'';if(alertName){const search=document.getElementById('search_alerts');if(search){search.value=alertName;}}if(status){const statusSelect=document.getElementById('status');if(statusSelect){statusSelect.value=status;}}}
    document.getElementById('prev').onclick=()=>loadData(currentPage-1);
    document.getElementById('next').onclick=()=>loadData(currentPage+1);
    fields.forEach(f=>{const el=document.getElementById(f);if(el){el.addEventListener('input',()=>{updateApplyButtonState();if(f==='search_alerts'){loadAlertNameSuggestions(el.value);}});el.addEventListener('change',updateApplyButtonState);}});
    (async function init(){renderSortIndicators();renderGroupButtonState();renderActiveFilterButtonState();renderDurationFilterButtonState();renderIndividualDurationFilterButtonState();initFiltersFromQuery();await loadConfiguredTimezone();loadFilterOptions();loadAlertNameSuggestions(document.getElementById('search_alerts').value||'');loadData(1);})();
  </script>
</body>
</html>`

const alertCenterDetailHTML = `<!doctype html><html><head><meta charset="utf-8"/><title>Episode Detail</title><style>body{background:#0b0f14;color:#e5e7eb;font-family:Inter,system-ui;padding:20px}pre{background:#111827;padding:12px;border-radius:8px;overflow:auto}li{margin:8px 0;border-left:2px solid #334155;padding-left:12px}</style></head><body><a href="/alerts">← Alert Center</a><h1>Episode Detail</h1><div id="meta"></div><h3>Labels</h3><pre id="labels"></pre><h3>Timeline</h3><ul id="timeline"></ul><h3>Raw Event (latest)</h3><pre id="raw"></pre><script>const id=window.location.pathname.split('/').pop();let alertCenterTimezone='UTC';const fmtDate=(value)=>new Date(value).toLocaleString('es-AR',{hour12:false,timeZone:alertCenterTimezone});async function loadTimezone(){try{const res=await fetch('/admin/settings/timezone');if(!res.ok)return;const data=await res.json();if(data&&data.timezone){alertCenterTimezone=data.timezone;}}catch(_){/* no-op */}}async function load(){await loadTimezone();const r=await fetch('/api/alerts/episodes/'+id);if(r.status!==200){document.body.innerHTML+='<p>Episode not found</p>';return}const d=await r.json();document.getElementById('meta').innerHTML='<p><b>'+d.episode.rule_name+'</b> | '+d.episode.status+' | '+d.episode.severity+'</p><p>Episode ID: '+d.episode.episode_id+'</p><p>Fingerprint: '+d.episode.fingerprint+'</p><p>Started: '+fmtDate(d.episode.started_at)+' | Last seen: '+fmtDate(d.episode.last_seen_at)+'</p><p>Event count: '+d.episode.event_count+'</p>';document.getElementById('labels').textContent=JSON.stringify(d.labels,null,2);const t=document.getElementById('timeline');t.innerHTML='';(d.events||[]).forEach(ev=>{const li=document.createElement('li');li.innerHTML='<b>'+ev.status.toUpperCase()+'</b> · '+fmtDate(ev.received_at)+'<br/>'+(ev.summary||'')+' '+(ev.description||'');t.appendChild(li)});if(d.events&&d.events.length>0){document.getElementById('raw').textContent=JSON.stringify(d.events[d.events.length-1],null,2)}}load();</script></body></html>`
