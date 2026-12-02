// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/sphere/apps/travel_geo.js
// Purpose: Geographic correlation for Sphere trips — explicit radius, measured great-circle
//          distance, and an honest "no coordinates, no correlation" state.
//
// Global Watch feed events carry `lat`/`lon`/`has_geo` (intelligence.OSINTEvent). A trip may
// carry optional `latitude`/`longitude`. This module owns the one rule that connects them:
// if either side exposes no coordinate, there is NO geographic correlation — the panel says
// so and never substitutes a region-name guess for a missing point.
//
// This is the JavaScript mirror of go-aethel/sphere/travel/travel_geo.go. The constants are
// pinned against the Go values by root test frontend_travel_geo_test.go; do not change one
// side without the other.

import { state } from '../../state.js';

// GEO_MATCH_RADIUS_KM is the explicit search radius. Inside it means "distance <= radius",
// nothing more: no confidence, no severity, no impact is derived from proximity.
export const GEO_MATCH_RADIUS_KM = 250;

// MAX_FEED_WINDOW_HOURS mirrors travel.MaxFeedWindowHours and the /v1/osint/feeds limit
// enforced in handlers/osint_handlers.go (hours > 720 is rejected).
export const MAX_FEED_WINDOW_HOURS = 720;

// DEFAULT_FEED_WINDOW_HOURS is the labelled fallback for a trip without dates.
export const DEFAULT_FEED_WINDOW_HOURS = 72;

// GEO_STATE values use the same strings as Go's GeoCorrelationState.
export const GEO_STATE = Object.freeze({
    MISSING_TRIP_COORDINATES: 'MISSING_TRIP_COORDINATES',
    MISSING_EVENT_COORDINATES: 'MISSING_EVENT_COORDINATES',
    INVALID_COORDINATES: 'INVALID_COORDINATES',
    WITHIN_RADIUS: 'WITHIN_RADIUS',
    OUTSIDE_RADIUS: 'OUTSIDE_RADIUS'
});

function finiteCoordinate(value) {
    const number = Number(value);
    return Number.isFinite(number) ? number : null;
}

function boundedPoint(latitude, longitude) {
    if (latitude === null || longitude === null) return null;
    if (latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180) return null;
    return { latitude, longitude };
}

/**
 * The trip's stored, legal coordinates, or null. A half pair or an out-of-range value is
 * "no coordinates" for correlation purposes: it cannot be placed on the globe.
 */
export function readTripCoordinates(trip) {
    if (!trip || typeof trip !== 'object') return null;
    return boundedPoint(finiteCoordinate(trip.latitude), finiteCoordinate(trip.longitude));
}

/**
 * The feed event's coordinates, or null. `has_geo` is the backend's statement that the
 * coordinates are real; an event without it is not geo-correlated even if lat/lon exist.
 */
export function readEventCoordinates(event) {
    if (!event || typeof event !== 'object' || event.has_geo !== true) return null;
    return boundedPoint(finiteCoordinate(event.lat), finiteCoordinate(event.lon));
}

/** Great-circle distance in kilometres (haversine, IUGG mean Earth radius). */
export function distanceKm(from, to) {
    const radiusKm = 6371.0088;
    const toRad = Math.PI / 180;
    const lat1 = from.latitude * toRad;
    const lat2 = to.latitude * toRad;
    const deltaLat = (to.latitude - from.latitude) * toRad;
    const deltaLon = (to.longitude - from.longitude) * toRad;
    const sinLat = Math.sin(deltaLat / 2);
    const sinLon = Math.sin(deltaLon / 2);
    const a = Math.min(1, Math.max(0, sinLat * sinLat + Math.cos(lat1) * Math.cos(lat2) * sinLon * sinLon));
    return 2 * radiusKm * Math.asin(Math.sqrt(a));
}

/**
 * Compare the trip point and the event point against GEO_MATCH_RADIUS_KM. Missing points are
 * a state, not a reason to fall back to region-name matching.
 */
export function geoCorrelation(tripPoint, eventPoint) {
    if (!tripPoint) return { state: GEO_STATE.MISSING_TRIP_COORDINATES, distanceKm: 0, radiusKm: GEO_MATCH_RADIUS_KM };
    if (!eventPoint) return { state: GEO_STATE.MISSING_EVENT_COORDINATES, distanceKm: 0, radiusKm: GEO_MATCH_RADIUS_KM };
    const distance = distanceKm(tripPoint, eventPoint);
    return {
        state: distance <= GEO_MATCH_RADIUS_KM ? GEO_STATE.WITHIN_RADIUS : GEO_STATE.OUTSIDE_RADIUS,
        distanceKm: distance,
        radiusKm: GEO_MATCH_RADIUS_KM
    };
}

