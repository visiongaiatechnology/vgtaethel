// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/travel_risk.js
// Purpose: Global Watch correlation for a Sphere trip (SPH-154).
//
// Extracted from travel.js to keep that module under the 500-line rule. The section is
// always rendered, because this is where the operator asks Global Watch to check the trip —
// before this module existed the risk section only rendered when a risk was already stored
// and nothing in the product ever wrote one.
//
// Only facts that exist are sent: the trip's own destination as region, real OSINT event
// titles as signal. No confidence, no potential impact, no severity. After a successful
// write the caller re-reads the trip from the store, so cards are persisted data.
//
// Geographic correlation: when the trip and the event both expose coordinates, the match is
// decided by great-circle distance within the explicit GEO_MATCH_RADIUS_KM radius, and the
// stored signal keeps the measured distance. When the trip has no coordinates the module
// states "KEINE GEO-KORRELATION" and falls back to the existing region-name text match — it
// never presents a region-name hit as a geographic one.

import { state } from '../../state.js';
import {
    DEFAULT_FEED_WINDOW_HOURS,
    GEO_MATCH_RADIUS_KM,
    GEO_STATE,
    MAX_FEED_WINDOW_HOURS,
    formatDistanceKm,
    geoCorrelation,
    readEventCoordinates,
    readTripCoordinates
} from './travel_geo.js';

const MAX_CORRELATED_EVENTS = 3;

// Trip dates are stored as date-only strings and are read as UTC midnight: the day does not
// shift with the operator's local clock. Anything else is "unknown" — the correlation must
// not guess a travel period.
function parseDateOnly(value) {
    const text = String(value || '').trim();
    if (!/^\d{4}-\d{2}-\d{2}$/.test(text)) return null;
    const parsed = new Date(`${text}T00:00:00Z`);
    return Number.isNaN(parsed.getTime()) ? null : parsed;
}

/**
 * The feed window is the trip's own travel period when the booking has dates: a past trip is
 * checked from its start to now, an ongoing trip from its start to now, capped at the feed
 * endpoint's 720 h limit (MAX_FEED_WINDOW_HOURS, same value as travel.MaxFeedWindowHours).
 * Without dates the fixed 72 h window is used and labelled as such. A trip that starts in
 * the future has no event inside its period yet — the caller says so instead of inventing a
 * correlation from the last 72 hours.
 */
export function tripFeedWindow(trip) {
    const start = parseDateOnly(trip && trip.start_date);
    const end = parseDateOnly(trip && trip.end_date);
    const now = Date.now();
    if (start && start.getTime() > now) {
        return { future: true, label: 'REISEZEITRAUM' };
    }
    let from = start;
    if (!from && end) {
        from = new Date(end.getTime() - DEFAULT_FEED_WINDOW_HOURS * 3600 * 1000);
    }
    if (!from) {
        return { hours: DEFAULT_FEED_WINDOW_HOURS, label: '72H-FENSTER' };
    }
    const anchor = end && end.getTime() < now ? end.getTime() : now;
    let hours = Math.ceil((anchor - from.getTime()) / (3600 * 1000));
    if (!Number.isFinite(hours) || hours < 1) hours = 1;
    if (hours > MAX_FEED_WINDOW_HOURS) hours = MAX_FEED_WINDOW_HOURS;
    return { hours, label: 'REISEZEITRAUM' };
}

