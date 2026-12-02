// VGT AETHEL - Global Watch UI controls public entry.
//
// Behaviour lives in the cohesive ui_controls_* ES modules; this file re-exports the complete
// pre-split surface so app.js, ui.js, osint_watch.js and the osint/ barrels need no changes.
// The Cesium lifecycle (initGlobalWatch) and the preference/scheduler hooks stay here because
// the Go static tests pin them to this entry.

import {
  setGlobeContainer,
  cameraData,
  globalWatchPreferences,
  updateGlobalWatchPreferences,
  globalWatchAutoRefreshTimer,
  setGlobalWatchAutoRefreshTimer,
  globalWatchHazardTimer,
  setGlobalWatchHazardTimer,
} from './state.js';
import { safeExternalURL } from './projection.js';
import { visibleLayers } from './layers.js';
import {
  requestGlobeRender,
  forceGlobeResize,
} from './globe_render.js';
import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import {
  refreshOSINTFeed,
  loadAndRenderRegionalRisks,
  subscribeGlobalWatchCommands,
  activeGlobalWatchDomain,
  loadAndRenderPersonalImpact,
  syncPersonalAndRefreshImpact,
  focusRegionByKey,
} from './feed_and_risks.js';
import {
  showSelectionDetails,
  wireSelectedEventAIActions,
} from './selection_and_chat.js';
import {
  triggerAIBriefing,
  wireBriefingWorkspace,
  openGwReportReader,
} from './briefing_and_reader.js';
import { showAethelModal, showAethelToast } from './ui_controls_toast.js';
import {
  updateLayerCounts,
  wireRegionChips,
  wireGlobalSearch,
  wireTimeline,
  presentNewGlobeEvent,
  wireGwTimeWindow,
} from './ui_controls_filters.js';
import {
  wireGwCollapsibles,
  makeGwPanelDraggable,
  wireGwFloatPanels,
  wireHazardPanelSplitter,
} from './ui_controls_panels.js';
import {
  wireGlobalWatchRuntimeSettings,
  wireGwSettingsModal,
  loadGwSettingsSources,
} from './ui_controls_settings.js';
import {
  injectOSINTControls,
  hazardSourceEnabled,
  wireHazardSourcePreferences,
  wireConnectorsPanel,
  fetchConnector,
  loadAndRenderConnectors,
} from './ui_controls_actions.js';
import {
  wireGwReportReaderEvents,
  wireGwAiCommand,
} from './ui_controls_reader.js';
import './ui_controls_bridge.js';

export function scheduleGlobalWatchAutoRefresh() {
    if (globalWatchAutoRefreshTimer) window.clearInterval(globalWatchAutoRefreshTimer);
    setGlobalWatchAutoRefreshTimer(null);
    const seconds = Number(globalWatchPreferences.autoRefreshSeconds) || 0;
    const pollLabel = document.getElementById('gw-feed-poll-label');
    if (pollLabel) pollLabel.textContent = seconds > 0 ? `AUTO-SYNC · ${seconds}s` : 'AUTO-SYNC · AUS';
    if (seconds <= 0) return;
    const timer = window.setInterval(() => {
        const view = document.getElementById('view-global-watch');
        if (!view || view.classList.contains('hidden') || document.hidden) return;
        void refreshOSINTFeed(activeGlobalWatchDomain(), false, showSelectionDetails, openGwReportReader);
    }, seconds * 1000);
    setGlobalWatchAutoRefreshTimer(timer);
}

export function scheduleGlobalWatchHazardAnimation() {
    if (globalWatchHazardTimer) window.clearInterval(globalWatchHazardTimer);
    setGlobalWatchHazardTimer(null);
    window.__gwHazardAnimInterval = null;
}

/** Bind #gw-personal-sync / #gw-personal-refresh (settings personal-impact strip). */
export function wirePersonalImpactControls() {
    const syncBtn = document.getElementById('gw-personal-sync');
    if (syncBtn && !syncBtn._gwBound) {
        syncBtn._gwBound = true;
        syncBtn.addEventListener('click', () => { void syncPersonalAndRefreshImpact(); });
    }
    const refreshBtn = document.getElementById('gw-personal-refresh');
    if (refreshBtn && !refreshBtn._gwBound) {
        refreshBtn._gwBound = true;
        refreshBtn.addEventListener('click', () => { void loadAndRenderPersonalImpact(); });
    }
}

export function applyGlobalWatchPreferences(nextPreferences) {
    updateGlobalWatchPreferences(nextPreferences);
    scheduleGlobalWatchAutoRefresh();
    scheduleGlobalWatchHazardAnimation();
    requestGlobeRender();
}