/**
 * Validate the two optional coordinate fields of the trip form.
 * Returns { ok, empty, error, latitude, longitude }. Both or neither: half a coordinate is
 * refused, never silently dropped.
 */
export function validateCoordinatePair(latitudeText, longitudeText) {
    const latText = String(latitudeText === undefined || latitudeText === null ? '' : latitudeText).trim();
    const lonText = String(longitudeText === undefined || longitudeText === null ? '' : longitudeText).trim();
    if (latText === '' && lonText === '') return { ok: true, empty: true, error: '' };
    if (latText === '' || lonText === '') {
        return { ok: false, empty: false, error: 'BEIDE KOORDINATEN ODER KEINE: BREITE UND LÄNGE GEMEINSAM ERFASSEN.' };
    }
    const latitude = finiteCoordinate(latText);
    const longitude = finiteCoordinate(lonText);
    if (latitude === null || longitude === null) {
        return { ok: false, empty: false, error: 'KOORDINATEN MÜSSEN ZAHLEN SEIN (z.B. 48.8566 / 2.3522).' };
    }
    if (latitude < -90 || latitude > 90) {
        return { ok: false, empty: false, error: 'BREITENGRAD MUSS ZWISCHEN -90 UND 90 LIEGEN.' };
    }
    if (longitude < -180 || longitude > 180) {
        return { ok: false, empty: false, error: 'LÄNGENGRAD MUSS ZWISCHEN -180 UND 180 LIEGEN.' };
    }
    return { ok: true, empty: false, error: '', latitude, longitude };
}

/** Render a distance for display. The value is the measured one, rounded, never estimated. */
export function formatDistanceKm(kilometres) {
    if (!Number.isFinite(kilometres)) return '—';
    const rounded = Math.round(kilometres * 10) / 10;
    return `${rounded.toLocaleString('de-DE')} km`;
}

function coordinateLabel(point) {
    return `${point.latitude.toFixed(4)}, ${point.longitude.toFixed(4)}`;
}

async function persistCoordinates(trip, latitude, longitude, status, onTripSaved) {
    status.style.color = 'var(--vgt-cyan)';
    status.textContent = 'SPEICHERE KOORDINATEN …';
    try {
        const response = await fetch(`${state.API_BASE}/v1/sphere/trips`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ ...trip, latitude, longitude })
        });
        if (!response.ok) throw new Error(`HTTP ${response.status}`);
        // The write response is not the source of truth: re-read the record and prove what
        // the server actually stores. If the coordinates were dropped, say so.
        const refreshed = await fetch(`${state.API_BASE}/v1/sphere/trips?id=${encodeURIComponent(trip.id)}`);
        if (!refreshed.ok) throw new Error(`Neu laden HTTP ${refreshed.status}`);
        const updated = await refreshed.json();
        const stored = readTripCoordinates(updated);
        if (latitude === null && longitude === null) {
            if (stored) {
                status.style.color = 'var(--vgt-red)';
                status.textContent = 'KOORDINATEN NICHT ENTFERNT — DER SERVER HAT SIE WEITERHIN.';
                return;
            }
            status.style.color = 'var(--vgt-green)';
            status.textContent = 'KOORDINATEN ENTFERNT.';
            onTripSaved(updated);
            return;
        }
        if (!stored || Math.abs(stored.latitude - latitude) > 1e-6 || Math.abs(stored.longitude - longitude) > 1e-6) {
            status.style.color = 'var(--vgt-red)';
            status.textContent = 'KOORDINATEN NICHT GESPEICHERT — DER SERVER HAT SIE VERWORFEN.';
            return;
        }
        status.style.color = 'var(--vgt-green)';
        status.textContent = `KOORDINATEN GESPEICHERT: ${coordinateLabel(stored)}`;
        onTripSaved(updated);
    } catch (error) {
        status.style.color = 'var(--vgt-red)';
        status.textContent = `SPEICHERN FEHLGESCHLAGEN: ${String(error && error.message ? error.message : error).slice(0, 120)}`;
    }
}

/**
 * Render the trip's geographic correlation state and its coordinate editor.
 * @param {object} trip stored trip record
 * @param {(updatedTrip: object) => void} onTripSaved called with the re-read trip after a save
 * @returns {HTMLElement}
 */
