// STATUS: DIAMANT VGT SUPREME
// Cesium command globe for SHADOW. All vectors remain evidence-bound.
//
// 3D never ends in a silent dark box: when Cesium/WebGL2 cannot initialise, the
// shared Globe2DFallback renders the same evidence-bound regions and conflict
// vectors on a local 2D canvas, with a visible diagnosis banner and a retry.
// Imagery is the locally bundled Natural Earth II tileset: no CDN, no ArcGIS.

import { generateArcPositions } from './geo_renderer/arc_geometry.js';
import { createLocalImageryProvider, styleLocalImageryLayer } from './geo_renderer/local_imagery.js';
import { useSameOriginCesiumWorkers } from './geo_renderer/local_worker_transport.js';
import { Globe2DFallback, webglUnavailableReason } from './geo_renderer/globe_fallback.js';
import { sceneFromShadow } from './geo_renderer/globe_fallback_scene.js';
import { watchViewActivity, registerVisibilityPausable, isViewActive } from './perf_lifecycle.js';

const MAX_LINKS = 80;
const MAX_REGIONS = 160;
const SHADOW_LOCAL_IMAGERY_KEY = 'ARCGIS_SATELLITE';

function finiteCoordinate(value, minimum, maximum) {
    const numeric = Number(value);
    return Number.isFinite(numeric) && numeric >= minimum && numeric <= maximum ? numeric : null;
}

function regionColor(region) {
    if (region.conflict_level === 'WAR') return '#ff244d';
    if (region.conflict_level === 'ESCALATION') return '#ff7a2f';
    if (region.conflict_level === 'TENSION') return '#e6c84c';
    return '#38c878';
}

function linkColor(link) {
    if (String(link.action).includes('CYBER')) return '#b84dff';
    if (link.action === 'MILITARY_SUPPORT') return '#55beff';
    return '#ff4557';
}

function stableLinkID(link) {
    return `shadow-link:${String(link.attacker_name)}:${String(link.target_name)}:${String(link.action)}`;
}

export class ShadowCommandGlobe {
    constructor(container, onSelect, options = {}) {
        this.container = container;
        this.host = container.querySelector('#shadow-conflict-globe');
        this.onSelect = typeof onSelect === 'function' ? onSelect : () => {};
        this.preferTacticalGlobe = options.preferTacticalGlobe !== false;
        this.viewer = null;
        this.fallback = null;
        this.screenHandler = null;
        this.regions = [];
        this.links = [];
        this.regionEntities = new Map();
        this.linkEntities = new Map();
        this.timer = null;
        this.initializing = null;
        this.workerTransport = null;
        this.renderLifecycleCleanup = [];
    }

    setData(regions, links) {
        this.regions = Array.isArray(regions)
            ? regions.filter(region => Array.isArray(region.evidence_ids) && region.evidence_ids.length > 0).slice(0, MAX_REGIONS)
            : [];
        this.links = Array.isArray(links)
            ? links.filter(link => Array.isArray(link.evidence_ids) && link.evidence_ids.length > 0).slice(0, MAX_LINKS)
            : [];
        if (this.viewer) this.sync();
        else this.fallback?.setScene(sceneFromShadow(this.regions, this.links));
    }

    start() {
        if (this.timer) return;
        const tick = async () => {
            this.timer = null;
            if (!this.container.isConnected) return;
            const visible = !document.hidden && !this.container.closest('.hidden');
            if (visible) {
                await this.ensureViewer();
                if (this.viewer) {
                    this.viewer.resize();
                    this.viewer.scene?.requestRender();
                } else {
                    this.fallback?.requestRender();
                }
            }
            this.timer = window.setTimeout(tick, visible ? 1000 : 4000);
        };
        this.timer = window.setTimeout(tick, 0);
    }

    stop() {
        if (this.timer) window.clearTimeout(this.timer);
        this.timer = null;
    }

    async ensureViewer(forceCesium = false) {
        if (this.viewer) return true;
        if (!forceCesium && this.preferTacticalGlobe) {
            this.showFallback('', { tactical: true });
            return false;
        }
        if (this.initializing) return this.initializing;
        this.initializing = this.initializeViewer();
        try { return await this.initializing; } finally { this.initializing = null; }
    }