export async function initGlobalWatch() {
    const container = document.getElementById("osint-globe");
    if (!container) return;
    setGlobeContainer(container);

    const geoReady = await sharedGeoManager.init(container, showSelectionDetails);
    if (!geoReady) console.error('[GLOBAL_WATCH] Cesium GEOINT engine unavailable');
    subscribeGlobalWatchCommands();
    wireSelectedEventAIActions();

    const filters = document.querySelectorAll(".gw-domain-filter");
    filters.forEach(btn => {
        btn.addEventListener("click", () => {
            filters.forEach(f => f.classList.remove("active"));
            btn.classList.add("active");
            const domain = btn.getAttribute("data-domain");
            const domainFilters = {
                conflict: { entityTypes: ['CONFLICT'], relationCategories: ['KINETIC', 'MARITIME'] },
                military: { entityTypes: ['MIL_AIRCRAFT', 'MILITARY_INSTALLATION'], relationCategories: ['KINETIC', 'SUPPORT', 'AIR', 'MARITIME'] },
                cyber: { entityTypes: ['CYBER'], relationCategories: ['CYBER'] },
                political: { entityTypes: ['POLITICAL'], relationCategories: [] },
                economic: { entityTypes: ['ECONOMIC'], relationCategories: ['ECONOMIC'] },
                energy: { entityTypes: ['ENERGY'], relationCategories: [] },
                infrastructure: { entityTypes: ['INFRASTRUCTURE'], relationCategories: [] },
                natural: { entityTypes: ['EARTHQUAKE', 'VOLCANO', 'FIRE'], relationCategories: [] },
                space: { entityTypes: ['SATELLITE', 'SPACE_EVENT'], relationCategories: ['SPACE'] },
            };
            sharedGeoManager.sceneState.setFilters(domainFilters[domain] || { entityTypes: [], relationCategories: [] });
            if (sharedGeoManager.currentRenderer?.entityRenderer) sharedGeoManager.currentRenderer.entityRenderer.sync(sharedGeoManager.entities, sharedGeoManager.sceneState.layers, sharedGeoManager.links);
            refreshOSINTFeed(domain, false, showSelectionDetails, openGwReportReader);
        });
    });

    const searchEl = document.getElementById('gw-feed-search');
    if (searchEl && !searchEl._gwBound) {
        searchEl._gwBound = true;
        searchEl.addEventListener('input', () => {
            const active = document.querySelector('.gw-domain-filter.active');
            void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
        });
    }

    const layerSel = document.getElementById('gw-feed-layer-filter');
    if (layerSel && !layerSel._gwBound) {
        layerSel._gwBound = true;
        layerSel.addEventListener('change', () => {
            const active = document.querySelector('.gw-domain-filter.active');
            void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false, showSelectionDetails, openGwReportReader);
        });
    }

    const layerToggles = document.querySelectorAll(".gw-layer-row[data-layer], .gw-layer-toggle[data-layer]");
    layerToggles.forEach(btn => {
        const layer = btn.getAttribute("data-layer");
        if (!layer) return;
        if (layer in visibleLayers) {
            btn.classList.toggle("active", !!visibleLayers[layer]);
        }
        if (btn._gwBound) return;
        btn._gwBound = true;
        btn.addEventListener("click", () => {
            if (layer in visibleLayers) {
                visibleLayers[layer] = !visibleLayers[layer];
                btn.classList.toggle("active", !!visibleLayers[layer]);
            } else {
                btn.classList.toggle("active");
                visibleLayers[layer] = btn.classList.contains("active");
            }
            const isActive = btn.classList.contains("active");
            sharedGeoManager.setLayer(layer, isActive);
            updateLayerCounts();
            requestGlobeRender();
        });
    });

    wireHazardPanelSplitter();
    updateLayerCounts();
    wireRegionChips();
    wireGwCollapsibles();
    wireGwSettingsModal();
    wireGlobalWatchRuntimeSettings();
    wireGwTimeWindow();
    wireGwReportReaderEvents();
    wireGwFloatPanels();
    wireGwAiCommand();
    wireGlobalSearch();
    wireTimeline();
    wireConnectorsPanel();
    wireHazardSourcePreferences();
    void loadAndRenderConnectors();

    const addCamBtn = document.getElementById("btn-add-cam-static") || document.createElement("button");
    if (!addCamBtn.id) {
      addCamBtn.textContent = "+CAM";
      addCamBtn.style.cssText = "font-size:7px; padding:1px 3px; margin-left:4px;";
    }
    addCamBtn.onclick = () => {
        const modalHtml = `
            <div class="vgt-inline-8be747c9">
                <div>
                    <label class="vgt-inline-ffce2e26">CAMERA NAME</label>
                    <input id="modal-cam-name" placeholder="Camera Name (e.g. London Traffic)" class="vgt-inline-74ffe575">
                </div>
                <div class="vgt-inline-6eecb81c">
                    <div>
                        <label class="vgt-inline-ffce2e26">LATITUDE</label>
                        <input id="modal-cam-lat" placeholder="e.g. 51.5074" class="vgt-inline-74ffe575">
                    </div>
                    <div>
                        <label class="vgt-inline-ffce2e26">LONGITUDE</label>
                        <input id="modal-cam-lon" placeholder="e.g. -0.1278" class="vgt-inline-74ffe575">
                    </div>
                </div>
                <div>
                    <label class="vgt-inline-ffce2e26">STREAM URL (HTTPS, Optional)</label>
                    <input id="modal-cam-url" placeholder="https://domain.com/cam.jpg" class="vgt-inline-74ffe575">
                </div>
            </div>
        `;
        showAethelModal({
            title: "ADD LOCAL CAMERA STATIONS",
            contentHtml: modalHtml,
            onSave: async (closeModal) => {
                const name = document.getElementById("modal-cam-name").value.trim();
                const latStr = document.getElementById("modal-cam-lat").value.trim();
                const lonStr = document.getElementById("modal-cam-lon").value.trim();
                const streamHint = document.getElementById("modal-cam-url").value.trim();
                
                const lat = parseFloat(latStr);
                const lon = parseFloat(lonStr);
                
                if (!name) throw new Error("Camera Name is required.");
                if (isNaN(lat) || isNaN(lon)) throw new Error("Valid coordinates are required.");
                if (lat < -90 || lat > 90 || lon < -180 || lon > 180) throw new Error("Coordinates out of range (-90 to 90 lat, -180 to 180 lon).");
                
                const camEntry = {lat, lon, name: name.slice(0, 120) + " (user)"};
                if (streamHint) {
                    const stream = safeExternalURL(streamHint);
                    if (!stream) throw new Error("Only valid secure HTTPS stream URLs are accepted.");
                    camEntry.stream = stream.toString();
                }
                
                cameraData.push(camEntry);
                closeModal();
                showAethelToast("Kamera erfolgreich hinzugefügt! Aktivieren Sie den Layer 'CAMERAS' zum Anzeigen.", "success");
                requestGlobeRender();
            }
        });
    };
    const layerDiv = document.querySelector(".gw-layer-toggles");
    const staticBtn = document.getElementById("btn-add-cam-static");
    if (layerDiv && !staticBtn) layerDiv.appendChild(addCamBtn);

    const refreshBtn = document.getElementById("gw-refresh-btn");
    if (refreshBtn) {
        refreshBtn.addEventListener("click", () => {
            const activeFilter = document.querySelector(".gw-domain-filter.active");
            const domain = activeFilter ? activeFilter.getAttribute("data-domain") : "all";
            refreshOSINTFeed(domain, true, showSelectionDetails, openGwReportReader);
        });
    }

    const briefingBtn = document.getElementById("gw-briefing-btn");
    if (briefingBtn) {
        briefingBtn.addEventListener("click", triggerAIBriefing);
    }
    wireBriefingWorkspace();

    const closeBriefingBtn = document.getElementById("gw-briefing-close");
    if (closeBriefingBtn) {
        closeBriefingBtn.addEventListener("click", () => {
            document.getElementById("gw-briefing-overlay").classList.remove("visible");
        });
    }

    refreshOSINTFeed("all", false, showSelectionDetails, openGwReportReader);
    scheduleGlobalWatchAutoRefresh();
    scheduleGlobalWatchHazardAnimation();
    wirePersonalImpactControls();
    void loadAndRenderPersonalImpact();
    injectOSINTControls();

    try {
        const saved = localStorage.getItem('aethel_osint_briefing_prompt');
        if (saved) window.__osintCustomPrompt = saved;
    } catch (_) {}
}

// Public surface preserved 1:1 from the pre-split ui_controls.js (32 named exports).
// The five functions above are exported by their own declarations; this block adds the
// re-exported surface. Re-exporting a name twice would be an ESM duplicate-export error.
export {
  showAethelToast,
  showAethelModal,
  updateLayerCounts,
  wireRegionChips,
  wireGlobalSearch,
  wireTimeline,
  wireGwCollapsibles,
  presentNewGlobeEvent,
  wireGlobalWatchRuntimeSettings,
  injectOSINTControls,
  hazardSourceEnabled,
  wireHazardSourcePreferences,
  makeGwPanelDraggable,
  wireGwFloatPanels,
  wireGwSettingsModal,
  loadGwSettingsSources,
  wireGwTimeWindow,
  wireGwReportReaderEvents,
  wireGwAiCommand,
  wireConnectorsPanel,
  fetchConnector,
  loadAndRenderConnectors,
  wireHazardPanelSplitter,
  refreshOSINTFeed,
  loadAndRenderRegionalRisks,
  forceGlobeResize,
  focusRegionByKey,
};
