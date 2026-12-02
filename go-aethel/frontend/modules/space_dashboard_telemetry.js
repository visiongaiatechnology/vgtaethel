// STATUS: DIAMANT VGT SUPREME
// Space Dashboard — telemetry panels. Every number is guarded by the backend's
// per-field availability map; missing data is rendered as KEINE DATEN / UPLINK N/A.
import { state } from './state.js';
import { t } from './i18n.js';
import {
    el, panel, barFill, splitBar, scaleSegments,
    fieldInfo, metricText, unavailableText, sourceState, fieldStateLabel,
    NO_DATA, UPLINK_NA, SPACE_STATE
} from './space_dashboard_shared.js';

export const SDO_CHANNELS = Object.freeze([
    { id: '193', label: '193 Å', title: 'Koronale Löcher', color: '#c99534' },
    { id: '171', label: '171 Å', title: 'Ruhige Korona', color: '#e8c347' },
    { id: '304', label: '304 Å', title: 'Chromosphäre', color: '#f26e3f' },
    { id: '131', label: '131 Å', title: 'Flares', color: '#3fa8f2' },
    { id: 'HMI', label: 'HMI', title: 'Magnetogramm', color: '#d66b22' }
]);

export const SOURCE_ORDER = Object.freeze([
    'noaa_kp', 'gfz_kp', 'noaa_plasma', 'noaa_mag', 'noaa_xray', 'noaa_proton',
    'noaa_ssn', 'noaa_dst', 'noaa_ovation', 'ru_space_weather', 'cn_space_weather'
]);

export const spaceImageState = { lastImageLoadedAt: 0 };

let activeSdoChannel = '193';
let activeAuroraHemi = 'north';
const sdoFetchGeneration = Object.create(null);

export function activeSdoChannelId() {
    return activeSdoChannel;
}

export function sdoProxyURL(channel, forceFresh) {
    const ch = encodeURIComponent(channel);
    if (forceFresh || sdoFetchGeneration[channel] == null) {
        sdoFetchGeneration[channel] = Date.now();
    }
    let url = `${state.API_BASE}/v1/space/sdo_image?channel=${ch}&g=${sdoFetchGeneration[channel]}`;
    if (forceFresh) url += '&refresh=1';
    return url;
}

export function refreshImageGenerations() {
    for (const channel of SDO_CHANNELS) sdoFetchGeneration[channel.id] = Date.now();
    sdoFetchGeneration.aurora_n = Date.now();
    sdoFetchGeneration.aurora_s = Date.now();
}

function sourceLabel(data, sourceId) {
    const status = data?.sources?.[sourceId];
    return status?.label || sourceId || '—';
}

function provenance(data, info, fallbackSource = '') {
    const note = el('div', 'space-panel-note space-provenance');
    const sourceId = info?.source || fallbackSource;
    if (!sourceId) {
        note.textContent = info?.detail || 'keine verifizierte Quelle';
        return note;
    }
    const status = data?.sources?.[sourceId];
    const bits = [`Quelle: ${sourceLabel(data, sourceId)}`];
    if (info?.updatedAt) bits.push(`Stand ${info.updatedAt}`);
    const latency = status?.latency_ms;
    if (latency != null) bits.push(`${latency} ms`);
    if (info?.derived) bits.push('abgeleitet');
    if (info?.stale) bits.push('STALE');
    note.textContent = bits.join(' · ');
    if (!info?.available) {
        note.classList.add('is-unavailable');
        if (info?.detail) note.textContent += ` · ${info.detail}`;
    }
    return note;
}

function valueRow(label, info, opts = {}) {
    const row = el('div', 'space-wm-row');
    const top = el('div', 'space-wm-top');
    top.append(el('span', 'space-metric-label', label), el('strong', '', metricText(info, opts)));
    if (!info.available) top.lastChild.classList.add('space-value-missing');
    row.appendChild(top);
    const stateName = info.available ? '' : info.state;
    if (stateName) row.appendChild(el('div', 'space-metric-state', fieldStateLabel(stateName)));
    if (info.stale) row.appendChild(el('span', 'space-stale-chip', 'STALE'));
    return row;
}

