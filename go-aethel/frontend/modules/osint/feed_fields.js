// Split from frontend/modules/osint/feed_and_risks.js (mechanical move; behaviour unchanged).
// Complete per-event field rows and the expand/collapse detail control.
import { formatPercent } from './confidence.js';
import { formatArticleDateTime, epistemicLayer } from './hazards.js';
import { t } from '../i18n.js';

/**
 * Expand/collapse a card's full detail block. Nothing is truncated away: the collapsed
 * state hides the block until the operator asks for it, and every API field that is
 * present is rendered inside it. `label` is the visible action ("MEHR ANZEIGEN").
 */
export function wireGwDetailToggle(card, detailsEl, label) {
    const collapsedLabel = label || t('gw.showMore');
    const toggle = document.createElement('button');
    toggle.type = 'button';
    toggle.className = 'gw-event-toggle';
    toggle.textContent = collapsedLabel;
    toggle.setAttribute('aria-expanded', 'false');
    if (detailsEl.id) toggle.setAttribute('aria-controls', detailsEl.id);
    const sync = (open) => {
        detailsEl.style.display = open ? 'block' : 'none';
        toggle.setAttribute('aria-expanded', open ? 'true' : 'false');
        const lessText = t('gw.showLess');
        toggle.textContent = open ? ((lessText && lessText !== 'gw.showLess') ? lessText : 'WENIGER ANZEIGEN') : collapsedLabel;
    };
    sync(false);
    toggle.addEventListener('click', (event) => {
        event.preventDefault();
        event.stopPropagation();
        sync(detailsEl.style.display === 'none');
    });
    card.appendChild(toggle);
    return toggle;
}

/** Deterministic display rows for the fields an OSINT/intelligence event actually carries. */
export function gwEventFieldRows(ev) {
    const rows = [];
    const add = (label, value) => {
        if (value === null || value === undefined || value === '') return;
        rows.push([label, String(value)]);
    };
    add('STATUS', ev.status);
    add('VERTRAUENSSTUFE', epistemicLayer(ev).toUpperCase());
    add('DOMAIN', ev.domain);
    add('QUELLE', ev.source);
    add('PROVENANCE', ev.provenance);
    add('ID', ev.id || ev.ID);
    const confidence = typeof ev.confidence === 'number' ? formatPercent(ev.confidence) : formatPercent(null);
    add('CONFIDENCE', confidence);
    const lat = Number(ev.lat != null ? ev.lat : ev.latitude);
    const lon = Number(ev.lon != null ? ev.lon : ev.longitude);
    add('KOORDINATEN', Number.isFinite(lat) && Number.isFinite(lon) ? `${lat.toFixed(4)}°, ${lon.toFixed(4)}°` : 'NICHT VERFÜGBAR');
    const timestamp = ev.timestamp || ev.observed_at || ev.time;
    if (timestamp) {
        const dt = formatArticleDateTime(timestamp);
        add('ZEIT', `${dt.date} ${dt.time}`.trim());
    }
    add('EVIDENZ-IDS', Array.isArray(ev.evidence_ids) ? ev.evidence_ids.join(', ') : '');
    add('TRACK', ev.track_id);
    return rows;
}

export function appendGwEventFields(container, ev) {
    const rows = gwEventFieldRows(ev);
    if (!rows.length) return;
    const box = document.createElement('dl');
    box.className = 'gw-event-fields';
    rows.forEach(([label, value]) => {
        const dt = document.createElement('dt');
        dt.textContent = label;
        const dd = document.createElement('dd');
        dd.textContent = value;
        box.append(dt, dd);
    });
    container.appendChild(box);
}