    async initializeViewer() {
        const C = window.Cesium;
        if (!C || !this.host) {
            this.showFallback(C
                ? 'Globe-Host #shadow-conflict-globe fehlt im DOM.'
                : 'Cesium-Runtime nicht geladen (vendor/cesium/Cesium.js fehlt oder ist blockiert).');
            return false;
        }
        const blocked = webglUnavailableReason();
        if (blocked) {
            window.runtime?.LogWarning?.(`[SHADOW_CESIUM] 3D nicht verfügbar, 2D-Fallback aktiv: ${blocked}`);
            this.showFallback(blocked);
            return false;
        }
        // Same transport gate as the Global Watch renderer: the shipped CSP
        // (`worker-src 'self'`) blocks Cesium's blob: workers, which leaves the
        // globe surface black. Use the shipped same-origin worker modules instead.
        this.workerTransport = useSameOriginCesiumWorkers(C);
        try {
            this.viewer = new C.Viewer(this.host, {
                animation: false, baseLayerPicker: false, baseLayer: false, fullscreenButton: false,
                geocoder: false, homeButton: false, infoBox: false, sceneModePicker: false,
                selectionIndicator: false, timeline: false, navigationHelpButton: false,
                scene3DOnly: true, requestRenderMode: true,
                maximumRenderTimeChange: Number.POSITIVE_INFINITY,
            });
            const scene = this.viewer.scene;
            scene.globe.baseColor = C.Color.fromCssColorString('#080704');
            scene.globe.enableLighting = false;
            scene.globe.maximumScreenSpaceError = 3;
            scene.highDynamicRange = false;
            const canvas = scene.canvas;
            if (canvas) {
                const onLost = (ev) => {
                    ev.preventDefault();
                    const reason = 'WebGL2-GPU-Kontext verloren (White-Canvas verhindert) — 2D-Projektion aktiv.';
                    setTimeout(() => {
                        const gl = scene.context?._gl || canvas.getContext?.('webgl2');
                        if (!gl || gl.isContextLost?.()) {
                            this.destroy();
                            this.showFallback(reason);
                        }
                    }, 900);
                };
                canvas.addEventListener('webglcontextlost', onLost);
                this.renderLifecycleCleanup.push(() => canvas.removeEventListener('webglcontextlost', onLost));
            }
            try {
                const provider = await createLocalImageryProvider(C);
                if (provider) {
                    const layer = this.viewer.imageryLayers.addImageryProvider(provider);
                    styleLocalImageryLayer(layer, SHADOW_LOCAL_IMAGERY_KEY);
                    window.runtime?.LogInfo?.('[SHADOW_CESIUM] imagery: local Natural Earth II (offline)');
                }
            } catch (error) {
                window.runtime?.LogWarning?.(`[SHADOW_CESIUM] local imagery degraded: ${String(error)}`);
            }
            this.viewer.camera.setView({
                destination: C.Cartesian3.fromDegrees(15, 28, 12500000),
                orientation: { heading: 0, pitch: C.Math.toRadians(-90), roll: 0 },
            });
            this.screenHandler = new C.ScreenSpaceEventHandler(scene.canvas);
            this.screenHandler.setInputAction(movement => {
                const picked = scene.pick(movement.position);
                const selection = picked?.id?._shadowSelection;
                if (!selection) return;
                this.onSelect(selection);
                const value = selection.value;
                const lat = selection.type === 'link'
                    ? (Number(value.attacker_latitude) + Number(value.target_latitude)) / 2
                    : Number(value.latitude);
                const lon = selection.type === 'link'
                    ? (Number(value.attacker_longitude) + Number(value.target_longitude)) / 2
                    : Number(value.longitude);
                this.viewer.camera.flyTo({ destination: C.Cartesian3.fromDegrees(lon, lat, 850000), duration: 1.25 });
            }, C.ScreenSpaceEventType.LEFT_CLICK);
            this.destroyFallback();
            this.bindRenderLifecycle();
            this.sync();
            return true;
        } catch (error) {
            const message = error instanceof Error ? error.message : String(error);
            window.runtime?.LogError?.(`[SHADOW_CESIUM] ${message}`);
            this.destroy();
            this.showFallback(`Cesium-Viewer-Initialisierung fehlgeschlagen: ${message}`);
            return false;
        }
    }

    /**
     * Mount/refresh the shared 2D fallback. Idempotent: a retry only updates the
     * diagnosis text instead of stacking a second canvas.
     */
    showFallback(reason, opts = {}) {
        if (!this.host) return null;
        const tactical = opts.tactical === true || (!reason && this.preferTacticalGlobe);
        const diagnosis = tactical
            ? 'SHADOW TACTICAL GLOBE // LOCAL PROJECTION AKTIV'
            : (String(reason || '').trim() || webglUnavailableReason() || 'Cesium-3D-Initialisierung fehlgeschlagen.');
        if (!this.fallback) {
            this.fallback = new Globe2DFallback(this.host, {
                onSelect: selection => this.onSelect(selection),
                onRetry: () => this.retryViewer(),
                tacticalMode: tactical,
                labels: true,
                rotationY: -15 * Math.PI / 180,
                latitude: 28,
                scale: 1.05,
            });
        }
        this.fallback.mount(diagnosis);
        this.fallback.setScene(sceneFromShadow(this.regions, this.links));
        return this.fallback;
    }

    destroyFallback() {
        if (!this.fallback) return;
        this.fallback.destroy();
        this.fallback = null;
    }

    async retryViewer() {
        this.viewer = null;
        const ok = await this.ensureViewer(true);
        if (ok) this.destroyFallback();
        return ok;
    }

