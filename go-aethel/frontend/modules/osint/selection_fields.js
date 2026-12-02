// STATUS: DIAMANT VGT SUPREME
// VGT AETHEL - Global Watch selection/detail field rendering.
// Extracted from selection_and_chat.js so that module stays under the repository 500-line rule.
// Every field the API actually delivered is rendered; missing values are marked, never guessed.

import { epistemicLayer } from './hazards.js';
import { formatPercent } from './confidence.js';

// Field catalogue for the selection/detail panel. Known keys keep their German label; any
// other primitive field the API ships is still rendered (catch-all below) so no data the
// backend delivered is silently dropped.
const GW_SELECTION_FIELD_LABELS = [
    ['status', 'STATUS'],
    ['assessment_status', 'ASSESSMENT'],
    ['confidence', 'CONFIDENCE'],
    ['freshness', 'FRESHNESS'],
    ['location_precision', 'LOKALISIERUNG'],
    ['provenance', 'PROVENANCE'],
    ['domain', 'DOMAIN'],
    ['source', 'QUELLE'],
    ['id', 'ID'],
    ['track_id', 'TRACK-ID'],
    ['altitude', 'HÖHE'],
    ['timestamp', 'ZEITSTEMPEL'],
    ['observed_at', 'BEOBACHTET'],
];
const GW_SELECTION_CONSUMED_KEYS = new Set([
    'title', 'summary', 'raw_text', 'lat', 'latitude', 'lon', 'longitude', 'url', 'source_url',
    'stream', 'evidence_ids', 'layer', 'type', 'epistemic_layer',
    ...GW_SELECTION_FIELD_LABELS.map(([key]) => key),
]);

function gwSelectionFieldValue(key, raw) {
    if (raw === null || raw === undefined || raw === '') return 'NICHT VERFÜGBAR';
    if (key === 'confidence') return formatPercent(raw);
    if (key === 'freshness') {
        const numeric = Number(raw);
        if (!Number.isFinite(numeric) || numeric <= 0) return 'NICHT VERFÜGBAR';
        return `${Math.round(numeric * 100)} %`;
    }
    if (key === 'altitude' || key === 'latitude' || key === 'longitude') {
        const numeric = Number(raw);
        return Number.isFinite(numeric) ? String(Math.round(numeric * 10000) / 10000) : String(raw);
    }
    if (Array.isArray(raw)) return raw.length ? raw.join(', ') : 'NICHT VERFÜGBAR';
    if (typeof raw === 'object') return JSON.stringify(raw);
    return String(raw);
}

/** Render every field an event actually carries; nothing is truncated, nothing invented. */
export function appendGwSelectionFields(container, ev) {
    const box = document.createElement('dl');
    box.className = 'gw-selection-fields';
    const push = (label, value) => {
        const dt = document.createElement('dt');
        dt.textContent = label;
        const dd = document.createElement('dd');
        dd.textContent = value;
        box.append(dt, dd);
    };
    const layer = epistemicLayer(ev);
    push('VERTRAUENSSTUFE', String(layer || 'raw').toUpperCase());
    GW_SELECTION_FIELD_LABELS.forEach(([key, label]) => {
        if (key === 'timestamp' && ev.timestamp === undefined) return;
        if (key === 'observed_at' && ev.observed_at === undefined) return;
        if (key === 'confidence' && ev.confidence === undefined) {
            push(label, 'NICHT BEWERTET');
            return;
        }
        if (ev[key] === undefined && key !== 'confidence') return;
        push(label, gwSelectionFieldValue(key, ev[key]));
    });
    Object.keys(ev).sort().forEach((key) => {
        if (GW_SELECTION_CONSUMED_KEYS.has(key) || key.startsWith('_')) return;
        const value = ev[key];
        if (value === null || value === undefined || typeof value === 'object') return;
        push(key.toUpperCase().replace(/[^A-Z0-9_]/g, '_'), String(value));
    });
    container.appendChild(box);
}
