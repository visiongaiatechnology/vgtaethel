// VGT AETHEL - Global Watch UI controls: layer counters, region chips, search and timeline.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js.

import {
  activeFeedEvents,
  cameraData,
  satData,
  cachedRiskMarkers,
  globeKnownEventIDs,
  setGlobeKnownEventIDs,
  setLocalGlobeSelectedIndex,
  localGlobeScale,
  localGlobeCanvas,
  setGlobeIdleRotationBlockedUntil,
  globeTransientEventTimer,
  setGlobeTransientEventTimer,
  globeTransientEventID,
  setGlobeTransientEventID,
} from './state.js';
import { isEarthquakeEvent, isVolcanoEvent } from './hazards.js';
import {
  filterEventsByTimeWindow,
  eventMatchesRegion,
  isGeoEvent,
} from './projection.js';
import { visibleLayers } from './layers.js';
import {
  requestGlobeRender,
  focusGlobeOnLonLat,
  highlightEventInList,
} from './globe_render.js';
import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import {
  refreshOSINTFeed,
  applyTimelineRecency,
  getGwTimeWindowHours,
  setGwTimeWindowHours,
  eventTimestampMs,
  stableGlobeEventID,
  focusRegionByKey,
} from './feed_and_risks.js';
import { showSelectionDetails } from './selection_and_chat.js';
import { openGwReportReader } from './briefing_and_reader.js';

export function updateLayerCounts() {
    const setTxt = (id, v) => { const el = document.getElementById(id); if (el) el.textContent = String(v); };
    const liveSats = (sharedGeoManager && Array.isArray(sharedGeoManager.entities))
        ? sharedGeoManager.entities.filter(e => e.type === 'SATELLITE').length
        : 0;
    setTxt('gw-cnt-cameras', cameraData.length);
    setTxt('gw-cnt-sats', liveSats > 0 ? liveSats : satData.length);
    setTxt('gw-cnt-news', (activeFeedEvents || []).length);
    setTxt('gw-cnt-risks', (typeof cachedRiskMarkers !== 'undefined' && cachedRiskMarkers) ? cachedRiskMarkers.length : '—');
    setTxt('gw-cnt-borders', visibleLayers.borders !== false ? 'AN' : 'AUS');
    setTxt('gw-cnt-volcanoes', (activeFeedEvents || []).filter(e => isVolcanoEvent(e)).length || 'LIVE');
    setTxt('gw-cnt-quakes', (activeFeedEvents || []).filter(e => isEarthquakeEvent(e)).length || 'LIVE');
    if (sharedGeoManager && Array.isArray(sharedGeoManager.entities)) {
        const air = sharedGeoManager.entities.filter(e => e.type === 'AIRCRAFT').length;
        const mil = sharedGeoManager.entities.filter(e => e.type === 'MIL_AIRCRAFT').length;
        const ves = sharedGeoManager.entities.filter(e => e.type === 'VESSEL').length;
        const fir = sharedGeoManager.entities.filter(e => e.type === 'FIRE').length;
        setTxt('gw-cnt-aircraft', air || 'LIVE');
        setTxt('gw-cnt-military', mil || 'LIVE');
        setTxt('gw-cnt-vessels', ves || 'LIVE');
        setTxt('gw-cnt-fires', fir || 'LIVE');
        setTxt('gw-cnt-geoint-total', sharedGeoManager.entities.length);
    }
}

export function wireRegionChips() {
    const chips = document.querySelectorAll('.gw-region-chip[data-focus]');
    chips.forEach(chip => {
        if (chip._gwBound) return;
        chip._gwBound = true;
        chip.addEventListener('click', () => {
            chips.forEach(c => c.classList.remove('active'));
            chip.classList.add('active');
            const key = chip.getAttribute('data-focus') || 'global';
            const f = focusRegionByKey(key);
            if (sharedGeoManager) {
                sharedGeoManager.focusRegion(key);
            }
            const status = document.getElementById('gw-refresh-info');
            if (status) status.textContent = `FOCUS: ${f.label || key.toUpperCase()}`;
        });
    });
}

export function wireGlobalSearch() {
    const g = document.getElementById('gw-global-search');
    const feed = document.getElementById('gw-feed-search');
    if (g && !g._gwBound) {
        g._gwBound = true;
        g.addEventListener('input', () => {
            if (feed) {
                feed.value = g.value;
                feed.dispatchEvent(new Event('input', { bubbles: true }));
            }
        });
    }
}