    /**
     * Stop the Cesium render loop while the SHADOW view is inactive or the
     * window is hidden (shared perf lifecycle). A display:none WebGL loop is
     * pure waste and would drag the whole shell's frame budget down.
     */
    bindRenderLifecycle() {
        this.unbindRenderLifecycle();
        const view = document.getElementById('view-shadow') || this.container;
        const stopRender = () => {
            if (this.viewer) this.viewer.useDefaultRenderLoop = false;
        };
        const startRender = () => {
            if (!this.viewer) return;
            this.viewer.useDefaultRenderLoop = true;
            this.viewer.resize();
            this.viewer.scene?.requestRender?.();
        };
        this.renderLifecycleCleanup.push(
            watchViewActivity(view, { onActive: startRender, onInactive: stopRender }),
            registerVisibilityPausable({ pause: stopRender, resume: startRender }),
        );
        if (!isViewActive(view)) stopRender();
    }

    unbindRenderLifecycle() {
        for (const unsubscribe of this.renderLifecycleCleanup.splice(0)) {
            try { unsubscribe(); } catch (_) {}
        }
    }

    sync() {
        if (!this.viewer || !window.Cesium) return;
        this.syncRegions();
        this.syncLinks();
        this.viewer.scene.requestRender();
    }

    syncRegions() {
        const C = window.Cesium;
        const active = new Set();
        for (const region of this.regions) {
            const lat = finiteCoordinate(region.latitude, -90, 90);
            const lon = finiteCoordinate(region.longitude, -180, 180);
            if (lat == null || lon == null || (lat === 0 && lon === 0)) continue;
            const id = `shadow-region:${String(region.region_id || region.region_name)}`;
            active.add(id);
            const color = C.Color.fromCssColorString(regionColor(region));
            let entity = this.regionEntities.get(id);
            if (!entity) {
                const radius = region.conflict_level === 'WAR' ? 420000 : region.conflict_level === 'ESCALATION' ? 300000 : 210000;
                entity = this.viewer.entities.add({
                    id,
                    position: C.Cartesian3.fromDegrees(lon, lat, 12000),
                    ellipse: { semiMajorAxis: radius, semiMinorAxis: radius, material: color.withAlpha(0.18), outline: true, outlineColor: color.withAlpha(0.8) },
                    point: { pixelSize: 9, color, outlineColor: C.Color.WHITE, outlineWidth: 1.5 },
                    label: {
                        text: `${region.region_name} · ${region.conflict_level}`,
                        font: '600 10px ui-monospace, Consolas, monospace', fillColor: color,
                        outlineColor: C.Color.BLACK, outlineWidth: 1, showBackground: true,
                        backgroundColor: C.Color.fromCssColorString('rgba(5,6,4,.93)'),
                        backgroundPadding: new C.Cartesian2(7, 4), pixelOffset: new C.Cartesian2(0, -17),
                        distanceDisplayCondition: new C.DistanceDisplayCondition(0, 5000000),
                    },
                });
                this.regionEntities.set(id, entity);
            }
            entity._shadowSelection = { type: 'region', value: region };
        }
        for (const [id, entity] of this.regionEntities) {
            if (!active.has(id)) { this.viewer.entities.remove(entity); this.regionEntities.delete(id); }
        }
    }

    syncLinks() {
        const C = window.Cesium;
        const active = new Set();
        for (const link of this.links) {
            const origin = { lat: finiteCoordinate(link.attacker_latitude, -90, 90), lon: finiteCoordinate(link.attacker_longitude, -180, 180) };
            const target = { lat: finiteCoordinate(link.target_latitude, -90, 90), lon: finiteCoordinate(link.target_longitude, -180, 180) };
            if (origin.lat == null || origin.lon == null || target.lat == null || target.lon == null) continue;
            const id = stableLinkID(link);
            active.add(id);
            const color = C.Color.fromCssColorString(linkColor(link));
            let entity = this.linkEntities.get(id);
            if (!entity) {
                entity = this.viewer.entities.add({
                    id,
                    polyline: {
                        positions: generateArcPositions(C, origin, target, 42, 520000), width: 3,
                        material: new C.PolylineArrowMaterialProperty(color.withAlpha(0.9)),
                        distanceDisplayCondition: new C.DistanceDisplayCondition(100000, 18000000),
                    },
                });
                this.linkEntities.set(id, entity);
            }
            entity._shadowSelection = { type: 'link', value: link };
        }
        for (const [id, entity] of this.linkEntities) {
            if (!active.has(id)) { this.viewer.entities.remove(entity); this.linkEntities.delete(id); }
        }
    }

    destroy() {
        this.stop();
        this.unbindRenderLifecycle();
        this.destroyFallback();
        if (this.screenHandler && !this.screenHandler.isDestroyed()) this.screenHandler.destroy();
        this.screenHandler = null;
        if (this.viewer && !this.viewer.isDestroyed()) this.viewer.destroy();
        this.viewer = null;
        this.regionEntities.clear();
        this.linkEntities.clear();
    }
}