export function buildImager(data, forceImages) {
    const card = el('section', 'space-imager space-panel accent-sun');
    const frame = el('div', 'space-imager-frame');

    const badges = el('div', 'space-imager-badges');
    badges.append(el('span', 'space-chip sun', 'SDO AIA'));
    const channel = SDO_CHANNELS.find(entry => entry.id === activeSdoChannel) || SDO_CHANNELS[0];
    const wavelength = el('span', 'space-chip', channel.label);
    wavelength.id = 'space-wavelength-label';
    badges.appendChild(wavelength);

    const ssnInfo = fieldInfo(data, 'sunspot_count');
    const sunspot = el('div', 'space-imager-sunspot');
    sunspot.append(
        el('div', 'space-metric-label', 'Sonnenflecken (SSN)'),
        el('div', 'space-imager-ssn', metricText(ssnInfo, { decimals: 0 }))
    );

    const img = el('img');
    img.id = 'space-sun-image';
    img.alt = 'NASA SDO';
    img.decoding = 'async';

    const loader = el('div', 'space-img-loader');
    loader.id = 'space-img-loader';
    loader.appendChild(el('div', 'space-spinner'));

    const errorEl = el('div', 'space-img-error');
    errorEl.id = 'space-img-error';
    errorEl.hidden = true;
    errorEl.append(
        el('strong', '', 'BILD NICHT VERFÜGBAR'),
        el('span', '', 'SDO-Proxy konnte das NASA-Bild nicht laden. Es wird kein Ersatzbild erzeugt.')
    );
    const errRetry = el('button', 'space-btn compact', 'ERNEUT LADEN');
    errRetry.type = 'button';
    errRetry.addEventListener('click', () => {
        sdoFetchGeneration[activeSdoChannel] = Date.now();
        bindSdoImage(img, loader, errorEl, activeSdoChannel, true);
    });
    errorEl.appendChild(errRetry);

    frame.append(badges, sunspot, img, loader, errorEl, el('div', 'space-scanline'));

    const controls = el('div', 'space-channel-controls');
    controls.setAttribute('role', 'toolbar');
    for (const entry of SDO_CHANNELS) {
        const button = el('button', 'space-channel-btn' + (entry.id === activeSdoChannel ? ' is-active' : ''));
        button.type = 'button';
        button.style.setProperty('--ch-color', entry.color);
        button.title = `${entry.label} · ${entry.title}`;
        button.dataset.channel = entry.id;
        if (entry.id === 'HMI') {
            button.textContent = 'M';
            button.classList.add('is-hmi');
        }
        button.addEventListener('click', () => {
            activeSdoChannel = entry.id;
            controls.querySelectorAll('.space-channel-btn').forEach(candidate => {
                candidate.classList.toggle('is-active', candidate.dataset.channel === activeSdoChannel);
            });
            const label = document.getElementById('space-wavelength-label');
            if (label) label.textContent = entry.label;
            bindSdoImage(img, loader, errorEl, activeSdoChannel, false);
        });
        controls.appendChild(button);
    }

    const caption = el('div', 'space-imager-caption', 'Bildstand: —');
    caption.id = 'space-image-age';
    card.append(frame, controls, caption, provenance(data, ssnInfo, 'noaa_ssn'));
    bindSdoImage(img, loader, errorEl, activeSdoChannel, forceImages);
    return card;
}

function bindSdoImage(img, loader, errorEl, channel, forceFresh = false) {
    const url = sdoProxyURL(channel, forceFresh);
    if (img.dataset.sdoUrl === url && img.classList.contains('is-ready')) {
        loader.hidden = true;
        errorEl.hidden = true;
        return;
    }
    loader.hidden = false;
    errorEl.hidden = true;
    img.classList.remove('is-ready');
    img.dataset.sdoUrl = url;
    img.src = url;
    img.onload = () => {
        loader.hidden = true;
        errorEl.hidden = true;
        img.classList.add('is-ready');
        spaceImageState.lastImageLoadedAt = Date.now();
    };
    img.onerror = () => {
        loader.hidden = true;
        errorEl.hidden = false;
        img.classList.remove('is-ready');
    };
}

