// VGT AETHEL - Global Watch UI controls: runtime render/quality settings and the settings modal.
// Extracted verbatim from the pre-split ui_controls.js; the public entry is ./ui_controls.js.
//
// The preference applier and the two schedulers stay in ./ui_controls.js because the Go static
// tests pin scheduleGlobalWatchHazardAnimation to that file. The resulting import cycle only
// crosses function declarations, never a top-level value, so ESM evaluation order is safe.

import { state } from '../state.js';
import {
  globalWatchPreferences,
  globalWatchDefaults,
} from './state.js';
import { sharedGeoManager } from '../geo_renderer/geo_manager.js';
import { refreshOSINTFeed, activeGlobalWatchDomain } from './feed_and_risks.js';
import { showSelectionDetails } from './selection_and_chat.js';
import { openGwReportReader } from './briefing_and_reader.js';
import { loadAndRenderConnectors } from './ui_controls_actions.js';
import { applyGlobalWatchPreferences } from './ui_controls.js';

export function wireGlobalWatchRuntimeSettings() {
    const controls = {
        renderQuality: document.getElementById('gw-render-quality'),
        autoRefreshSeconds: document.getElementById('gw-auto-refresh'),
        feedLimit: document.getElementById('gw-feed-limit'),
        clusterMode: document.getElementById('gw-cluster-mode'),
        idleRotation: document.getElementById('gw-idle-rotation'),
        hazardFPS: document.getElementById('gw-hazard-fps'),
        hazardAnimation: document.getElementById('gw-hazard-animation'),
        max3DEntities: document.getElementById('gw-max-3d-entities'),
        targetFPS: document.getElementById('gw-target-fps'),
        enableAtmosphere: document.getElementById('gw-enable-atmosphere'),
        enableTrails: document.getElementById('gw-enable-trails'),
        enableConflictTensions: document.getElementById('gw-enable-tensions'),
        dynamicQuality: document.getElementById('gw-dynamic-quality'),
        postProcessing: document.getElementById('gw-post-processing'),
        diagnosticsHUD: document.getElementById('gw-diagnostics-hud'),
        rendererMode: document.getElementById('gw-renderer-mode'),
        terrainQuality: document.getElementById('gw-terrain-quality'),
        tilesQuality: document.getElementById('gw-tiles-quality'),
        maximumScreenSpaceError: document.getElementById('gw-screen-space-error'),
        maximumNetworkRequests: document.getElementById('gw-network-requests'),
        entityDrawDistance: document.getElementById('gw-entity-distance'),
        labelDrawDistance: document.getElementById('gw-label-distance'),
        modelDrawDistance: document.getElementById('gw-model-distance'),
        trailLength: document.getElementById('gw-trail-length'),
        trailDensity: document.getElementById('gw-trail-density'),
        aircraftUpdateSeconds: document.getElementById('gw-aircraft-update'),
        osintUpdateSeconds: document.getElementById('gw-osint-update'),
        geoClustering: document.getElementById('gw-geo-clustering'),
        postProcessingLevel: document.getElementById('gw-post-processing-level'),
        hudDensity: document.getElementById('gw-hud-density'),
        dynamicScreenSpaceError: document.getElementById('gw-dynamic-sse'),
        antiAliasing: document.getElementById('gw-anti-aliasing'),
        fog: document.getElementById('gw-fog'),
        shadows: document.getElementById('gw-shadows'),
        lighting: document.getElementById('gw-lighting'),
        highResolutionTextures: document.getElementById('gw-high-res-textures'),
        sensorEffects: document.getElementById('gw-sensor-effects'),
        automaticLOD: document.getElementById('gw-auto-lod'),
        riskOverlayMinAltitude: document.getElementById('gw-risk-min-altitude'),
        satelliteMinAltitude: document.getElementById('gw-satellite-min-altitude'),
        aircraftMaxAltitude: document.getElementById('gw-aircraft-max-altitude'),
        vesselMaxAltitude: document.getElementById('gw-vessel-max-altitude'),
        cameraMaxAltitude: document.getElementById('gw-camera-max-altitude'),
        hazardMaxAltitude: document.getElementById('gw-hazard-max-altitude'),
        cityMaxAltitude: document.getElementById('gw-city-max-altitude'),
        relationMinAltitude: document.getElementById('gw-relation-min-altitude'),
        relationMaxAltitude: document.getElementById('gw-relation-max-altitude'),
    };
    if (!controls.renderQuality || controls.renderQuality.dataset.bound === 'true') return;

    const customProfileControls = [
        controls.max3DEntities, controls.targetFPS, controls.enableAtmosphere,
        controls.postProcessing, controls.terrainQuality, controls.tilesQuality,
        controls.maximumScreenSpaceError, controls.entityDrawDistance,
        controls.labelDrawDistance, controls.modelDrawDistance, controls.trailLength,
        controls.trailDensity, controls.geoClustering, controls.postProcessingLevel,
        controls.hudDensity, controls.dynamicScreenSpaceError, controls.antiAliasing,
        controls.fog, controls.shadows, controls.lighting,
        controls.highResolutionTextures, controls.sensorEffects,
    ].filter(Boolean);

    const renderValues = () => {
        if (controls.renderQuality) controls.renderQuality.value = globalWatchPreferences.renderQuality;
        if (controls.autoRefreshSeconds) controls.autoRefreshSeconds.value = String(globalWatchPreferences.autoRefreshSeconds);
        if (controls.feedLimit) controls.feedLimit.value = String(globalWatchPreferences.feedLimit);
        if (controls.clusterMode) controls.clusterMode.value = globalWatchPreferences.clusterMode;
        if (controls.idleRotation) controls.idleRotation.checked = globalWatchPreferences.idleRotation;
        if (controls.hazardFPS) controls.hazardFPS.value = String(globalWatchPreferences.hazardFPS);
        if (controls.hazardAnimation) controls.hazardAnimation.checked = globalWatchPreferences.hazardAnimation;
        if (controls.hazardFPS && controls.hazardAnimation) controls.hazardFPS.disabled = !globalWatchPreferences.hazardAnimation;
        if (controls.max3DEntities) controls.max3DEntities.value = String(globalWatchPreferences.max3DEntities || 2500);
        if (controls.targetFPS) controls.targetFPS.value = String(globalWatchPreferences.targetFPS || 60);
        if (controls.enableAtmosphere) controls.enableAtmosphere.checked = globalWatchPreferences.enableAtmosphere !== false;
        if (controls.enableTrails) controls.enableTrails.checked = globalWatchPreferences.enableTrails !== false;
        if (controls.enableConflictTensions) controls.enableConflictTensions.checked = globalWatchPreferences.enableConflictTensions !== false;
        if (controls.dynamicQuality) controls.dynamicQuality.checked = globalWatchPreferences.dynamicQuality !== false;
        if (controls.postProcessing) controls.postProcessing.checked = globalWatchPreferences.postProcessing !== false;
        if (controls.diagnosticsHUD) controls.diagnosticsHUD.checked = globalWatchPreferences.diagnosticsHUD === true;
        if (controls.rendererMode) controls.rendererMode.value = globalWatchPreferences.rendererMode;
        if (controls.terrainQuality) controls.terrainQuality.value = globalWatchPreferences.terrainQuality;
        if (controls.tilesQuality) controls.tilesQuality.value = globalWatchPreferences.tilesQuality;
        if (controls.maximumScreenSpaceError) controls.maximumScreenSpaceError.value = String(globalWatchPreferences.maximumScreenSpaceError);
        if (controls.maximumNetworkRequests) controls.maximumNetworkRequests.value = String(globalWatchPreferences.maximumNetworkRequests);
        if (controls.entityDrawDistance) controls.entityDrawDistance.value = String(globalWatchPreferences.entityDrawDistance);
        if (controls.labelDrawDistance) controls.labelDrawDistance.value = String(globalWatchPreferences.labelDrawDistance);
        if (controls.modelDrawDistance) controls.modelDrawDistance.value = String(globalWatchPreferences.modelDrawDistance);
        if (controls.trailLength) controls.trailLength.value = String(globalWatchPreferences.trailLength);
        if (controls.trailDensity) controls.trailDensity.value = String(globalWatchPreferences.trailDensity);
        if (controls.aircraftUpdateSeconds) controls.aircraftUpdateSeconds.value = String(globalWatchPreferences.aircraftUpdateSeconds);
        if (controls.osintUpdateSeconds) controls.osintUpdateSeconds.value = String(globalWatchPreferences.osintUpdateSeconds);
        if (controls.geoClustering) controls.geoClustering.value = globalWatchPreferences.geoClustering;
        if (controls.postProcessingLevel) controls.postProcessingLevel.value = globalWatchPreferences.postProcessingLevel;
        if (controls.hudDensity) controls.hudDensity.value = globalWatchPreferences.hudDensity;
        if (controls.dynamicScreenSpaceError) controls.dynamicScreenSpaceError.checked = globalWatchPreferences.dynamicScreenSpaceError !== false;
        if (controls.antiAliasing) controls.antiAliasing.checked = globalWatchPreferences.antiAliasing !== false;
        if (controls.fog) controls.fog.checked = globalWatchPreferences.fog !== false;
        if (controls.shadows) controls.shadows.checked = globalWatchPreferences.shadows === true;
        if (controls.lighting) controls.lighting.checked = globalWatchPreferences.lighting !== false;
        if (controls.highResolutionTextures) controls.highResolutionTextures.checked = globalWatchPreferences.highResolutionTextures === true;
        if (controls.sensorEffects) controls.sensorEffects.checked = globalWatchPreferences.sensorEffects !== false;
        if (controls.automaticLOD) controls.automaticLOD.checked = globalWatchPreferences.automaticLOD !== false;
        for (const key of ['riskOverlayMinAltitude', 'satelliteMinAltitude', 'aircraftMaxAltitude', 'vesselMaxAltitude', 'cameraMaxAltitude', 'hazardMaxAltitude', 'cityMaxAltitude', 'relationMinAltitude', 'relationMaxAltitude']) {
            if (controls[key]) controls[key].value = String(globalWatchPreferences[key]);
        }
        const customProfile = globalWatchPreferences.renderQuality === 'custom';
        for (const control of customProfileControls) {
            control.disabled = !customProfile;
            control.title = customProfile ? '' : 'Wird durch das aktive Qualitätsprofil gesteuert.';
        }
    };
    const collectValues = () => ({
        renderQuality: controls.renderQuality ? controls.renderQuality.value : 'balanced',
        autoRefreshSeconds: controls.autoRefreshSeconds ? Number(controls.autoRefreshSeconds.value) : 60,
        feedLimit: controls.feedLimit ? Number(controls.feedLimit.value) : 200,
        clusterMode: controls.clusterMode ? controls.clusterMode.value : 'balanced',
        idleRotation: controls.idleRotation ? controls.idleRotation.checked : true,
        hazardFPS: controls.hazardFPS ? Number(controls.hazardFPS.value) : 6,
        hazardAnimation: controls.hazardAnimation ? controls.hazardAnimation.checked : true,
        max3DEntities: controls.max3DEntities ? Number(controls.max3DEntities.value) : 2500,
        targetFPS: controls.targetFPS ? Number(controls.targetFPS.value) : 60,
        enableAtmosphere: controls.enableAtmosphere ? controls.enableAtmosphere.checked : true,
        enableTrails: controls.enableTrails ? controls.enableTrails.checked : true,
        enableConflictTensions: controls.enableConflictTensions ? controls.enableConflictTensions.checked : true,
        dynamicQuality: controls.dynamicQuality ? controls.dynamicQuality.checked : true,
        postProcessing: controls.postProcessing ? controls.postProcessing.checked : true,
        diagnosticsHUD: controls.diagnosticsHUD ? controls.diagnosticsHUD.checked : false,
        rendererMode: controls.rendererMode ? controls.rendererMode.value : 'enhanced',
        terrainQuality: controls.terrainQuality ? controls.terrainQuality.value : 'medium',
        tilesQuality: controls.tilesQuality ? controls.tilesQuality.value : 'medium',
        maximumScreenSpaceError: controls.maximumScreenSpaceError ? Number(controls.maximumScreenSpaceError.value) : 3,
        maximumNetworkRequests: controls.maximumNetworkRequests ? Number(controls.maximumNetworkRequests.value) : 18,
        entityDrawDistance: controls.entityDrawDistance ? Number(controls.entityDrawDistance.value) : 20000000,
        labelDrawDistance: controls.labelDrawDistance ? Number(controls.labelDrawDistance.value) : 500000,
        modelDrawDistance: controls.modelDrawDistance ? Number(controls.modelDrawDistance.value) : 50000,
        trailLength: controls.trailLength ? Number(controls.trailLength.value) : 16,
        trailDensity: controls.trailDensity ? Number(controls.trailDensity.value) : 2,
        aircraftUpdateSeconds: controls.aircraftUpdateSeconds ? Number(controls.aircraftUpdateSeconds.value) : 12,
        osintUpdateSeconds: controls.osintUpdateSeconds ? Number(controls.osintUpdateSeconds.value) : 30,
        geoClustering: controls.geoClustering ? controls.geoClustering.value : 'adaptive',
        postProcessingLevel: controls.postProcessingLevel ? controls.postProcessingLevel.value : 'low',
        hudDensity: controls.hudDensity ? controls.hudDensity.value : 'standard',
        dynamicScreenSpaceError: controls.dynamicScreenSpaceError ? controls.dynamicScreenSpaceError.checked : true,
        antiAliasing: controls.antiAliasing ? controls.antiAliasing.checked : true,
        fog: controls.fog ? controls.fog.checked : true,
        shadows: controls.shadows ? controls.shadows.checked : false,
        lighting: controls.lighting ? controls.lighting.checked : true,
        highResolutionTextures: controls.highResolutionTextures ? controls.highResolutionTextures.checked : false,
        sensorEffects: controls.sensorEffects ? controls.sensorEffects.checked : true,
        automaticLOD: controls.automaticLOD ? controls.automaticLOD.checked : true,
        riskOverlayMinAltitude: controls.riskOverlayMinAltitude ? Number(controls.riskOverlayMinAltitude.value) : 3000000,
        satelliteMinAltitude: controls.satelliteMinAltitude ? Number(controls.satelliteMinAltitude.value) : 2200000,
        aircraftMaxAltitude: controls.aircraftMaxAltitude ? Number(controls.aircraftMaxAltitude.value) : 1800000,
        vesselMaxAltitude: controls.vesselMaxAltitude ? Number(controls.vesselMaxAltitude.value) : 2200000,
        cameraMaxAltitude: controls.cameraMaxAltitude ? Number(controls.cameraMaxAltitude.value) : 450000,
        hazardMaxAltitude: controls.hazardMaxAltitude ? Number(controls.hazardMaxAltitude.value) : 5500000,
        cityMaxAltitude: controls.cityMaxAltitude ? Number(controls.cityMaxAltitude.value) : 2500000,
        relationMinAltitude: controls.relationMinAltitude ? Number(controls.relationMinAltitude.value) : 120000,
        relationMaxAltitude: controls.relationMaxAltitude ? Number(controls.relationMaxAltitude.value) : 16000000,
    });
    Object.values(controls).forEach(control => {
        if (!control) return;
        control.dataset.bound = 'true';
        control.addEventListener('change', () => {
            applyGlobalWatchPreferences(collectValues());
            window.dispatchEvent(new CustomEvent('aethel:global-watch-preferences', { detail: globalWatchPreferences }));
            if (sharedGeoManager.mode !== 'CESIUM_3D') void sharedGeoManager.setMode('CESIUM_3D');
            if (control === controls.aircraftUpdateSeconds || control === controls.osintUpdateSeconds) sharedGeoManager.requestDataRefresh();
            renderValues();
            if (sharedGeoManager && sharedGeoManager.currentRenderer) {
                if (sharedGeoManager.currentRenderer.viewer) {
                    const scene = sharedGeoManager.currentRenderer.viewer.scene;
                    if (scene && scene.globe) {
                        scene.globe.showGroundAtmosphere = globalWatchPreferences.enableAtmosphere;
                    }
                }
                if (sharedGeoManager.currentRenderer.entityRenderer) {
                    sharedGeoManager.currentRenderer.entityRenderer.sync(sharedGeoManager.entities, sharedGeoManager.sceneState.layers, sharedGeoManager.links);
                }
            }
            if (control === controls.feedLimit) void refreshOSINTFeed(activeGlobalWatchDomain(), false, showSelectionDetails, openGwReportReader);
        });
    });
    const reset = document.getElementById('gw-runtime-reset');
    if (reset && reset.dataset.bound !== 'true') {
        reset.dataset.bound = 'true';
        reset.addEventListener('click', () => {
            applyGlobalWatchPreferences(globalWatchDefaults());
            renderValues();
            void refreshOSINTFeed(activeGlobalWatchDomain(), false, showSelectionDetails, openGwReportReader);
        });
    }
    renderValues();
}

