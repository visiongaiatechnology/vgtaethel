// VGT AETHEL - Global Watch bridge: HTML onclick handlers and the chat/skill command surface.
// Extracted verbatim from the pre-split ui_controls.js; imported for its window.* side effects
// by ./ui_controls.js (the public entry).

import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import {
  refreshOSINTFeed,
  setGwTimeWindowHours,
  focusRegionByKey,
} from './feed_and_risks.js';
import { focusGlobeOnLonLat } from './globe_render.js';
import { openGwReportReader } from './briefing_and_reader.js';
import {
  promoteCurrentSelection,
  saveSelectionToNexus,
  aiBriefingForSelection,
  observeAtSelection,
} from './selection_and_chat.js';

// Aethel / UI bridge: navigate views and apply GW commands from skills / chat tools
window.AETHEL_NAVIGATE_VIEW = function(viewKey) {
    const map = {
        core: 'nav-btn-core',
        chat: 'nav-btn-chat',
        global_watch: 'nav-btn-global-watch',
        globe: 'nav-btn-global-watch',
        sphere: 'nav-btn-sphere',
        personal: 'nav-btn-personal',
        mail: 'nav-btn-mail',
        case: 'nav-btn-case',
        tasks: 'nav-btn-tasks',
        settings: 'nav-btn-settings',
		memory: 'nav-btn-memory',
		agents: 'nav-btn-agent',
		agent_tracker: 'nav-btn-agent',
    };
    const id = map[String(viewKey || '').toLowerCase()];
    const btn = id ? document.getElementById(id) : null;
    if (btn) { btn.click(); return true; }
    return false;
};

window.AETHEL_GW_COMMAND = function(cmd) {
    if (!cmd || typeof cmd !== 'object') return false;
    if (cmd.action === 'focus_region' && cmd.region) {
        focusRegionByKey(cmd.region);
        return true;
    }
    if (cmd.action === 'focus' && (cmd.lat != null || cmd.latitude != null)) {
        const lat = Number(cmd.lat ?? cmd.latitude);
        const lon = Number(cmd.lon ?? cmd.longitude);
        const zoom = Number(cmd.zoom || 1);
        focusGlobeOnLonLat(lon, lat, { scale: zoom, snap: true });
        sharedGeoManager.flyTo(lat, lon, Math.max(800, 4000000 / Math.max(0.5, zoom)), -45, 0);
        return true;
    }
    if (cmd.action === 'time_window') {
        setGwTimeWindowHours(cmd.hours);
        sharedGeoManager.sceneState.setTimeWindow(Number(cmd.hours) === 0 ? 168 : Number(cmd.hours));
        sharedGeoManager.requestDataRefresh();
        const active = document.querySelector('.gw-domain-filter.active');
        void refreshOSINTFeed(active ? active.getAttribute('data-domain') : 'all', false);
        return true;
    }
    if (cmd.action === 'layer' && cmd.layer) {
        sharedGeoManager.setLayer(String(cmd.layer), cmd.enable !== false);
        return true;
    }
    if (cmd.action === 'open_report') {
        openGwReportReader(cmd.title || 'Report', cmd.body || cmd.markdown || '');
        return true;
    }
    if (cmd.action === 'navigate') {
        return !!window.AETHEL_NAVIGATE_VIEW(cmd.view || cmd.target);
    }
    return false;
};

// HTML onclick / external bridge (monolith parity)
window.promoteCurrentSelection = promoteCurrentSelection;
window.saveSelectionToNexus = saveSelectionToNexus;
window.aiBriefingForSelection = aiBriefingForSelection;
window.observeAtSelection = observeAtSelection;