export function renderTripGeoPanel(trip, onTripSaved) {
    const section = document.createElement('section');
    section.style.cssText = 'display:flex; flex-direction:column; gap:6px; border:1px solid rgba(0,240,255,0.25); border-radius:8px; padding:10px; background:rgba(0,0,0,0.25);';

    const header = document.createElement('div');
    header.style.cssText = 'display:flex; align-items:center; gap:8px; flex-wrap:wrap; font-size:11px; color:var(--vgt-cyan); font-weight:bold;';
    const title = document.createElement('span');
    title.textContent = '🌐 GEO-KORRELATION // DISTANZ';
    header.appendChild(title);

    const point = readTripCoordinates(trip);
    const stateLine = document.createElement('div');
    stateLine.setAttribute('data-geo-state', point ? 'coordinates' : 'no-coordinates');
    stateLine.style.cssText = `font-size:10px; line-height:1.45; color:${point ? 'rgba(255,255,255,0.85)' : 'var(--vgt-orange)'};`;
    stateLine.textContent = point
        ? `KOORDINATEN: ${coordinateLabel(point)} · ABGLEICH-RADIUS: ${GEO_MATCH_RADIUS_KM} km (LUFTLINIE)`
        : 'KEINE GEO-KORRELATION — FÜR DIESE REISE SIND KEINE KOORDINATEN ERFASST.';
    header.appendChild(stateLine);
    section.appendChild(header);

    const inputRow = document.createElement('div');
    inputRow.style.cssText = 'display:flex; gap:6px; flex-wrap:wrap; align-items:center;';
    const inputCss = 'width:120px; background:rgba(0,0,0,0.4); border:1px solid rgba(255,255,255,0.15); color:#fff; padding:4px 6px; border-radius:4px; font-size:10px; font-family:var(--font-mono); outline:none;';

    const latInput = document.createElement('input');
    latInput.type = 'number';
    latInput.step = 'any';
    latInput.min = '-90';
    latInput.max = '90';
    latInput.placeholder = 'Breite z.B. 48.8566';
    latInput.setAttribute('aria-label', 'Breitengrad der Reise (-90 bis 90)');
    latInput.style.cssText = inputCss;
    if (point) latInput.value = String(point.latitude);

    const lonInput = document.createElement('input');
    lonInput.type = 'number';
    lonInput.step = 'any';
    lonInput.min = '-180';
    lonInput.max = '180';
    lonInput.placeholder = 'Länge z.B. 2.3522';
    lonInput.setAttribute('aria-label', 'Längengrad der Reise (-180 bis 180)');
    lonInput.style.cssText = inputCss;
    if (point) lonInput.value = String(point.longitude);

    const saveButton = document.createElement('button');
    saveButton.type = 'button';
    saveButton.className = 'cyber-button';
    saveButton.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(0,240,255,0.1); border:1px solid var(--vgt-cyan); color:var(--vgt-cyan); cursor:pointer; width:auto;';
    saveButton.textContent = 'KOORDINATEN SPEICHERN';

    const removeButton = document.createElement('button');
    removeButton.type = 'button';
    removeButton.className = 'cyber-button';
    removeButton.style.cssText = 'font-size:9px; padding:2px 8px; background:rgba(255,255,255,0.05); border:1px solid rgba(255,255,255,0.2); color:#fff; cursor:pointer; width:auto;';
    removeButton.textContent = 'KOORDINATEN ENTFERNEN';

    const status = document.createElement('span');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    status.style.cssText = 'font-size:9px; color:var(--vgt-text-dim);';

    inputRow.append(latInput, lonInput, saveButton, removeButton);
    section.appendChild(inputRow);
    section.appendChild(status);

    const hint = document.createElement('small');
    hint.style.cssText = 'font-size:9px; color:var(--vgt-text-dim); line-height:1.4;';
    hint.textContent = 'BREITE -90..90 · LÄNGE -180..180 · BEIDE FELDER ODER KEINES. Ohne Koordinaten findet kein Geo-Abgleich statt (Abgleich nur innerhalb des Radius, keine Bewertung).';
    section.appendChild(hint);

    removeButton.disabled = !point;
    if (!point) removeButton.style.opacity = '0.4';

    saveButton.addEventListener('click', () => {
        const validation = validateCoordinatePair(latInput.value, lonInput.value);
        if (!validation.ok) {
            status.style.color = 'var(--vgt-red)';
            status.textContent = validation.error;
            return;
        }
        if (validation.empty) {
            status.style.color = 'var(--vgt-orange)';
            status.textContent = 'KEINE KOORDINATEN ANGEGEBEN — NUTZE "KOORDINATEN ENTFERNEN", UM SIE ZU LÖSCHEN.';
            return;
        }
        void persistCoordinates(trip, validation.latitude, validation.longitude, status, onTripSaved);
    });
    removeButton.addEventListener('click', () => {
        void persistCoordinates(trip, null, null, status, onTripSaved);
    });

    return section;
}
