// AETHEL QA MOCK BACKEND (task-14 / P12) — injected BEFORE app modules in the harness copy.
//
// Installs a deterministic in-page mock for the same-origin API surface the five tested
// surfaces use: SPHERE dashboard (manifest/layout/snapshot/SSE), GLOBAL WATCH
// (feeds/risk/alerts/personal impact/geoint), SPACE dashboard (partial + unavailable
// snapshots), SHADOW OSINT (query/report/export) and PLAN-MODE (plans/approve/reject).
//
// This file never loads in the shipped application: run_qa.py copies frontend/ to a
// temporary directory and adds the script tag to that copy only.
(function () {
  'use strict';

  // HARD SAFETY: the harness loads the real app. Aethel's personal-notice/voice modules can
  // call speechSynthesis; on Windows that reaches OS TTS even with --mute-audio and made the
  // operator's machine speak repeatedly during a QA run. Neutralise speech before app code.
  try {
    if (window.speechSynthesis) {
      window.speechSynthesis.speak = function () {};
      window.speechSynthesis.cancel = function () {};
      window.speechSynthesis.pause = function () {};
      window.speechSynthesis.resume = function () {};
      window.speechSynthesis.getVoices = function () { return []; };
    }
    window.SpeechSynthesisUtterance = function SpeechSynthesisUtterance(text) {
      this.text = String(text || '');
      this.lang = '';
      this.volume = 0;
      this.rate = 1;
      this.pitch = 1;
    };
  } catch (error) {
    // A broken stub must not break the QA run; the Chrome flag is the second line of defence.
    void error;
  }

  const params = new URLSearchParams(window.location.search);
  const scenario = params.get('qa') || 'dashboard';
  const viewport = params.get('vp') || 'desktop';
  // WebGL-off runs pass qa_expect=fallback so the driver hard-asserts the 2D fallback
  // instead of accepting "either 3D canvas or fallback".
  const expect = params.get('qa_expect') || 'either';

  const QA = {
    scenario,
    viewport,
    expect,
    fetchCalls: [],
    eventSources: [],
    downloads: [],
    errors: [],
    consoleErrors: [],
    consoleWarnings: [],
    spaceWeatherAttempts: 0,
  };
  window.__QA = QA;

  const now = Date.now();
  const iso = (offsetMs) => new Date(now + (offsetMs || 0)).toISOString();

  QA.resourceErrors = [];
  window.addEventListener('error', (event) => {
    const target = event.target;
    if (target && target !== window && target.tagName) {
      // Resource (img/script/link) load failure: not a JavaScript page error.
      QA.resourceErrors.push({ tag: String(target.tagName), url: String(target.src || target.href || '') });
      return;
    }
    QA.errors.push('window.error: ' + String(event.message || (event.error && event.error.message) || event.error));
  }, true);
  window.addEventListener('unhandledrejection', (event) => {
    const reason = event.reason;
    QA.errors.push('unhandledrejection: ' + String((reason && reason.message) || reason));
  });
  const originalConsoleError = console.error.bind(console);
  const originalConsoleWarn = console.warn.bind(console);
  console.error = function () {
    QA.consoleErrors.push(Array.from(arguments).map(String).join(' '));
    originalConsoleError.apply(console, arguments);
  };
  console.warn = function () {
    QA.consoleWarnings.push(Array.from(arguments).map(String).join(' '));
    originalConsoleWarn.apply(console, arguments);
  };

  // ---------------------------------------------------------------- fixtures --
  const DASHBOARD_MANIFEST = {
    schema_version: 1,
    widgets: [
      { id: 'travel', title: 'TRIP PLANNER', object_type: 'trip', capability: 'globalwatch.read', deep_link_app: 'travel', order: 0 },
      { id: 'planner', title: 'MASTER PLANNER', object_type: 'plan', capability: 'tasks.read', deep_link_app: 'planner', order: 1 },
      { id: 'runs', title: 'RUN AGENT', object_type: 'run', capability: 'runs.read', deep_link_app: 'runs', order: 2 },
      { id: 'markets', title: 'MARKET PULSE', object_type: 'market', capability: 'market.read', deep_link_app: 'market', order: 3 },
    ],
  };
  const DASHBOARD_LAYOUT_INITIAL = {
    desktop: 'PERSONAL',
    schema_version: 1,
    updated_at: iso(-3600000),
    cards: [
      { id: 'travel', order: 0, visible: true },
      { id: 'planner', order: 1, visible: false },
      { id: 'runs', order: 2, visible: true },
      { id: 'markets', order: 3, visible: true },
    ],
  };
  const DASHBOARD_SNAPSHOT = {
    summary: { total: 4, ok: 3, empty: 0, error: 1, unavailable: 0 },
    widgets: [
      { id: 'travel', title: 'TRIP PLANNER', app_id: 'travel', status: 'ok', value: 'BERLIN → ROM · 12.–18. DEZ', detail: 'Nächste Reise · 2 Impacts', source: 'PLANNER' },
      { id: 'planner', title: 'MASTER PLANNER', app_id: 'planner', status: 'ok', value: '3 MEILENSTEINE', detail: '1 Meilenstein überfällig', source: 'PLANNER' },
      { id: 'runs', title: 'RUN AGENT', app_id: 'runs', status: 'ok', value: '2 AKTIVE RUNS', detail: 'Agent-Kernel', source: 'KERNEL' },
      { id: 'markets', title: 'MARKET PULSE', app_id: 'market', status: 'error', value: 'NICHT ERREICHBAR', detail: 'Markt-API offline.' },
    ],
  };

  const GW_EVENTS = [
    {
      id: 'gw-ev-1', title: 'Ostsee-Pipeline: Druckabfall gemeldet',
      summary: 'Ein Betreiber meldet einen ungeklärten Druckabfall an einer Ostsee-Pipeline. Ursache unbestätigt.',
      source: 'REUTERS QA', domain: 'energy', timestamp: iso(-30 * 60000), confidence: 0.82,
      severity: 'HIGH', status: 'verified', lat: 54.32, lon: 18.41, url: 'https://example.test/gw/1',
      provenance: 'collector:rss', language: 'de', tier: 'raw', altitude: null, freshness: null,
    },
    {
      id: 'gw-ev-2', title: 'Cyber-Angriff auf Hafenlogistik',
      summary: 'Ransomware-Aktivität gegen einen Hafenbetreiber gemeldet; operative Auswirkungen unklar.',
      source: 'CERT QA', domain: 'cyber', timestamp: iso(-95 * 60000), confidence: 0.55,
      severity: 'MEDIUM', status: 'unverified', lat: 53.55, lon: 9.99, url: 'https://example.test/gw/2',
      provenance: 'collector:cert', language: 'de', tier: 'inference',
    },
    {
      id: 'gw-quake-1', title: 'M5.1 Erdbeben nahe Kreta',
      summary: 'USGS meldet ein Erdbeben der Stärke 5.1 südlich von Kreta.',
      source: 'USGS QA', domain: 'geo', timestamp: iso(-150 * 60000), confidence: 0.95,
      severity: 'MEDIUM', status: 'verified', lat: 34.8, lon: 25.1, magnitude: 5.1,
      hazard_type: 'earthquake', url: 'https://example.test/gw/quake',
    },
  ];
  const GW_RISKS = {
    risks: [
      {
        region_id: 'GERMANY', region_name: 'GERMANY', overall_risk: 72.5,
        primary_drivers: ['Energiepreis-Schock', 'Cyber-Druck auf Logistik', 'Wahlkampf-Spannung'],
        trend: 'up', evaluation_source: 'ai', cache_age_hours: 1.5,
        ai_narrative: 'Die Lage ist angespannt: Energie und Cyber wirken gleichzeitig auf die Infrastruktur.',
        geopolitical_risk: 7.1, conflict_risk: 4.2, cyber_risk: 6.8, infrastructure_risk: 5.4, economic_risk: 6.1,
        references: [{ title: 'QA-Referenz Energie', url: 'https://example.test/risk/1' }],
      },
      {
        region_id: 'BALTIC', region_name: 'BALTIC STATES', overall_risk: 61.0,
        primary_drivers: ['Maritime Zwischenfälle'],
        trend: 'stable', evaluation_source: 'ai', cache_age_hours: 2.0,
        ai_narrative: 'Maritime Zwischenfälle prägen die Bewertung; keine Eskalation bestätigt.',
        geopolitical_risk: 6.0, conflict_risk: 5.2, cyber_risk: 3.1, infrastructure_risk: 4.0, economic_risk: 3.4,
      },
    ],
  };

  const SPACE_SOURCES_OK = {
    noaa_kp: { id: 'noaa_kp', label: 'NOAA Kp', provider: 'NOAA SWPC', role: 'primary', state: 'ok', configured: true, latency_ms: 120, updated_at: iso(-600000) },
    noaa_plasma: { id: 'noaa_plasma', label: 'NOAA Plasma', provider: 'NOAA SWPC', role: 'primary', state: 'ok', configured: true, latency_ms: 210, updated_at: iso(-600000) },
    noaa_ovation: { id: 'noaa_ovation', label: 'NOAA OVATION', provider: 'NOAA SWPC', role: 'primary', state: 'ok', configured: true, latency_ms: 340, updated_at: iso(-600000) },
    noaa_xray: { id: 'noaa_xray', label: 'NOAA GOES X-Ray', provider: 'NOAA SWPC', role: 'primary', state: 'ok', configured: true, latency_ms: 180, updated_at: iso(-600000) },
    noaa_dst: { id: 'noaa_dst', label: 'Kyoto Dst', provider: 'WDC Kyoto', role: 'primary', state: 'ok', configured: true, latency_ms: 260, updated_at: iso(-600000) },
    noaa_ssn: { id: 'noaa_ssn', label: 'Sunspot Number', provider: 'NOAA SWPC', role: 'fallback', state: 'ok', configured: true, latency_ms: 140, updated_at: iso(-600000) },
    noaa_rtsw: { id: 'noaa_rtsw', label: 'DSCOVR RTSW', provider: 'NOAA SWPC', role: 'primary', state: 'ok', configured: true, latency_ms: 190, updated_at: iso(-600000) },
  };
  const SPACE_FIELDS_OK = {
    kp_index: { source: 'noaa_kp', state: 'ok', updated_at: iso(-600000) },
    kp_status: { source: 'noaa_kp', state: 'ok', derived: true },
    g_scale: { source: 'noaa_kp', state: 'ok', derived: true },
    r_scale: { source: 'noaa_xray', state: 'ok', derived: true },
    s_scale: { source: 'noaa_plasma', state: 'ok', derived: true },
    solar_wind_speed_km_s: { source: 'noaa_plasma', state: 'ok', updated_at: iso(-600000) },
    solar_wind_density_p_cm3: { source: 'noaa_plasma', state: 'ok' },
    bt_total_nt: { source: 'noaa_plasma', state: 'ok' },
    bz_vector_nt: { source: 'noaa_plasma', state: 'ok' },
    dst_index_nt: { source: 'noaa_dst', state: 'ok' },
    dst_status: { source: 'noaa_dst', state: 'ok', derived: true },
    flare_max_72h: { source: 'noaa_xray', state: 'ok' },
    flare_last_class: { source: 'noaa_xray', state: 'ok' },
    flare_last_time: { source: 'noaa_xray', state: 'ok' },
    solar_xray_flux_class: { source: 'noaa_xray', state: 'ok' },
    proton_flux_10mev: { source: 'noaa_xray', state: 'ok' },
    recent_flares: { source: 'noaa_xray', state: 'ok' },
    sunspot_count: { source: 'noaa_ssn', state: 'ok' },
    aurora_north_power_gw: { source: 'noaa_ovation', state: 'ok' },
    aurora_south_power_gw: { source: 'noaa_ovation', state: 'ok' },
    aurora_hemispheric_power_gw: { source: 'noaa_ovation', state: 'ok' },
    aurora_activity_level: { source: 'noaa_ovation', state: 'ok' },
    aurora_min_lat: { source: 'noaa_ovation', state: 'ok' },
    prob_m_class: { source: 'noaa_xray', state: 'not_configured' },
    prob_x_class: { source: 'noaa_xray', state: 'not_configured' },
    prob_proton: { source: 'noaa_xray', state: 'not_configured' },
    geo_forecast: { source: 'noaa_kp', state: 'ok', derived: true },
  };
  const SPACE_VALUES_OK = {
    kp_index: 4.3, kp_status: 'QUIET', g_scale: 1, r_scale: 0, s_scale: 0,
    solar_wind_speed_km_s: 512.4, solar_wind_density_p_cm3: 4.8, bt_total_nt: 7.2, bz_vector_nt: -2.1,
    dst_index_nt: -12, dst_status: 'QUIET', flare_max_72h: 'M2.1', flare_last_class: 'C4.2',
    flare_last_time: iso(-5400000), solar_xray_flux_class: 'C4.2', proton_flux_10mev: 0.12,
    recent_flares: ['C4.2', 'M2.1'], sunspot_count: 87,
    aurora_north_power_gw: 12.5, aurora_south_power_gw: 3.2, aurora_hemispheric_power_gw: 15.7,
    aurora_activity_level: 'MODERATE', aurora_min_lat: '52°',
    geo_forecast: 'G1 (minor)',
  };
  function spaceSnapshotFull(mode) {
    return Object.assign({
      timestamp: iso(-600000),
      generated_at: iso(-600000),
      snapshot_state: 'ok',
      partial: false,
      stale: false,
      cache: 'miss',
      failed_sources: [],
      sources: SPACE_SOURCES_OK,
      fields: SPACE_FIELDS_OK,
      series_xray: [], series_mag_bz: [], series_proton: [], series_wind: [], series_kp: [], series_dst: [],
    }, SPACE_VALUES_OK, { snapshot_state: 'ok', cache: mode === 'retry' ? 'miss' : 'miss' });
  }
  function spaceSnapshotPartial() {
    const sources = Object.assign({}, SPACE_SOURCES_OK);
    sources.noaa_plasma = { id: 'noaa_plasma', label: 'NOAA Plasma', provider: 'NOAA SWPC', role: 'primary', state: 'unreachable', configured: true, detail: 'HTTP 503 vom Provider', http_status: 503 };
    sources.noaa_ovation = { id: 'noaa_ovation', label: 'NOAA OVATION', provider: 'NOAA SWPC', role: 'primary', state: 'timeout', configured: true, detail: 'Timeout nach 8000 ms' };
    sources.noaa_rtsw = { id: 'noaa_rtsw', label: 'DSCOVR RTSW', provider: 'NOAA SWPC', role: 'primary', state: 'not_configured', configured: false };
    const fields = Object.assign({}, SPACE_FIELDS_OK);
    ['solar_wind_speed_km_s', 'solar_wind_density_p_cm3', 'bt_total_nt', 'bz_vector_nt'].forEach((key) => {
      fields[key] = { source: 'noaa_plasma', state: 'unreachable', detail: 'HTTP 503 vom Provider' };
    });
    ['aurora_north_power_gw', 'aurora_south_power_gw', 'aurora_hemispheric_power_gw', 'aurora_activity_level', 'aurora_min_lat'].forEach((key) => {
      fields[key] = { source: 'noaa_ovation', state: 'timeout' };
    });
    const values = Object.assign({}, SPACE_VALUES_OK);
    ['solar_wind_speed_km_s', 'solar_wind_density_p_cm3', 'bt_total_nt', 'bz_vector_nt',
      'aurora_north_power_gw', 'aurora_south_power_gw', 'aurora_hemispheric_power_gw', 'aurora_activity_level', 'aurora_min_lat'].forEach((key) => {
      values[key] = null;
    });
    return Object.assign({
      timestamp: iso(-600000), generated_at: iso(-600000),
      snapshot_state: 'partial', partial: true, stale: false, cache: 'miss',
      failed_sources: ['noaa_plasma', 'noaa_ovation'],
      sources, fields,
      series_xray: [], series_mag_bz: [], series_proton: [], series_wind: [], series_kp: [], series_dst: [],
    }, values);
  }

  const SHADOW_STATUS = {
    sources: 3, enabled_sources: 2, pending_items: 2, processed_items: 5, stale_items: 1,
    reports: 2, batch_min: 40, batch_max: 60, analysis_running: false, collection_running: false,
    autonomy_enabled: false, intake_window_hours: 24, context_dossiers: 1,
  };
  const SHADOW_CACHE = {
    generated_at: iso(-60000), expires_at: iso(240000), ttl_seconds: 300, from_cache: false,
    authority: 'derived_from_sealed_shadow_state', scope: 'shadow-state', state_fingerprint: 'qa-fingerprint-0123456789abcdef',
    sources: { total: 3, enabled: 2, healthy: 2, erroring: 1, never_fetched: 0 },
    buffer: { total: 5, pending: 2, processed: 3, stale: 1, intake_window_hours: 24, retention_limit: 500 },
    reports: { total: 2, by_kind: { daily: 1, batch: 1 }, by_threat: { HIGH: 1, MEDIUM: 1 }, evidence_records: 3, evidence_resolved: 2, evidence_unresolved: 1, reports_with_unresolved_evidence: 1 },
    data_gaps: ['QA-Mock: eine Evidenz-ID ist nicht mehr im Puffer'],
  };
  const SHADOW_SOURCES = {
    sources: [
      { id: 'src-a', name: 'Alpha Feed', type: 'rss', domain: 'military', enabled: true, last_state: 'healthy', last_fetch: iso(-60000), last_error: '' },
    ],
  };
  const SHADOW_REGION = {
    region_name: 'Baltic Arc', region_id: 'BALTIC', latitude: 56, longitude: 22,
    security_score: 20, conflict_level: 'WAR', confidence: 80, trend: 'DETERIORATING',
    evidence: { total: 1, resolved: 1, unresolved: 0 },
    report_id: 'report-new', report_kind: 'daily', report_created_at: iso(-600000),
    assessment: 'Evidenzgebundene Bewertung des Ostseeraums aus QA-Mock-Daten.',
  };
  const SHADOW_LINK = {
    attacker_name: 'Actor A', target_name: 'Actor B', attacker_latitude: 55, attacker_longitude: 37,
    target_latitude: 50, target_longitude: 30, action: 'STRIKE', confidence: 75,
    evidence: { total: 1, resolved: 1, unresolved: 0 },
    report_id: 'report-new', report_kind: 'daily', report_created_at: iso(-600000),
    assessment: 'Streik-Vektor gebunden an QA-Mock-Evidenz.',
  };
  const SHADOW_REPORT_SUMMARY = {
    id: 'report-new', kind: 'daily', threat_level: 'HIGH', created_at: iso(-600000),
    items_analyzed: 42, content_sha256: 'sha256-qa-report-new', summary: 'Evidenzgebundene strategische Bewertung aus QA-Mock-Daten.',
    summary_truncated: false, regions: 2, conflict_links: 1, forecast_matrix: 1, market_snapshot: 2,
    evidence: { total: 3, resolved: 2, unresolved: 1 }, source_names: ['Alpha Feed', 'Beta Feed'],
  };
  const SHADOW_REPORT = {
    id: 'report-new', kind: 'daily', threat_level: 'HIGH', created_at: iso(-600000),
    summary: 'Evidenzgebundene strategische Bewertung aus QA-Mock-Daten.',
    situation: 'Die Lage bleibt angespannt; der QA-Mock bewertet nur gelieferte Evidenz.',
    cui_bono: 'Nicht abschließend bestimmbar.',
    strategic_reality: 'Keine Eskalation bestätigt; Beobachtung fortsetzen.',
    divergences: 'Quellen widersprechen sich zur Ursache.',
    confirmed_vectors: 'Ein gerichteter Vektor bestätigt.',
    regions: [SHADOW_REGION],
    conflict_links: [SHADOW_LINK],
    forecast_matrix: [{ sector: 'ENERGIE', horizon: '72H', prediction: 'Weitere Preisvolatilität wahrscheinlich, keine Richtungsgarantie.', probability: 55, direction: 'UP', instruments: ['BRENT'], evidence_ids: ['ev-1'] }],
    market_snapshot: [
      { symbol: 'BRENT', name: 'Brent Crude', category: 'energy', currency: 'USD', price: 84.12, change_24h_percent: 2.4, observed_at: iso(-600000), source: 'QA-Mock' },
      { symbol: 'GOLD', name: 'Gold', category: 'metal', currency: 'USD', price: 2410.5, change_24h_percent: -0.4, observed_at: iso(-600000), source: 'QA-Mock' },
    ],
    evidence_ids: ['ev-1', 'ev-missing'], items_analyzed: 42, content_sha256: 'sha256-qa-report-new',
  };
  const SHADOW_PROVENANCE = {
    report_id: 'report-new', authority: 'ai_evidence_bound_dossiers',
    evidence: {
      total: 3, resolved: 2, unresolved: 1,
      note: 'Eine Evidenz-ID ist nicht mehr im Puffer; sie wird als unresolved ausgewiesen.',
      items: [
        { id: 'ev-1', status: 'resolved', title: 'Baltic exercise', source_name: 'Alpha Feed', published_at: iso(-7200000) },
        { id: 'ev-missing', status: 'unresolved', reason: 'nicht mehr im Puffer', source_name: 'Beta Feed' },
      ],
    },
    integrity: 'sealed-sha256-ok',
    sources: [
      { name: 'Alpha Feed', domain: 'military', enabled: true, last_state: 'healthy', referenced_items: 1, source_id: 'src-a' },
    ],
    caveats: ['QA-Mock: Export ist eine Testantwort, keine Produktivdaten.'],
  };
  const SHADOW_ITEMS = {
    items: [
      { id: 'ev-1', title: 'Missile movement near Baltic corridor', summary: 'QA-Mock-Interceptor: missile transport observed.', source_name: 'Alpha Feed', source_id: 'src-a', domain: 'military', status: 'pending', fresh: true, source_in_registry: true, source_state: 'healthy', published_at: iso(-7200000), collected_at: iso(-3600000), url: 'https://example.test/shadow/1' },
      { id: 'ev-2', title: 'Harbor logistics ransomware note', summary: 'QA-Mock-Interceptor: intrusion note published.', source_name: 'Beta Feed', source_id: 'src-b', domain: 'cyber', status: 'processed', fresh: false, source_in_registry: true, source_state: 'error', source_last_error: 'timeout', published_at: iso(-10800000), collected_at: iso(-3600000) },
    ],
    meta: { total: 2, limit: 20, offset: 0, has_more: false, scope: 'buffer', sort: 'newest', generated_at: iso(-60000), authority: 'unassessed_collected_intel', data_gaps: ['QA-Mock: Quelle Beta Feed antwortet nicht'] },
  };

  const PLAN_MARKDOWN_ONE = '# SICHERHEITSPLAN\n\n## Ziel\n\nDie Ausgangslage pruefen und jeden Schritt verifizieren.\n\n- Erster Schritt\n- Zweiter Schritt\n\n```\ngo test ./...\n```\n\n<img src=x onerror="window.__planXss=1">\n\n<script>window.__planXss=2</script>\n';
  const PLAN_MARKDOWN_TWO = '# BETRIEBS-PLAN\n\n## Ziel\n\nDen QA-Harness mit zwei Plaenen pruefen.\n\n- Freigabe-Schritt\n';
  const PLAN_ONE = {
    id: 'plan-qa-001', objective: 'Sicherheitsplan fuer den QA-Harness',
    plan_markdown: PLAN_MARKDOWN_ONE, status: 'pending',
    created_at: iso(-900000), updated_at: iso(-900000),
  };
  const PLAN_TWO = {
    id: 'plan-qa-002', objective: 'Betriebsplan fuer den QA-Harness',
    plan_markdown: PLAN_MARKDOWN_TWO, status: 'pending',
    created_at: iso(-600000), updated_at: iso(-600000),
  };

  // --------------------------------------------------------------- plumbing --
  function response(payload, status, contentType) {
    const code = status || 200;
    const type = contentType || 'application/json';
    const text = typeof payload === 'string' ? payload : JSON.stringify(payload);
    return {
      ok: code >= 200 && code < 300,
      status: code,
      statusText: String(code),
      url: '',
      headers: {
        get(name) {
          const key = String(name || '').toLowerCase();
          if (key === 'content-type') return type;
          if (key === 'etag') return '"qa-etag"';
          if (key === 'content-disposition') return 'attachment; filename="qa-export"';
          return null;
        },
      },
      json: async () => JSON.parse(text),
      text: async () => text,
      blob: async () => new Blob([text], { type }),
      arrayBuffer: async () => new TextEncoder().encode(text).buffer,
      clone() { return response(payload, code, type); },
    };
  }

  const nativeFetch = window.fetch.bind(window);
  let savedLayout = JSON.parse(JSON.stringify(DASHBOARD_LAYOUT_INITIAL));
  let spaceFullNow = false;

  function spaceResponse(url) {
    QA.spaceWeatherAttempts += 1;
    const attempts = QA.spaceWeatherAttempts;
    if (scenario === 'space-unavailable') {
      // The initial uplink retries itself 4 times (0, 400, 1200 ms + first try+one);
      // failing exactly those attempts proves the visible unavailable state. The
      // operator's "OHNE BILDER ERNEUT" click then receives real data.
      if (attempts <= 4) {
        return response({ error: 'QA-Mock: NOAA/NASA Uplink nicht erreichbar (simulierter 503).' }, 503);
      }
      return response(spaceSnapshotFull('ok'));
    }
    if (scenario === 'space-partial') {
      // Only the explicit "retry failed sources" query gets the healed snapshot; the
      // ordinary refresh (including the boot refresh=1) returns the honest partial one.
      if (url.searchParams.get('retry') === 'failed') {
        return response(spaceSnapshotFull('retry'));
      }
      return response(spaceSnapshotPartial());
    }
    return response(spaceSnapshotPartial());
  }

  window.fetch = async function qaFetch(input, init) {
    const options = init || {};
    let rawUrl = '';
    let method = options.method || 'GET';
    if (typeof input === 'string') {
      rawUrl = input;
    } else if (input && typeof input === 'object') {
      rawUrl = input.url || '';
      method = options.method || input.method || 'GET';
    }
    const url = new URL(rawUrl, window.location.origin);
    const path = url.pathname;
    const call = { url: url.toString(), path, method: String(method).toUpperCase(), body: options.body ? String(options.body) : '' };
    QA.fetchCalls.push(call);

    if (path.startsWith('/browser/') || path === '/health') {
      return response({ status: 'ok' });
    }
    if (!path.startsWith('/v1/')) {
      return nativeFetch(input, init);
    }

    if (path === '/v1/auth/status') {
      return response({ mode: 'desktop', auth_required: false, authenticated: false, configured: true });
    }
    if (path === '/v1/auth/login' || path === '/v1/auth/setup' || path === '/v1/auth/logout') {
      return response({ status: 'success', csrf_token: 'qa-csrf' });
    }

    // ---- BOOTSTRAP / SHELL (keeps harness noise out of the surface verdict) ----
    if (path === '/v1/models') {
      if (params.get('qa_models') === 'empty') return response({ models: [] });
      return response({ models: [{ id: 'openai/gpt-oss-120b', name: 'GPT-OSS 120B', provider: 'openai', context_tokens: 131072 }] });
    }
    if (path === '/v1/audio/voices') return response([]);
    if (path === '/v1/audio/health') return response({ status: 'ONLINE // QA-MOCK', openai: true, sapi5: true, whisper: false });
    if (path === '/v1/audio/test') return response({ status: 'ok' });
    if (path === '/v1/chat/sessions' || path.startsWith('/v1/chat/sessions/')) return response([]);
    if (path === '/v1/chat/checklist') return response({ items: [] });
    if (path === '/v1/coder/sessions') return response([]);
    if (path === '/v1/memory') return response([]);
    if (path === '/v1/runs') return response(call.method === 'GET' ? [] : { status: 'ok' });
    if (path.startsWith('/v1/runs/')) return response({ status: 'ok' });
    if (path === '/v1/kernel/tasks/') return response({ tasks: [] });
    if (path.startsWith('/v1/kernel/tasks/')) return response({ status: 'ok' });
    if (path === '/v1/settings/personas') return response(call.method === 'GET' ? [] : { status: 'ok' });
    if (path.startsWith('/v1/settings/personas')) return response({ status: 'ok' });
    if (path === '/v1/settings/costs') return response({ today: 0.12, month: 2.34 });
    if (path === '/v1/settings') return response({ status: 'ok' });
    if (path === '/v1/personal/memories') return response(call.method === 'GET' ? [] : { status: 'ok' });
    if (path === '/v1/personal/operations') return response({ items: [] });
    if (path === '/v1/personal/status') return response({ configured: true, active: false });
    if (path === '/v1/personal/config' || path === '/v1/personal/profile') return response({ status: 'ok' });
    if (path.startsWith('/v1/personal/')) return response({ status: 'ok', items: [] });
    if (path === '/v1/sentinel/alerts') return response({ alerts: [] });
    if (path === '/v1/security/mode') return response({ mode: 'standard' });
    if (path === '/v1/security/leases') return response([]);
    if (path === '/v1/security/audit') return response({ entries: [] });
    if (path.startsWith('/v1/security/')) return response({ status: 'ok' });
    if (path === '/v1/viewport/status') return response({ status: 'ok' });
    if (path === '/v1/intelligence/evaluation') return response({ world_state: 'QA-MOCK Lagebild', local_state: 'QA-MOCK lokale Wirkung', last_updated: iso(0) });
    if (path === '/v1/harness/qa') return response({ status: 'ok' });

    // ---- SPHERE dashboard ----
    if (path === '/v1/sphere/dashboard/manifest') {
      return response(DASHBOARD_MANIFEST);
    }
    if (path === '/v1/sphere/dashboard/layout') {
      if (call.method === 'POST') {
        let body = {};
        try { body = JSON.parse(call.body || '{}'); } catch (_) { body = {}; }
        savedLayout = {
          desktop: body.desktop || savedLayout.desktop,
          cards: Array.isArray(body.cards) ? body.cards : savedLayout.cards,
          updated_at: iso(0),
        };
        return response(savedLayout);
      }
      return response(savedLayout);
    }
    if (path === '/v1/sphere/dashboard') {
      return response(DASHBOARD_SNAPSHOT);
    }
    if (path === '/v1/sphere/events') {
      return response({ latest_seq: 4, events: [{ seq: 4, kind: 'qa' }] });
    }
    if (path === '/v1/sphere/dashboard/stream') {
      return response({ status: 'stream' });
    }
    if (path.startsWith('/v1/sphere/')) {
      if (path === '/v1/sphere/documents' || path === '/v1/sphere/attachments' || path === '/v1/sphere/objects') {
        return response({ objects: [], documents: [] });
      }
      if (path === '/v1/sphere/browser/view') {
        return response({ available: false, status: 'UNAVAILABLE', host: '', url: '' });
      }
      if (path === '/v1/sphere/document' || path === '/v1/sphere/attachment') {
        return response({ status: 'error', error: 'QA-Mock: kein Objekt ausgewählt.' }, 404);
      }
      return response({ status: 'ok' });
    }

    // ---- GLOBAL WATCH ----
    if (path === '/v1/osint/feeds') {
      return response({ events: GW_EVENTS, last_refresh: new Date().toISOString() });
    }
    if (path === '/v1/osint/collectors') {
      return response({ collectors: [] });
    }
    if (path === '/v1/intelligence/events') {
      return response({ events: [] });
    }
    if (path === '/v1/intelligence/risk' || path === '/v1/intelligence/risks') {
      return response(GW_RISKS);
    }
    if (path.startsWith('/v1/intelligence/explain/')) {
      return response({ explanation: 'QA-Mock-Erklärung: Der Score folgt aus gelieferten Treibern, nicht aus Schätzung.' });
    }
    if (path === '/v1/intelligence/personal/impact') {
      return response({ brief: 'QA-Mock: Persönlicher Impact aus gelieferten Daten. Empfehlungen sind keine Fakten.' });
    }
    if (path === '/v1/intelligence/personal/sync') {
      return response({ status: 'ok' });
    }
    if (path === '/v1/intelligence/alerts') {
      return response({ alerts: [] });
    }
    if (path === '/v1/intelligence/sources') {
      return response({ sources: [] });
    }
    if (path === '/v1/intelligence/connectors') {
      return response({ connectors: [], count: 0, as_of: iso(0) });
    }
    if (path.startsWith('/v1/intelligence/')) {
      return response({ status: 'ok' });
    }
    if (path === '/v1/geoint/entities') {
      return response({
        entities: [
          { id: 'ent-qa-1', name: 'QA AIRCRAFT', type: 'aircraft', latitude: 52.5, longitude: 13.4, domain: 'military' },
        ],
      });
    }
    if (path === '/v1/geoint/relations') {
      return response({ relations: [] });
    }
    if (path === '/v1/geoint/status') {
      return response({ collectors: {}, shadow_relations: 0, shadow_sync_at: '' });
    }
    if (path === '/v1/geoint/contacts') {
      return response({ contacts: [] });
    }
    if (path.startsWith('/v1/geoint/')) {
      return response({ status: 'ok' });
    }

    // ---- SPACE dashboard ----
    if (path === '/v1/space/weather') {
      return spaceResponse(url);
    }
    if (path === '/v1/space/analysis') {
      return response({ status: 'error', error: 'QA-Mock: keine Analyse im Offline-Harness.' }, 503);
    }
    if (path.startsWith('/v1/space/')) {
      return response({ status: 'ok' });
    }

    // ---- SHADOW OSINT ----
    if (path === '/v1/shadow/status') {
      return response(SHADOW_STATUS);
    }
    if (path === '/v1/shadow/query/cache') {
      return response(SHADOW_CACHE);
    }
    if (path === '/v1/shadow/sources') {
      if (call.method === 'GET') return response(SHADOW_SOURCES);
      return response({ status: 'ok' });
    }
    if (path === '/v1/shadow/prompt') {
      return response({ system_prompt: 'QA-Mock SHADOW doctrine: evidence-bound only.' });
    }
    if (path === '/v1/shadow/query/regions') {
      const filtered = url.searchParams.get('region')
        ? [SHADOW_REGION]
        : [SHADOW_REGION];
      return response({ regions: filtered, meta: { total: 1, limit: 20, offset: 0, has_more: false, scope: 'window', sort: 'newest', generated_at: iso(0), authority: 'ai_evidence_bound_dossiers' } });
    }
    if (path === '/v1/shadow/query/links') {
      return response({ links: [SHADOW_LINK], meta: { total: 1, limit: 20, offset: 0, has_more: false, scope: 'window', sort: 'newest', generated_at: iso(0), authority: 'ai_evidence_bound_dossiers' } });
    }
    if (path === '/v1/shadow/query/items') {
      const search = String(url.searchParams.get('q') || '').toLowerCase();
      const items = search
        ? SHADOW_ITEMS.items.filter((item) => (item.title + ' ' + item.summary).toLowerCase().includes(search))
        : SHADOW_ITEMS.items;
      return response({ items, meta: Object.assign({}, SHADOW_ITEMS.meta, { total: items.length }) });
    }
    if (path === '/v1/shadow/query/reports') {
      return response({ reports: [SHADOW_REPORT_SUMMARY], meta: { total: 1, limit: 20, offset: 0, has_more: false, scope: 'history', sort: 'newest', generated_at: iso(0), authority: 'sealed_shadow_dossiers' } });
    }
    if (path === '/v1/shadow/report') {
      const id = url.searchParams.get('id');
      if (id === 'report-new') {
        return response({ report: SHADOW_REPORT, provenance: SHADOW_PROVENANCE });
      }
      return response({ error: 'QA-Mock: unbekanntes Dossier' }, 404);
    }
    if (path === '/v1/shadow/export/report') {
      const format = url.searchParams.get('format') || 'json';
      if (format === 'markdown') {
        return response('# SHADOW QA EXPORT\n\n## PROVENANCE EXPORT\n\nEvidence Provenance: ev-missing unresolved.\n', 200, 'text/markdown; charset=utf-8');
      }
      return response({ notice: 'QA-Mock report export', report: SHADOW_REPORT, provenance: SHADOW_PROVENANCE });
    }
    if (path === '/v1/shadow/export/links') {
      const format = url.searchParams.get('format') || 'json';
      if (format === 'markdown') {
        return response('# DIRECTED CONFLICT VECTORS\n\n## PROVENANCE EXPORT\n\nActor A\n', 200, 'text/markdown; charset=utf-8');
      }
      return response({ notice: 'QA-Mock links export', total: 1, links: [SHADOW_LINK] });
    }
    if (path.startsWith('/v1/shadow/')) {
      return response({ status: 'ok' });
    }

    // ---- PLAN-MODE ----
    if (path === '/v1/agent/plans') {
      // Only the PLAN scenarios expose a pending plan; otherwise the plan-review modal
      // would auto-open on boot and cover the surface under test.
      if (!String(scenario).startsWith('plan-')) {
        return response({ status: 'success', plans: [] });
      }
      return response({
        status: 'success',
        plans: [PLAN_ONE, PLAN_TWO].map((plan) => ({
          id: plan.id, objective: plan.objective, status: plan.status,
          created_at: plan.created_at, updated_at: plan.updated_at,
        })),
      });
    }
    if (path === '/v1/agent/plan') {
      const id = url.searchParams.get('id');
      const plan = id === 'plan-qa-002' ? PLAN_TWO : PLAN_ONE;
      return response({ status: 'success', plan });
    }
    if (path === '/v1/agent/plan/approve' || path === '/v1/agent/plan/reject') {
      let body = {};
      try { body = JSON.parse(call.body || '{}'); } catch (_) { body = {}; }
      const base = body.id === 'plan-qa-002' ? PLAN_TWO : PLAN_ONE;
      const updated = Object.assign({}, base, {
        status: path.endsWith('/approve') ? 'approved' : 'rejected',
        reviewed_at: iso(0),
      });
      if (path.endsWith('/reject')) updated.rejection_reason = String(body.reason || '');
      return response({ status: 'success', plan: updated });
    }
    if (path.startsWith('/v1/agent/')) {
      return response({ status: 'ok' });
    }

    return response({ status: 'ok' });
  };

  // EventSource mock: proves the SSE wiring deterministically (no real stream).
  class QAEventSource {
    constructor(url) {
      this.url = String(url);
      this.readyState = 0;
      this.listeners = {};
      this.onopen = null;
      this.onerror = null;
      this.onmessage = null;
      QA.eventSources.push(this.url);
      const self = this;
      window.setTimeout(function () {
        if (self.readyState === 2) return;
        self.readyState = 1;
        try { if (self.onopen) self.onopen({ type: 'open' }); } catch (error) { QA.errors.push('EventSource open: ' + error.message); }
        self.emit('open', {});
        if (self.url.indexOf('/v1/sphere/dashboard/stream') >= 0) {
          self.emit('ready', { latest_seq: 3 });
          window.setTimeout(function () { self.emit('kernel', { seq: 4, kind: 'qa-kernel-event' }); }, 200);
        }
      }, 150);
    }
    addEventListener(type, listener) {
      (this.listeners[type] = this.listeners[type] || []).push(listener);
    }
    removeEventListener(type, listener) {
      const list = this.listeners[type] || [];
      const index = list.indexOf(listener);
      if (index >= 0) list.splice(index, 1);
    }
    emit(type, payload) {
      const event = { type, data: JSON.stringify(payload), lastEventId: '', origin: window.location.origin };
      (this.listeners[type] || []).forEach(function (listener) {
        try { listener(event); } catch (error) { QA.errors.push('EventSource ' + type + ' listener: ' + error.message); }
      });
      if (type === 'message' && typeof this.onmessage === 'function') this.onmessage(event);
    }
    close() { this.readyState = 2; }
  }
  window.EventSource = QAEventSource;

  // Download mock: record a download instead of writing into the harness machine.
  const nativeAnchorClick = HTMLAnchorElement.prototype.click;
  HTMLAnchorElement.prototype.click = function qaAnchorClick() {
    if (this.hasAttribute('download') || String(this.href || '').startsWith('blob:')) {
      QA.downloads.push({ filename: this.getAttribute('download') || '', href: String(this.href || '') });
      return;
    }
    return nativeAnchorClick.call(this);
  };
})();