function riskCard(risk) {
    const card = document.createElement('article');
    card.className = 'glass-card';
    card.style.cssText = 'background:linear-gradient(135deg, rgba(255,0,79,0.12), rgba(0,0,0,0.5)); border:1px solid rgba(255,0,79,0.4); border-radius:8px; padding:12px; display:flex; flex-direction:column; gap:6px;';

    const cardTop = document.createElement('div');
    cardTop.style.cssText = 'display:flex; justify-content:space-between; align-items:center;';

    const title = document.createElement('strong');
    title.style.cssText = 'font-size:11px; color:#fff;';
    title.textContent = `${risk.region}: ${risk.signal}`;

    const conf = document.createElement('span');
    conf.style.cssText = 'font-size:8px; background:rgba(255,0,79,0.2); color:var(--vgt-red); padding:1px 4px; border-radius:3px; border:1px solid var(--vgt-red);';
    // No invented fallback. An unassessed risk says UNBEWERTET; it must never display
    // "HIGH" just because the field is empty.
    const confidence = typeof risk.confidence === 'string' && risk.confidence.trim() && risk.confidence !== 'UNASSESSED'
        ? risk.confidence
        : 'UNBEWERTET';
    conf.textContent = `CONFIDENCE: ${confidence}`;
    cardTop.append(title, conf);

    const desc = document.createElement('p');
    desc.style.cssText = 'margin:0; font-size:10px; color:rgba(255,255,255,0.8); line-height:1.4;';
    const impactText = risk.potential_impact
        ? `Mögliche Auswirkungen: ${risk.potential_impact}`
        : 'Keine Auswirkungsbewertung vorhanden.';
    const datesText = risk.affected_dates ? ` (Betroffener Zeitraum: ${risk.affected_dates})` : '';
    desc.textContent = impactText + datesText;

    const btnRow = document.createElement('div');
    btnRow.style.cssText = 'display:flex; gap:6px; margin-top:4px;';

    const btnGW = document.createElement('button');
    btnGW.type = 'button';
    btnGW.className = 'cyber-button';
    btnGW.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
    btnGW.textContent = 'IN GLOBAL WATCH ÖFFNEN';
    btnGW.addEventListener('click', () => {
        document.getElementById('nav-btn-osint')?.click();
    });

    const btnIgnore = document.createElement('button');
    btnIgnore.type = 'button';
    btnIgnore.className = 'cyber-button';
    btnIgnore.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(255,255,255,0.05); border:1px solid rgba(255,255,255,0.2); color:#fff; cursor:pointer; width:auto;';
    btnIgnore.textContent = 'IGNORIEREN';
    btnIgnore.addEventListener('click', () => card.remove());

    btnRow.append(btnGW, btnIgnore);
    card.append(cardTop, desc, btnRow);
    return card;
}

function geoBasisLabel(tripPoint, textCount, geoCount) {
    if (!tripPoint) return `${textCount} TEXT-ABGLEICH · KEINE GEO-KORRELATION (REISE OHNE KOORDINATEN)`;
    return `${textCount} TEXT · ${geoCount} GEO ≤ ${GEO_MATCH_RADIUS_KM} km`;
}

async function correlateGlobalWatch(trip, checkButton, statusElement, onRefreshed) {
    const region = String(trip.destination || '').split(',')[0].trim();
    if (region.length < 2) {
        statusElement.style.color = 'var(--vgt-red)';
        statusElement.textContent = 'KEIN REISEZIEL ERFASST';
        return;
    }
    const window = tripFeedWindow(trip);
    if (window.future) {
        statusElement.style.color = 'var(--vgt-orange)';
        statusElement.textContent = `REISE LIEGT IN DER ZUKUNFT — KEINE LAGE IM REISEZEITRAUM FÜR ${region.toUpperCase()}`;
        return;
    }
    const tripPoint = readTripCoordinates(trip);
    const mode = tripPoint ? `GEO ≤ ${GEO_MATCH_RADIUS_KM} km` : 'KEINE GEO-KORRELATION';
    checkButton.disabled = true;
    statusElement.style.color = 'var(--vgt-cyan)';
    statusElement.textContent = `PRÜFE GLOBAL WATCH FÜR ${region.toUpperCase()} (${window.label}, ${mode}) …`;
    try {
        const feedResponse = await fetch(`${state.API_BASE}/v1/osint/feeds?domain=all&hours=${window.hours}&category=all`);
        if (!feedResponse.ok) throw new Error(`Feeds HTTP ${feedResponse.status}`);
        const feed = await feedResponse.json();
        const events = Array.isArray(feed.events) ? feed.events : [];
        const needle = region.toLowerCase();
        const selected = new Map();
        let eventsWithoutCoordinates = 0;
        let eventsOutsideRadius = 0;
        events.forEach((event, index) => {
            if (!event || typeof event !== 'object') return;
            const eventPoint = readEventCoordinates(event);
            const textMatch = `${event.title || ''} ${event.summary || ''}`.toLowerCase().includes(needle);
            let geo = null;
            if (tripPoint) {
                if (!eventPoint) {
                    eventsWithoutCoordinates += 1;
                } else {
                    geo = geoCorrelation(tripPoint, eventPoint);
                    if (geo.state === GEO_STATE.OUTSIDE_RADIUS) eventsOutsideRadius += 1;
                }
            }
            const geoMatch = Boolean(geo && geo.state === GEO_STATE.WITHIN_RADIUS);
            if (!textMatch && !geoMatch) return;
            selected.set(String(event.id || `event-${index}`), { event, textMatch, geo: geoMatch ? geo : null });
        });
        const matches = [...selected.values()].slice(0, MAX_CORRELATED_EVENTS);
        if (matches.length === 0) {
            statusElement.style.color = 'var(--vgt-orange)';
            let text = `KEINE PASSENDE LAGE (${window.label}) FÜR ${region.toUpperCase()}`;
            text += tripPoint ? ` — KEIN EREIGNIS INNERHALB ${GEO_MATCH_RADIUS_KM} km` : ' — KEINE GEO-KORRELATION (REISE OHNE KOORDINATEN)';
            if (eventsOutsideRadius > 0) text += ` · ${eventsOutsideRadius} AUSSERHALB DES RADIUS`;
            if (tripPoint && eventsWithoutCoordinates > 0) text += ` · ${eventsWithoutCoordinates} OHNE KOORDINATEN`;
            statusElement.textContent = text;
            return;
        }
        const textCount = matches.filter(match => match.textMatch).length;
        const geoCount = matches.filter(match => match.geo).length;
        const writes = await Promise.all(matches.map(async match => {
            const event = match.event;
            const title = String(event.title || '').slice(0, 220);
            // A proximity match stores the measured distance with the signal, so the persisted
            // card does not later read as if the event had named the destination.
            const signal = match.geo
                ? `${title} · GEO ${formatDistanceKm(match.geo.distanceKm)} (RADIUS ${GEO_MATCH_RADIUS_KM} km)`.slice(0, 300)
                : title.slice(0, 300);
            const response = await fetch(`${state.API_BASE}/v1/sphere/trips/impact`, {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({
                    trip_id: trip.id,
                    region,
                    signal
                })
            });
            return response.ok;
        }));
        const stored = writes.filter(Boolean).length;
        if (stored === 0) {
            statusElement.style.color = 'var(--vgt-red)';
            statusElement.textContent = 'KORRELATION FEHLGESCHLAGEN';
            return;
        }
        // Re-read from the object store; the write response is not the source of truth.
        const refreshed = await fetch(`${state.API_BASE}/v1/sphere/trips?id=${encodeURIComponent(trip.id)}`);
        if (!refreshed.ok) {
            statusElement.style.color = 'var(--vgt-orange)';
            statusElement.textContent = `${stored} KORRELIERT · NEU LADEN FEHLGESCHLAGEN`;
            return;
        }
        onRefreshed(await refreshed.json(), stored, geoBasisLabel(tripPoint, textCount, geoCount));
    } catch (error) {
        statusElement.style.color = 'var(--vgt-red)';
        statusElement.textContent = `LAGE-PRÜFUNG FEHLGESCHLAGEN: ${String(error && error.message ? error.message : error).slice(0, 120)}`;
    } finally {
        checkButton.disabled = false;
    }
}

