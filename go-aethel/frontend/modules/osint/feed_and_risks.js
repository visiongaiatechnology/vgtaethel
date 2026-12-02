// Public Global Watch feed + risk entry. The former 1218-line module is split into
// cohesive feed_*/risk_* modules (repository 500-line rule); this entry keeps the feed
// render path and re-exports the unchanged public surface.
import { state } from '../state.js';
import { t } from '../i18n.js';
import { percentFromFraction, percentFromInteger } from './confidence.js';
import {
  activeFeedEvents, setActiveFeedEvents,
  globalWatchPreferences,
  localGlobeRotY, localGlobeRotX, localGlobeScale, localGlobeCanvas,
  setLocalGlobeSelectedIndex
} from './state.js';
import {
  isEarthquakeEvent,
  parseMagnitudeFromEvent,
  isVolcanoEvent,
  isEruptingVolcano,
  formatArticleDateTime,
  freshness,
  epistemicLayer,
} from './hazards.js';
import {
  filterEventsByTimeWindow,
  filterEventsByRegion,
  eventMatchesRegion,
  safeExternalURL,
  appendTextElement,
  projectLatLon,
  REGION_FOCUS_TABLE,
} from './projection.js';
import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import { requestGlobeRender, focusGlobeOnLonLat, clearPins } from './globe_render.js';
import { showSelectionDetails } from './selection_and_chat.js';
import { openGwReportReader } from './briefing_and_reader.js';
import { getGwTimeWindowHours, eventTimestampMs } from './feed_shared.js';
import { wireGwDetailToggle, appendGwEventFields } from './feed_fields.js';
import { loadAndRenderRegionalRisks } from './risk_hud.js';

/** Focus globe + refilter feed for a named region (monolith parity). */
export function focusRegionByKey(key) {
  const regionKey = String(key || '').toLowerCase();
  const f = REGION_FOCUS_TABLE[regionKey] || REGION_FOCUS_TABLE.global;
  window.__gwRegionFilter = REGION_FOCUS_TABLE[regionKey] ? regionKey : 'global';
  focusGlobeOnLonLat(f.lon, f.lat, { scale: f.scale, snap: true });
  const altitude = regionKey === 'global' ? 14000000 : regionKey === 'germany' ? 850000 : 2800000;
  sharedGeoManager.flyTo(f.lat, f.lon, altitude, altitude > 5000000 ? -90 : -65, 0);
  const active = document.querySelector('.gw-domain-filter.active');
  void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
  return f;
}