export function wireTimeline() {
    const range = document.getElementById('gw-timeline-range');
    const playBtn = document.getElementById('gw-timeline-play');
    if (!range || range._gwBound) return;
    range._gwBound = true;
    range.addEventListener('input', () => {
        window.__gwTimelineRecency = Number(range.value) / 100;
        applyTimelineRecency(showSelectionDetails, openGwReportReader);
    });
    if (playBtn && !playBtn._gwBound) {
        playBtn._gwBound = true;
        let playTimer = null;
        const stopPlayback = () => {
            if (playTimer) window.clearInterval(playTimer);
            playTimer = null;
            playBtn.setAttribute('aria-pressed', 'false');
            playBtn.textContent = '▶ PLAY';
        };
        playBtn.addEventListener('click', () => {
            if (playTimer) {
                stopPlayback();
                return;
            }
            if (Number(range.value) >= 100) range.value = '0';
            playBtn.setAttribute('aria-pressed', 'true');
            playBtn.textContent = '⏸ PAUSE';
            playTimer = window.setInterval(() => {
                if (document.hidden || document.getElementById('view-global-watch')?.classList.contains('hidden')) {
                    stopPlayback();
                    return;
                }
                const next = Math.min(100, Number(range.value) + 4);
                range.value = String(next);
                window.__gwTimelineRecency = next / 100;
                applyTimelineRecency(showSelectionDetails, openGwReportReader);
                if (next >= 100) stopPlayback();
            }, 350);
        });
    }
}

export function presentNewGlobeEvent(events) {
    const currentIDs = new Set((events || []).map(stableGlobeEventID));
    if (globeKnownEventIDs === null) {
        setGlobeKnownEventIDs(currentIDs);
        return;
    }
    const candidates = filterEventsByTimeWindow(events, getGwTimeWindowHours())
        .filter(event => eventMatchesRegion(event, window.__gwRegionFilter || 'global'))
        .filter(event => !globeKnownEventIDs.has(stableGlobeEventID(event)) && isGeoEvent(event))
        .sort((a, b) => eventTimestampMs(b) - eventTimestampMs(a));
    setGlobeKnownEventIDs(currentIDs);
    const event = candidates[0];
    if (!event) return;
    const index = events.indexOf(event);
    const id = stableGlobeEventID(event);
    setGlobeTransientEventID(id);
    setLocalGlobeSelectedIndex(index);
    focusGlobeOnLonLat(event.lon ?? event.longitude, event.lat ?? event.latitude, { scale: Math.max(1.1, localGlobeScale) });
    setGlobeIdleRotationBlockedUntil(performance.now() + 10000);
    const width = localGlobeCanvas?.clientWidth || 640;
    const height = localGlobeCanvas?.clientHeight || 480;
    const pin = { x: width / 2, y: height / 2 };
    showSelectionDetails(event, pin);
    highlightEventInList(index, showSelectionDetails);
    if (globeTransientEventTimer) window.clearTimeout(globeTransientEventTimer);
    const timer = window.setTimeout(() => {
        if (globeTransientEventID !== id) return;
        document.getElementById('gw-selection-panel')?.classList.add('hidden');
        setGlobeTransientEventID('');
        setGlobeIdleRotationBlockedUntil(performance.now());
        requestGlobeRender();
    }, 10000);
    setGlobeTransientEventTimer(timer);
}

export function wireGwTimeWindow() {
    const el = document.getElementById('gw-time-window');
    if (!el || el._gwBound) return;
    el._gwBound = true;
    window.__gwTimeWindowHours = getGwTimeWindowHours();
    sharedGeoManager.sceneState.setTimeWindow(window.__gwTimeWindowHours === 0 ? 168 : window.__gwTimeWindowHours);
    el.addEventListener('change', () => {
        setGwTimeWindowHours(el.value);
        sharedGeoManager.sceneState.setTimeWindow(Number(el.value) === 0 ? 168 : Number(el.value));
        sharedGeoManager.requestDataRefresh();
        const active = document.querySelector('.gw-domain-filter.active');
        const domain = active ? active.getAttribute('data-domain') : 'all';
        void refreshOSINTFeed(domain || 'all', false, showSelectionDetails, openGwReportReader);
    });
}
