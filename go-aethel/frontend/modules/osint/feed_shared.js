// Split from frontend/modules/osint/feed_and_risks.js (mechanical move; behaviour unchanged).
// Global Watch time-window / region-filter state helpers.
import { eventTimestampMs as eventTimestampMsPure } from './projection.js';

export function getGwTimeWindowHours() {
    const el = document.getElementById('gw-time-window');
    const v = el ? Number(el.value) : (window.__gwTimeWindowHours != null ? Number(window.__gwTimeWindowHours) : 24);
    return Number.isFinite(v) ? v : 24;
}

export function setGwTimeWindowHours(hours) {
    const h = Number(hours);
    window.__gwTimeWindowHours = Number.isFinite(h) ? h : 24;
    const el = document.getElementById('gw-time-window');
    if (el) el.value = String(window.__gwTimeWindowHours);
}

export function eventTimestampMs(ev) {
    return eventTimestampMsPure(ev);
}

export function activeGlobalWatchDomain() {
    const active = document.querySelector('.gw-domain-filter.active');
    return active ? active.getAttribute('data-domain') || 'all' : 'all';
}

export function stableGlobeEventID(event) {
    return String(event?.id || event?.ID || `${event?.source || ''}|${event?.title || ''}|${eventTimestampMs(event)}`);
}