export function buildAuroraMap(data, forceImages) {
    const card = el('section', 'space-aurora-map space-panel accent-green');
    const head = el('header', 'space-panel-head row');
    head.appendChild(el('span', '', 'POLARLICHTOVAL · OVATION'));
    const toggles = el('div', 'space-aurora-toggle');
    const btnNorth = el('button', 'space-mini-btn' + (activeAuroraHemi === 'north' ? ' is-active' : ''), 'NORD');
    const btnSouth = el('button', 'space-mini-btn' + (activeAuroraHemi === 'south' ? ' is-active' : ''), 'SÜD');
    btnNorth.type = 'button';
    btnSouth.type = 'button';
    toggles.append(btnNorth, btnSouth);
    head.appendChild(toggles);

    const frame = el('div', 'space-aurora-frame');
    const img = el('img');
    img.id = 'space-aurora-img';
    img.alt = 'Aurora OVATION map';
    const loader = el('div', 'space-img-loader');
    loader.appendChild(el('div', 'space-spinner'));
    frame.append(img, loader);

    const northInfo = fieldInfo(data, 'aurora_north_power_gw');
    const southInfo = fieldInfo(data, 'aurora_south_power_gw');
    const hemisphericInfo = fieldInfo(data, 'aurora_hemispheric_power_gw');
    const activityInfo = fieldInfo(data, 'aurora_activity_level');
    const minLatInfo = fieldInfo(data, 'aurora_min_lat');

    const powerValue = () => {
        const info = activeAuroraHemi === 'south' ? southInfo : northInfo;
        return metricText(info, { decimals: 1, unit: 'GW' });
    };
    const foot = el('div', 'space-aurora-foot');
    const left = el('div');
    left.append(el('div', 'space-metric-label', 'Hemispheric Power'), el('div', 'space-imager-ssn', powerValue()));
    const right = el('div');
    right.append(
        el('div', 'space-metric-label', 'Sichtbarkeit (Kp-abgeleitet)'),
        el('div', 'space-aurora-vis', metricText(activityInfo))
    );
    foot.append(left, right);

    const meta = el('div', 'space-panel-note');
    const metaBits = [
        `Min-Breite: ${minLatInfo.available ? minLatInfo.value : NO_DATA}`,
        `Hemispheric Ø: ${metricText(hemisphericInfo, { decimals: 1 })}`
    ];
    meta.textContent = metaBits.join(' · ');

    const loadAurora = force => {
        const channel = activeAuroraHemi === 'north' ? 'aurora_n' : 'aurora_s';
        loader.hidden = false;
        img.classList.remove('is-ready');
        img.src = sdoProxyURL(channel, force);
        img.onload = () => {
            loader.hidden = true;
            img.classList.add('is-ready');
        };
        img.onerror = () => { loader.hidden = true; };
        left.lastChild.textContent = powerValue();
    };

    btnNorth.addEventListener('click', () => {
        activeAuroraHemi = 'north';
        btnNorth.classList.add('is-active');
        btnSouth.classList.remove('is-active');
        loadAurora(false);
    });
    btnSouth.addEventListener('click', () => {
        activeAuroraHemi = 'south';
        btnSouth.classList.add('is-active');
        btnNorth.classList.remove('is-active');
        loadAurora(false);
    });

    card.append(head, frame, foot, meta, provenance(data, northInfo, 'noaa_ovation'));
    loadAurora(forceImages);
    return card;
}

export function buildScales(data) {
    const rows = [
        { name: 'Radio Blackouts (R)', key: 'r_scale', tone: 'r', prefix: 'R', source: 'noaa_xray' },
        { name: 'Solar Radiation (S)', key: 's_scale', tone: 's', prefix: 'S', source: 'noaa_proton' },
        { name: 'Geomagnetic Storms (G)', key: 'g_scale', tone: 'g', prefix: 'G', source: 'noaa_kp' }
    ].map(entry => {
        const info = fieldInfo(data, entry.key);
        const block = el('div', 'space-scale-row');
        const top = el('div', 'space-scale-top');
        const label = info.available ? `${entry.prefix}${Number(info.value)} / ${entry.prefix}5` : NO_DATA;
        top.append(el('span', '', entry.name), el('strong', `tone-${entry.tone}`, label));
        block.append(top, scaleSegments(info.available ? info.value : 0, 5, entry.tone));
        if (!info.available) block.appendChild(el('div', 'space-metric-state', fieldStateLabel(info.state)));
        return block;
    });
    const note = el('div', 'space-panel-note', 'R/S/G sind NOAA-Schwellenwerte, abgeleitet aus gemessenem Fluss bzw. Kp — keine Prognose.');
    return panel('NOAA SPACE WEATHER SCALES · R / S / G', 'orange', [...rows, note]);
}

export function buildWindMag(data) {
    const speedInfo = fieldInfo(data, 'solar_wind_speed_km_s');
    const densityInfo = fieldInfo(data, 'solar_wind_density_p_cm3');
    const btInfo = fieldInfo(data, 'bt_total_nt');
    const bzInfo = fieldInfo(data, 'bz_vector_nt');

    const bzBar = bzInfo.available
        ? splitBar(Number(bzInfo.value), 25, 25)
        : el('div', 'space-metric-state', fieldStateLabel(bzInfo.state));

    const nodes = [
        valueRow('Bt (Total)', btInfo, { decimals: 1, unit: 'nT' }),
        valueRow('Bz (Süd/Nord)', bzInfo, { decimals: 1, unit: 'nT' }),
        bzBar,
        valueRow('Wind Geschw.', speedInfo, { decimals: 0, unit: 'km/s' }),
        valueRow('Dichte', densityInfo, { decimals: 2, unit: 'p/cm³' }),
        provenance(data, speedInfo, 'noaa_plasma')
    ];
    return panel('INTERPLANETARE DATEN · IMF / WIND', 'purple', nodes);
}