/**
 * Render the always-present Global Watch risk section for one trip.
 * @param {object} trip stored trip record
 * @param {(updatedTrip: object, storedCount: number, basisLabel: string) => void} onRefreshed
 *        called with the re-read trip after a successful correlation; the caller re-renders.
 * @returns {HTMLElement}
 */
export function renderTripRiskSection(trip, onRefreshed) {
    const section = document.createElement('section');
    section.style.cssText = 'display:flex; flex-direction:column; gap:8px;';

    const header = document.createElement('div');
    header.style.cssText = 'display:flex; align-items:center; gap:8px; flex-wrap:wrap; font-size:11px; color:var(--vgt-orange); font-weight:bold;';

    const title = document.createElement('span');
    title.textContent = '⚠ GLOBAL WATCH // REISE-LAGE';

    const checkButton = document.createElement('button');
    checkButton.type = 'button';
    checkButton.className = 'cyber-button';
    checkButton.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(255,123,0,0.12); border:1px solid var(--vgt-orange); color:var(--vgt-orange); cursor:pointer; width:auto;';
    checkButton.textContent = 'LAGE PRÜFEN';

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); font-weight:normal;';

    // The correlation basis is stated before any check runs: a trip without coordinates has
    // no geographic correlation, and the operator can see that instead of assuming one.
    if (!readTripCoordinates(trip)) {
        const noGeo = document.createElement('span');
        noGeo.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); font-weight:normal;';
        noGeo.textContent = 'GEO: KEINE GEO-KORRELATION — REISE OHNE KOORDINATEN (ABGLEICH NUR ÜBER ZIELNAMEN).';
        header.append(title, checkButton, status, noGeo);
    } else {
        header.append(title, checkButton, status);
    }
    section.appendChild(header);

    const list = document.createElement('div');
    list.style.cssText = 'display:flex; flex-direction:column; gap:8px;';
    section.appendChild(list);

    const risks = Array.isArray(trip.global_watch_risks) ? trip.global_watch_risks : [];
    if (risks.length === 0) {
        const empty = document.createElement('div');
        empty.style.cssText = 'font-size:10px; color:var(--vgt-text-dim);';
        empty.textContent = 'Keine Global-Watch-Lage mit dieser Reise korreliert.';
        list.appendChild(empty);
    } else {
        for (const risk of risks) list.appendChild(riskCard(risk));
    }

    checkButton.addEventListener('click', () => void correlateGlobalWatch(trip, checkButton, status, onRefreshed));
    return section;
}