export function wireGwSettingsModal() {
    const modal = document.getElementById('gw-settings-modal');
    const openBtn = document.getElementById('gw-settings-open');
    if (!modal || !openBtn || openBtn._gwBound) return;
    openBtn._gwBound = true;
    const open = () => {
        modal.classList.remove('hidden');
        void loadAndRenderConnectors();
        void loadGwSettingsSources();
    };
    const close = () => modal.classList.add('hidden');
    openBtn.addEventListener('click', open);
    modal.querySelectorAll('[data-gw-settings-close]').forEach(el => el.addEventListener('click', close));
}

export async function loadGwSettingsSources() {
    const box = document.getElementById('gw-settings-sources-list');
    if (!box) return;
    box.replaceChildren();
    let sources = [];
    try {
        const res = await fetch(`${state.API_BASE}/v1/intelligence/sources`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const data = await res.json();
        sources = Array.isArray(data) ? data : (data.sources || []);
    } catch (error) {
        box.textContent = 'NICHT VERFÜGBAR · Quellen-Registry nicht erreichbar (' + (error.message || 'unbekannter Fehler') + '). Feed-Karten zeigen die tatsächlich verwendeten Quellen.';
        return;
    }
    if (!Array.isArray(sources) || sources.length === 0) {
        box.textContent = 'NICHT VERFÜGBAR · Die Quellen-Registry liefert keine Metadaten. Feed-Karten zeigen die tatsächlich verwendeten Quellen.';
        return;
    }
    const list = document.createElement('div');
    list.className = 'gw-source-meta-list';
    sources.forEach((source, index) => {
        if (typeof source === 'string') {
            const row = document.createElement('div');
            row.className = 'gw-source-meta-row';
            row.textContent = `${index + 1}. ${source}`;
            list.appendChild(row);
            return;
        }
        const card = document.createElement('article');
        card.className = 'gw-source-meta-card';
        const title = document.createElement('div');
        title.className = 'gw-source-meta-name';
        title.textContent = String(source.name || source.id || source.source || `QUELLE ${index + 1}`);
        card.appendChild(title);
        // Every field the registry sends is rendered; absent values stay explicit.
        const fields = [
            ['ID', source.id],
            ['DOMAIN', source.domain],
            ['KATEGORIE', source.category],
            ['ADAPTER', source.adapter],
            ['AKTIV', source.enabled === undefined ? null : (source.enabled ? 'JA' : 'NEIN')],
            ['FRISCHE', source.freshness],
            ['ZULETZT GESAMMELT', source.last_collected_at],
            ['ZULETZT ERFOLGREICH', source.last_success_at],
            ['LETZTER FEHLER', source.last_error],
        ];
        const dl = document.createElement('dl');
        dl.className = 'gw-source-meta-fields';
        fields.forEach(([label, value]) => {
            const dt = document.createElement('dt');
            dt.textContent = label;
            const dd = document.createElement('dd');
            dd.textContent = value === null || value === undefined || value === '' ? 'NICHT VERFÜGBAR' : String(value);
            if (label === 'LETZTER FEHLER' && value) dd.classList.add('gw-source-error-text');
            dl.append(dt, dd);
        });
        card.appendChild(dl);
        list.appendChild(card);
    });
    box.appendChild(list);
}