export function buildKpCard(data) {
    const info = fieldInfo(data, 'kp_index');
    const gInfo = fieldInfo(data, 'g_scale');
    const statusInfo = fieldInfo(data, 'kp_status');
    const ready = info.available;
    const kp = ready ? Number(info.value) : null;

    const body = el('div', 'space-kp-body');
    const hero = el('div', 'space-kp-hero-row');
    hero.append(
        el('div', 'space-kp-hero', ready ? kp.toFixed(1) : NO_DATA),
        el('div', 'space-kp-meta', ready ? `/ 9.0\nG${gInfo.available ? Number(gInfo.value) : '?'}` : fieldStateLabel(info.state))
    );
    const status = el('div', 'space-status-pill', ready ? String(statusInfo.available ? statusInfo.value : NO_DATA) : fieldStateLabel(info.state));
    if (!ready) status.classList.add('is-unavailable');
    const g = gInfo.available ? Number(gInfo.value) : 0;
    const bar = ready
        ? barFill((kp / 9) * 100, g >= 5 ? 'fill-red' : g >= 1 ? 'fill-orange' : 'fill-green')
        : el('div', 'space-metric-state', UPLINK_NA);
    const source = el('div', 'space-metric-label', info.source ? `Quelle: ${sourceLabel(data, info.source)}` : '');
    body.append(hero, status, bar, source, provenance(data, info));
    return panel('Kp INDEX', 'cyan', [body], 'space-border-sun');
}

export function buildDstCard(data) {
    const info = fieldInfo(data, 'dst_index_nt');
    const statusInfo = fieldInfo(data, 'dst_status');
    const ready = info.available;
    const body = el('div');
    const row = el('div', 'space-dst-row');
    row.append(
        el('div', 'space-dst-value', metricText(info, { decimals: 0 })),
        el('span', 'space-metric-label', ready ? 'nT · 0 = normal' : fieldStateLabel(info.state))
    );
    const status = el('div', 'space-status-pill', ready ? metricText(statusInfo) : fieldStateLabel(info.state));
    if (!ready) status.classList.add('is-unavailable');
    body.append(
        status,
        row,
        info.available ? splitBar(Number(info.value), 300, 50) : el('div', 'space-metric-state', UPLINK_NA),
        provenance(data, info, 'noaa_dst')
    );
    return panel('Dst INDEX (Kyoto)', 'purple', [body], 'space-border-purple');
}

export function buildFlareHistory(data) {
    const maxInfo = fieldInfo(data, 'flare_max_72h');
    const lastClassInfo = fieldInfo(data, 'flare_last_class');
    const lastTimeInfo = fieldInfo(data, 'flare_last_time');
    const nowInfo = fieldInfo(data, 'solar_xray_flux_class');
    const protonInfo = fieldInfo(data, 'proton_flux_10mev');
    const flaresInfo = fieldInfo(data, 'recent_flares');

    const body = el('div', 'space-flare-grid');
    const maxBox = el('div');
    maxBox.append(
        el('div', 'space-metric-label', 'Maximal 72h'),
        el('div', 'space-flare-big', metricText(maxInfo))
    );
    const lastBox = el('div', 'space-flare-last');
    lastBox.append(
        el('div', 'space-metric-label', 'Letzter Peak'),
        el('div', 'space-flare-big', metricText(lastClassInfo)),
        el('div', 'space-metric-label', metricText(lastTimeInfo))
    );
    body.append(maxBox, lastBox);

    const now = el('div', 'space-panel-note',
        `Jetzt: ${metricText(nowInfo)} · Proton ≥10 MeV: ${metricText(protonInfo, { decimals: 2, unit: 'pfu' })}`);

    const list = el('div', 'space-flare-list');
    if (!flaresInfo.available) {
        list.appendChild(el('div', 'space-flare-row space-value-missing', `Flare-Verlauf: ${fieldStateLabel(flaresInfo.state)}`));
    } else if (!Array.isArray(flaresInfo.value) || flaresInfo.value.length === 0) {
        list.appendChild(el('div', 'space-flare-row', 'Keine C+-Peaks im 3-Tage-Fenster (gemessene GOES-Serie).'));
    } else {
        for (const flare of flaresInfo.value.slice(0, 6)) {
            list.appendChild(el('div', 'space-flare-row', String(flare)));
        }
    }

    return panel('FLARE AKTIVITÄT (GOES)', 'orange', [body, now, list, provenance(data, nowInfo, 'noaa_xray')], 'space-border-red');
}