function updateTimelineBoundsAndLabels(events, hours) {
    const recency = Number.isFinite(Number(window.__gwTimelineRecency)) ? Math.max(0, Math.min(1, Number(window.__gwTimelineRecency))) : 1;
    const nowMs = Date.now();
    const minWindow = hours > 0 ? nowMs - hours * 3600 * 1000 : 0;
    const stamps = (events || []).map(eventTimestampMs).filter(ms => Number.isFinite(ms) && ms > 0 && (!minWindow || ms >= minWindow));
    const minMs = stamps.length ? Math.min(...stamps) : (minWindow || nowMs - 24 * 3600 * 1000);
    const maxMs = stamps.length ? Math.max(...stamps) : nowMs;
    const span = Math.max(60000, maxMs - minMs);
    const cutoffMs = recency >= 0.995 ? null : minMs + recency * span;
    window.__gwTimelineCutoffMs = cutoffMs;
    const fmt = (ms) => {
        const d = new Date(ms);
        return `${String(d.getDate()).padStart(2, '0')}.${String(d.getMonth() + 1).padStart(2, '0')} ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
    };
    const leftEl = document.getElementById('gw-timeline-left');
    const nowEl = document.getElementById('gw-timeline-now');
    if (leftEl) leftEl.textContent = stamps.length ? fmt(minMs) : 'ÄLTER';
    const matching = cutoffMs == null ? stamps.length : stamps.filter(ms => ms <= cutoffMs).length;
    if (nowEl) nowEl.textContent = cutoffMs == null ? t('gw.nowLiveCount', { count: matching }) : `${fmt(cutoffMs)} (${matching}/${stamps.length})`;
    return cutoffMs;
}

export function applyTimelineRecency(showSelectionDetailsFn = showSelectionDetails, openGwReportReaderFn = openGwReportReader) {
    const hours = getGwTimeWindowHours();
    updateTimelineBoundsAndLabels(activeFeedEvents, hours);
    const feed = document.getElementById('gw-feed-list');
    if (feed && !activeFeedEvents.length) return;
    renderNaturalHazards(showSelectionDetailsFn, openGwReportReaderFn);
    if (sharedGeoManager?.currentRenderer) {
        sharedGeoManager.currentRenderer.setData(sharedGeoManager.regions, sharedGeoManager.links, sharedGeoManager.entities);
    } else if (sharedGeoManager?.fallback) {
        sharedGeoManager.syncFallbackScene();
    }
    requestGlobeRender();
    const active = document.querySelector('.gw-domain-filter.active');
    const domain = active ? active.getAttribute('data-domain') : 'all';
    if (window.__gwLastFetchedDomain === domain && Array.isArray(window.__gwRenderNewsSnapshot)) {
        const cutoffMs = window.__gwTimelineCutoffMs;
        let shown = 0;
        feed?.querySelectorAll('.gw-event-card')?.forEach((card) => {
            const idx = Number(card.dataset.idx);
            const ev = activeFeedEvents[idx];
            const ms = ev ? eventTimestampMs(ev) : 0;
            const visible = cutoffMs == null || !ms || ms <= cutoffMs;
            card.classList.toggle('hidden', !visible);
            if (visible) shown += 1;
        });
        const feedCount = document.getElementById('gw-feed-count');
        if (feedCount) feedCount.textContent = t('gw.visibleCount', { shown, total: window.__gwRenderNewsSnapshot.length });
    }
}

function renderNaturalHazards(showSelectionDetailsFn, openGwReportReaderFn) {
    const list = document.getElementById('gw-hazard-list');
    const count = document.getElementById('gw-hazard-count');
    if (!list) return;
    list.replaceChildren();

    const hours = getGwTimeWindowHours();
    const rawCutoff = window.__gwTimelineCutoffMs;
    const timelineCutoff = rawCutoff != null && Number.isFinite(Number(rawCutoff)) ? Number(rawCutoff) : null;
    const referenceNow = timelineCutoff != null ? timelineCutoff : Date.now();
    const effectiveHours = hours > 0 ? Math.max(hours, 5) : 0;
    const visible = activeFeedEvents.map((event, index) => ({ event, index })).filter(({ event }) => {
        if (!isEarthquakeEvent(event) && !isVolcanoEvent(event)) return false;
        if (!eventMatchesRegion(event, window.__gwRegionFilter || 'global')) return false;
        const timestamp = eventTimestampMs(event);
        if (!timestamp) return false;
        if (timelineCutoff != null && timestamp > timelineCutoff) return false;
        if (effectiveHours <= 0) return true;
        return timestamp >= referenceNow - effectiveHours * 3600 * 1000 && timestamp <= referenceNow + 10 * 60 * 1000;
    });

    if (count) count.textContent = String(visible.length);
    if (visible.length === 0) {
        const windowLabel = effectiveHours > 0 ? `${effectiveHours}h` : 'alle Zeit';
        appendTextElement(list, 'div', `KEINE DATEN · Keine Erdbeben/Vulkane im Zeitfenster ${windowLabel} für diese Region (Quelle: USGS/EONET).`, 'gw-risk-empty');
        return;
    }

    visible.forEach(({ event, index }) => {
        const earthquake = isEarthquakeEvent(event);
        const card = document.createElement('article');
        card.className = 'gw-event-card gw-hazard-card';
        card.dataset.hazard = earthquake ? 'earthquake' : 'volcano';
        card.dataset.idx = String(index);
        card.setAttribute('role', 'listitem');
        card.tabIndex = 0;

        const header = document.createElement('div');
        header.className = 'gw-event-meta-row';
        const magnitude = earthquake ? parseMagnitudeFromEvent(event) : null;
        const metaMain = appendTextElement(header, 'div', '', 'gw-event-meta-main');
        appendTextElement(metaMain, 'span', event.source || 'QUELLE NICHT VERFÜGBAR', 'gw-event-source');
        const dateTime = formatArticleDateTime(event.timestamp || event.observed_at);
        appendTextElement(metaMain, 'span', `${dateTime.date} ${dateTime.time}`, 'gw-event-time font-mono');
        const badges = appendTextElement(header, 'div', '', 'gw-event-badges');
        appendTextElement(badges, 'span', earthquake ? (magnitude != null ? `M${Number(magnitude).toFixed(1)}` : 'ERDBEBEN') : 'VULKAN', 'gw-event-badge layer-raw');
        const titleEl = appendTextElement(document.createElement('div'), 'span', event.title || 'Unbenanntes Naturereignis', 'gw-event-title');

        const summary = document.createElement('div');
        summary.className = 'gw-event-summary';
        summary.id = `gw-hazard-details-${index}`;
        summary.style.display = 'none';
        appendTextElement(summary, 'p', event.summary || 'KEINE BESCHREIBUNG · Die Quelle liefert keinen Text zu diesem Naturereignis.', 'gw-hazard-summary-text');
        appendGwEventFields(summary, event);
        const hazardURL = safeExternalURL(event.source_url || event.url);
        if (hazardURL) {
            const link = appendTextElement(summary, 'a', 'Originalquelle aufrufen', 'cyan-text gw-event-link');
            link.href = hazardURL.toString();
            link.target = '_blank';
            link.rel = 'noopener noreferrer';
        }
        card.append(header, titleEl, summary);
        wireGwDetailToggle(card, summary, t('gw.showMore'));

        const activate = () => {
            setLocalGlobeSelectedIndex(index);
            if (event.lat != null && event.lon != null) focusGlobeOnLonLat(event.lon, event.lat);
            if (showSelectionDetailsFn) showSelectionDetailsFn(event, null);
            if (openGwReportReaderFn) openGwReportReaderFn(event);
        };
        card.addEventListener('click', (clickEvent) => {
            if (clickEvent.target.closest('.gw-event-toggle, .gw-event-summary, a, button')) return;
            activate();
        });
        card.addEventListener('keydown', keyboardEvent => {
            if (keyboardEvent.key !== 'Enter' && keyboardEvent.key !== ' ') return;
            if (keyboardEvent.target.closest('a, button')) return;
            keyboardEvent.preventDefault();
            activate();
        });
        list.appendChild(card);
    });
}

export async function refreshOSINTFeed(domain = "all", triggerBackendCollect = false, showSelectionDetailsFn = showSelectionDetails, openGwReportReaderFn = openGwReportReader) {
    const feedList = document.getElementById("gw-feed-list");
    const feedCount = document.getElementById("gw-feed-count");
    const refreshInfo = document.getElementById("gw-refresh-info");

    if (!feedList) return;

    try {
		const strictHours = getGwTimeWindowHours();
		let url = `${state.API_BASE}/v1/osint/feeds?domain=${encodeURIComponent(domain)}&hours=${encodeURIComponent(strictHours)}&category=all`;
        if (triggerBackendCollect) {
            refreshInfo.textContent = "COLLECTING FRESH INTELLIGENCE...";
        }

        const res = await fetch(url);
        const data = await res.json();

        const loaded = (data.events || []).map((ev) => {
            // Normalize at the boundary: OSINT collectors emit 0..1, the intelligence
            // core emits 0..100, and activeFeedEvents is consumed as one unit. 0/absent
            // stays null ("nobody assessed this") instead of becoming a plausible number.
            const e = { ...ev, confidence: percentFromFraction(ev.confidence) };
            if (isEarthquakeEvent(e)) {
                e.hazard_type = 'earthquake';
                const mag = parseMagnitudeFromEvent(e);
                if (mag != null) e.magnitude = mag;
            } else if (isVolcanoEvent(e)) {
                e.hazard_type = 'volcano';
                e.erupting = isEruptingVolcano(e);
            }
            return e;
        });
        setActiveFeedEvents(loaded);
        refreshInfo.textContent = `LAST SYNC: ${data.last_refresh || "JETZT"}`;

        let idata = null;
        try {
            const ires = await fetch(`${state.API_BASE}/v1/intelligence/events`);
            if (ires.ok) {
                idata = await ires.json();
                const iEvents = (idata.events || []).filter(e => {
                    if (String(e.source || '').toUpperCase() !== 'GLOBAL_WATCH') return false;
                    if (e.latitude == null || e.longitude == null) return false;
                    const sum = (e.summary || '') + '';
                    if (sum.includes('Layer ') || (e.title || '').includes('Layer toggle')) return false;
                    if (Math.abs(e.latitude) < 0.0001 && Math.abs(e.longitude) < 0.0001) return false;
                    return true;
                }).map(e => {
                    const mapped = {
                        id: e.id,
                        lat: e.latitude,
                        lon: e.longitude,
                        has_geo: true,
                        domain: e.domain || 'intel',
                        source: e.source || 'shared-intel',
                        title: e.title,
                        summary: e.summary,
                        timestamp: e.observed_at,
                        confidence: percentFromInteger(e.confidence),
                        severity: e.severity,
                        status: 'unverified',
                        provenance: 'unified-shared-model',
                        url: e.source_url || e.url || '',
                    };
                    if (isEarthquakeEvent(mapped)) {
                        mapped.hazard_type = 'earthquake';
                        const mag = parseMagnitudeFromEvent(mapped);
                        if (mag != null) mapped.magnitude = mag;
                    } else if (isVolcanoEvent(mapped)) {
                        mapped.hazard_type = 'volcano';
                        mapped.erupting = isEruptingVolcano(mapped);
                    }
                    return mapped;
                });
                const seen = new Set(activeFeedEvents.map(x => (x.id || x.title || '') + ''));
                for (const ie of iEvents) {
                    const key = (ie.id || ie.title || '') + '';
                    if (!seen.has(key)) {
                        activeFeedEvents.push(ie);
                        seen.add(key);
                    }
                }
            }
        } catch (_) {}

        const newsEvents = activeFeedEvents.filter(event => !isEarthquakeEvent(event) && !isVolcanoEvent(event)).slice(0, globalWatchPreferences.feedLimit);
        const hazardEvents = activeFeedEvents.filter(event => isEarthquakeEvent(event) || isVolcanoEvent(event)).slice(0, globalWatchPreferences.feedLimit);
        setActiveFeedEvents(newsEvents.concat(hazardEvents));
        const timeFilteredEvents = filterEventsByTimeWindow(activeFeedEvents, getGwTimeWindowHours());
        const regionFilteredEvents = filterEventsByRegion(timeFilteredEvents, window.__gwRegionFilter || 'global');
        const regionNewsEvents = regionFilteredEvents.filter(event => !isEarthquakeEvent(event) && !isVolcanoEvent(event));
        if (feedCount) feedCount.textContent = t('gw.visibleCount', { shown: regionNewsEvents.length, total: newsEvents.length });

        for (const ie of (idata && idata.events ? idata.events : [])) {
          if (ie.title && ie.title.includes("Focus request") && ie.latitude != null && ie.longitude != null) {
            focusGlobeOnLonLat(ie.longitude, ie.latitude);
            setLocalGlobeSelectedIndex(activeFeedEvents.length - 1);
            break;
          }
        }

        feedList.replaceChildren();
        clearPins();

        if (newsEvents.length === 0) {
            const hoursLabel = getGwTimeWindowHours() > 0 ? `${getGwTimeWindowHours()}h` : 'alle Zeit';
            const empty = appendTextElement(feedList, 'div', `KEINE DATEN · Keine Nachrichten im Zeitfenster ${hoursLabel}. Prüfe Zeitfenster, Suchfilter und Quellenstatus in den Einstellungen.`, 'gw-risk-empty');
            empty.style.padding = '20px';
            renderNaturalHazards(showSelectionDetailsFn, openGwReportReaderFn);
            requestGlobeRender();
            return;
        }

        const searchQ = (document.getElementById('gw-feed-search')?.value || '').trim().toLowerCase();
        const layerFilter = (document.getElementById('gw-feed-layer-filter')?.value || 'all').toLowerCase();
        const timeHours = getGwTimeWindowHours();
        window.__gwLastFetchedDomain = domain;
        window.__gwRenderNewsSnapshot = newsEvents;
        const timelineCutoff = updateTimelineBoundsAndLabels(activeFeedEvents, timeHours);
        window.__gwVisibleEvents = filterEventsByRegion(filterEventsByTimeWindow(activeFeedEvents, timeHours), window.__gwRegionFilter || 'global');

        let rendered = 0;
        activeFeedEvents.forEach((ev, idx) => {
            if (isEarthquakeEvent(ev) || isVolcanoEvent(ev)) return;
            if (!eventMatchesRegion(ev, window.__gwRegionFilter || 'global')) return;
            const ms = eventTimestampMs(ev);
            if (timeHours > 0 && (!ms || ms < Date.now() - timeHours * 3600 * 1000 || ms > Date.now() + 10 * 60 * 1000)) return;
            if (timelineCutoff != null && ms && ms > timelineCutoff) return;
            const layer = epistemicLayer(ev);
            if (layerFilter !== 'all' && layer !== layerFilter) return;
            if (searchQ) {
                const hay = `${ev.title || ''} ${ev.source || ''} ${ev.summary || ''}`.toLowerCase();
                if (!hay.includes(searchQ)) return;
            }

            const card = document.createElement('div');
            card.className = `gw-event-card layer-${layer}`;
            card.setAttribute('role', 'listitem');
            card.setAttribute('tabindex', '0');
            card.setAttribute('aria-label', `Meldung ${ev.title || 'ohne Titel'} von ${ev.source || 'unbekannter Quelle'} öffnen`);
            card.dataset.idx = String(idx);

            let dotClass = 'general';
            if (ev.domain === 'geo') dotClass = 'geo';
            if (ev.domain === 'cyber') dotClass = 'cyber';
            if (ev.domain === 'economic') dotClass = 'economic';
            if (ev.domain === 'humanitarian') dotClass = 'humanitarian';

            const layerLabel = layer === 'verified' ? 'VERIFIED' : layer === 'inference' ? 'INFERENCE' : 'RAW';
            const sourceURL = safeExternalURL(ev.url || ev.source_url);
            const statusText = String(ev.status || '').trim();

            const header = document.createElement('div');
            header.className = 'gw-event-meta-row';
            const metaMain = document.createElement('div');
            metaMain.className = 'gw-event-meta-main';
            const dot = document.createElement('span');
            dot.className = `gw-domain-dot ${dotClass}`;
            metaMain.appendChild(dot);
            appendTextElement(metaMain, 'span', ev.source || 'QUELLE NICHT VERFÜGBAR', 'gw-event-source');
            const dtCard = formatArticleDateTime(ev.timestamp || ev.observed_at);
            appendTextElement(metaMain, 'span', `${dtCard.date} ${dtCard.time} ${freshness(ev.timestamp)}`, 'gw-event-time font-mono');
            const badges = document.createElement('div');
            badges.className = 'gw-event-badges';
            appendTextElement(badges, 'span', layerLabel, `gw-event-badge layer-${layer}`);
            if (statusText && statusText.toLowerCase() !== layer && statusText.toUpperCase() !== layerLabel) {
                appendTextElement(badges, 'span', statusText.toUpperCase(), `gw-event-badge status-${statusText.toLowerCase()}`);
            }
            if (isEarthquakeEvent(ev)) {
                const mag = parseMagnitudeFromEvent(ev);
                appendTextElement(badges, 'span', mag != null ? `M${Number(mag).toFixed(1)}` : 'QUAKE', 'gw-event-badge layer-raw');
            } else if (isVolcanoEvent(ev)) {
                appendTextElement(badges, 'span', 'VULKAN', 'gw-event-badge layer-inference');
            }
            header.append(metaMain, badges);

            const title = appendTextElement(card, 'div', ev.title || 'KEINE DATEN · Meldung ohne Titel', 'gw-event-title');
            const summary = document.createElement('div');
            summary.className = 'gw-event-summary';
            summary.id = `gw-event-details-${idx}`;
            summary.style.display = 'none';
            const summaryText = document.createElement('div');
            summaryText.className = 'gw-event-summary-text';
            summaryText.textContent = ev.summary || 'KEINE BESCHREIBUNG · Die Quelle liefert keinen Zusammenfassungstext. RAW bleibt RAW.';
            summary.appendChild(summaryText);
            appendGwEventFields(summary, ev);
            if (sourceURL) {
                const link = appendTextElement(summary, 'a', 'Originalquelle aufrufen', 'cyan-text gw-event-link');
                link.href = sourceURL.toString();
                link.target = '_blank';
                link.rel = 'noopener noreferrer';
            }
            const promote = document.createElement('button');
            promote.type = 'button';
            promote.className = 'promote-btn gw-promote-btn';
            promote.textContent = t('gw.promoteBtn');
            summary.appendChild(promote);
            card.replaceChildren(header, title, summary);
            wireGwDetailToggle(card, summary, t('gw.showMore'));
            rendered++;

            card.addEventListener("click", (e) => {
                if (e.target.closest('.gw-event-toggle, .gw-event-summary, a, button')) return;
                const allCards = feedList.querySelectorAll(".gw-event-card");
                allCards.forEach(c => c.classList.remove("highlighted"));
                card.classList.add("highlighted");

                setLocalGlobeSelectedIndex(idx);
                const evClicked = activeFeedEvents[idx];
                if (evClicked && (evClicked.lat != null || evClicked.lon != null)) {
                    focusGlobeOnLonLat(evClicked.lon, evClicked.lat);
                }
                const pinsNow = window.__globePins || [];
                const p = pinsNow.find(pp => pp.idx === idx) || (evClicked ? projectLatLon(evClicked.lat||0, evClicked.lon||0, localGlobeRotY, localGlobeRotX, localGlobeScale, (localGlobeCanvas&&localGlobeCanvas.width)||620, (localGlobeCanvas&&localGlobeCanvas.height)||420) : null);
                if (evClicked) {
                    if (showSelectionDetailsFn) showSelectionDetailsFn(evClicked, p);
                    if (openGwReportReaderFn) openGwReportReaderFn(evClicked);
                }
            });

            // Non-native card: keyboard parity with the click handler above (Enter/Space).
            card.addEventListener('keydown', (event) => {
                if (event.key !== 'Enter' && event.key !== ' ') return;
                if (event.target !== card) return;
                event.preventDefault();
                card.click();
            });

            const promoteBtn = card.querySelector('.promote-btn');
            if (promoteBtn) {
                promoteBtn.addEventListener('click', async (e) => {
                    e.stopPropagation();
                    promoteBtn.disabled = true;
                    promoteBtn.textContent = 'PROMOTING...';

                    const pTitle = ev.title || 'OSINT Observation';
                    const pSummary = ev.summary || '';
                    const pSource = ev.source || 'OSINT Feed';

                    let pLat = ev.lat;
                    let pLon = ev.lon;
                    const hasRealGeo = (pLat != null && pLon != null && (Math.abs(pLat) > 0.001 || Math.abs(pLon) > 0.001));
                    if (!hasRealGeo) {
                        pLat = null;
                        pLon = null;
                    }

                    try {
                        const eventId = ev.id || ev.ID || '';
                        if (window.AETHEL_PROMOTE_TO_CASE) {
                            await window.AETHEL_PROMOTE_TO_CASE(pTitle, pSummary, pSource, pLat, pLon, eventId);
                        } else {
                            await fetch(`${state.API_BASE}/v1/intelligence/events`, {
                                method: 'POST',
                                headers: {'Content-Type':'application/json'},
                                body: JSON.stringify({
                                    title: pTitle,
                                    summary: pSummary,
                                    source: pSource,
                                    source_url: ev.url || '',
                                    latitude: pLat,
                                    longitude: pLon,
                                    // The promoted observation carries the feed event's own
                                    // assessment, or 0 when there is none. It must not gain
                                    // a confidence and severity from the promotion path.
                                    confidence: ev.confidence ?? 0
                                })
                            });
                            if (window.showAethelToast) window.showAethelToast('Observation als Proposed Event in Intelligence aufgenommen. Öffne CASE WORKSPACE.', 'success');
                        }
                        const caseBtn = document.getElementById('nav-btn-case');
                        if (caseBtn) caseBtn.click();
                    } catch (err) {
                        console.error(err);
                        if (window.showAethelToast) window.showAethelToast('Promotion fehlgeschlagen: ' + err.message, 'error');
                    } finally {
                        promoteBtn.disabled = false;
                        promoteBtn.textContent = '→ CASE ERÖFFNEN / PROMOTE';
                    }
                });
            }

            feedList.appendChild(card);
        });

        if (feedCount) feedCount.textContent = t('gw.visibleCount', { shown: rendered, total: newsEvents.length });
        const metricObs = document.getElementById('gw-metric-obs');
        if (metricObs) metricObs.textContent = `NEWS ${newsEvents.length} · HAZ ${hazardEvents.length}`;

        if (rendered === 0) {
            appendTextElement(feedList, 'div', 'KEINE DATEN · Keine Meldung passt zu Suchbegriff/Vertrauensstufe. RAW, INFERENCE und VERIFIED werden getrennt; Filter zurücksetzen zeigt alle Meldungen.', 'gw-risk-empty');
        }

        void loadAndRenderRegionalRisks();
        renderNaturalHazards(showSelectionDetailsFn, openGwReportReaderFn);
        requestGlobeRender();

    } catch (e) {
        console.error("OSINT feed update failed", e);
        feedList.replaceChildren();
        const error = appendTextElement(feedList, 'div', `NICHT VERFÜGBAR · OSINT-Feed nicht erreichbar (${e instanceof Error ? e.message : 'unbekannter Fehler'}). Quellenstatus in den Einstellungen prüfen.`);
        error.style.cssText = 'padding:15px; color:var(--vgt-red); font-size:10px;';
    }
}

export { getGwTimeWindowHours, setGwTimeWindowHours, eventTimestampMs, activeGlobalWatchDomain, stableGlobeEventID } from './feed_shared.js';
export { mergeRiskReferences } from './risk_references.js';
export { openRegionalRiskDetailPopup, loadAndRenderRegionalRisks, renderBilateralTensionsHUD, wireTensionTabs } from './risk_hud.js';
export { openExplainDrawer, loadAndRenderPersonalImpact, syncPersonalAndRefreshImpact, loadAndRenderAlerts, subscribeGlobalWatchCommands } from './risk_signals.js';
