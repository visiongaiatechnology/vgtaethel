// Split from frontend/modules/osint/feed_and_risks.js (mechanical move; behaviour unchanged).
// Risk reference merging (feed HTTPS links upgrade title-only API refs).
import { REGION_GEO, activeFeedEvents } from './state.js';
import { safeExternalURL } from './projection.js';

export const REGION_FOCUS_LON = {
    GERMANY: 10, FRANCE: 2, USA: -95, UKRAINE: 31, UK: -3, BERLIN: 13.4,
    RUSSIA: 90, IRAN: 53, CHINA: 104, ISRAEL: 35, TAIWAN: 121, POLAND: 19, BALTICS: 25
};

/**
 * Merge reference lists by title. Later entries with a real URL upgrade title-only rows
 * so API title-only refs do not block live feed HTTPS links (same title).
 */
export function mergeRiskReferences(capN, ...lists) {
    const max = Number.isFinite(capN) && capN > 0 ? capN : 12;
    const byTitle = new Map();
    let order = 0;
    lists.forEach((list) => {
        (list || []).forEach((r) => {
            const title = String(r?.title || r?.Title || '').trim();
            if (!title) return;
            const key = title.toLowerCase();
            const url = String(r?.url || r?.URL || '').trim();
            const source = String(r?.source || r?.Source || '').trim();
            if (byTitle.has(key)) {
                const existing = byTitle.get(key);
                if (!existing.url && url) existing.url = url;
                if (!existing.source && source) existing.source = source;
                return;
            }
            byTitle.set(key, {
                title: title.slice(0, 160),
                url: url.slice(0, 1024),
                source: source.slice(0, 80),
                _order: order++
            });
        });
    });
    return Array.from(byTitle.values())
        .sort((a, b) => a._order - b._order)
        .slice(0, max)
        .map(({ title, url, source }) => ({ title, url, source }));
}

/** Merge feed events in catalog bbox as supplemental references (real URLs only). */
export function referencesFromFeedForRegion(regionId) {
    const geo = REGION_GEO[String(regionId || '').toUpperCase()];
    if (!geo || geo.minLat == null) return [];
    const out = [];
    (activeFeedEvents || []).forEach((ev) => {
        const lat = Number(ev.lat != null ? ev.lat : ev.latitude);
        const lon = Number(ev.lon != null ? ev.lon : ev.longitude);
        if (!Number.isFinite(lat) || !Number.isFinite(lon)) return;
        if (lat < geo.minLat || lat > geo.maxLat || lon < geo.minLon || lon > geo.maxLon) return;
        const title = String(ev.title || ev.summary || '').trim();
        if (!title) return;
        const url = safeExternalURL(ev.source_url || ev.url || ev.link || '');
        out.push({
            title: title.slice(0, 160),
            url: url ? url.toString() : '',
            source: String(ev.source || ev.domain || '').slice(0, 80)
        });
    });
    return mergeRiskReferences(12, out);
}