export function buildForecast(data) {
    const grid = el('div', 'space-forecast-grid');
    const probabilityFields = [
        { label: 'M-Class Flare', key: 'prob_m_class' },
        { label: 'X-Class Flare', key: 'prob_x_class' },
        { label: 'Proton Event', key: 'prob_proton' }
    ];
    for (const entry of probabilityFields) {
        const info = fieldInfo(data, entry.key);
        const box = el('div', 'space-forecast-box');
        box.append(
            el('div', 'space-metric-label', entry.label),
            el('div', 'space-forecast-pct', info.available ? `${Math.round(Number(info.value))}%` : NO_DATA),
            info.available ? barFill(Number(info.value), 'fill-purple') : el('div', 'space-metric-state', 'KEINE PROGNOSEQUELLE')
        );
        grid.appendChild(box);
    }

    const outlookInfo = fieldInfo(data, 'geo_forecast');
    const geo = el('div', 'space-geo-forecast');
    geo.append(
        el('span', '', 'Geomagnetischer Ausblick (aus Kp abgeleitet)'),
        el('strong', 'space-geo-pill', metricText(outlookInfo))
    );
    const note = el('div', 'space-panel-note',
        'Wahrscheinlichkeiten: keine Prognosequelle im Snapshot konfiguriert. Es werden bewusst keine Prozentwerte geschätzt. Der Ausblick ist eine Klassifikation des aktuellen Kp, keine Vorhersage.');
    return panel('PROGNOSE & WAHRSCHEINLICHKEIT', 'green', [grid, geo, note]);
}

function sourceStateChip(state) {
    const chip = el('span', `space-source-state is-${state}`);
    chip.textContent = fieldStateLabel(state).toUpperCase();
    return chip;
}

export function buildSourceHealth(data) {
    const sources = data?.sources && typeof data.sources === 'object' ? data.sources : {};
    const ordered = Object.keys(sources).sort((a, b) => {
        const left = SOURCE_ORDER.indexOf(a);
        const right = SOURCE_ORDER.indexOf(b);
        return (left === -1 ? 99 : left) - (right === -1 ? 99 : right);
    });

    const list = el('div', 'space-source-list');
    for (const id of ordered) {
        const status = sources[id] || {};
        const state = typeof status.state === 'string' ? status.state : SPACE_STATE.UNKNOWN;
        const row = el('div', `space-source-row is-${state === SPACE_STATE.OK ? 'ok' : state === SPACE_STATE.NOT_CONFIGURED ? 'nokonf' : 'fail'}`);
        row.dataset.sourceId = id;

        const head = el('div', 'space-source-head');
        const title = el('div', 'space-source-title');
        title.append(
            el('strong', '', status.label || id),
            el('span', 'space-source-provider', status.provider || '—')
        );
        head.append(title, sourceStateChip(state), el('span', 'space-source-role', (status.role || '').toUpperCase()));
        row.appendChild(head);

        const meta = el('div', 'space-source-meta');
        const bits = [];
        if (status.updated_at) bits.push(`Daten: ${status.updated_at}`);
        if (status.fetched_at) bits.push(`Abruf: ${status.fetched_at}`);
        if (status.latency_ms != null) bits.push(`${status.latency_ms} ms`);
        if (status.http_status) bits.push(`HTTP ${status.http_status}`);
        if (status.bytes) bits.push(`${status.bytes} B`);
        if (status.using_cached) bits.push('CACHE');
        if (status.stale) bits.push('STALE');
        meta.textContent = bits.join(' · ') || 'keine Abrufdaten';
        row.appendChild(meta);

        if (status.detail) {
            row.appendChild(el('div', 'space-source-detail', status.detail));
        }
        if (state === SPACE_STATE.NOT_CONFIGURED && status.configured === false) {
            row.appendChild(el('div', 'space-source-hint', 'Adapter deaktiviert: URL per Umgebungsvariable setzen (HTTPS).'));
        }
        list.appendChild(row);
    }

    const counts = Object.values(sources);
    const ok = counts.filter(status => status?.state === SPACE_STATE.OK).length;
    const summary = el('div', 'space-source-summary');
    summary.id = 'space-source-summary';
    summary.textContent = t('space.onlineCount', { ok, total: counts.length });
    return panel(t('space.sourceHealth'), 'cyan', [summary, list], 'space-source-panel');
}
