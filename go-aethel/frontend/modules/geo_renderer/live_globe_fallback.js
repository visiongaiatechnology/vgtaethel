// STATUS: DIAMANT VGT SUPREME
// Global Watch live-globe wiring for the shared 2D fallback.
//
// GeoManager stays the single GEOINT coordinator; this leaf module owns the
// glue between its state (entities/links/camera/layers) and the shared
// Globe2DFallback so the manager file keeps one responsibility per section.
// The fallback must show the same data surfaces as the Cesium renderer: GEOINT
// entities + relations, the OSINT feed events and the cached regional risk
// rings — all local, no tile server involved.

import { Globe2DFallback, webglUnavailableReason } from './globe_fallback.js';
import { sceneFromGeoint } from './globe_fallback_scene.js';
import { activeFeedEvents, cachedRiskMarkers } from '../osint/state.js';

const DEG = Math.PI / 180;

export function buildFallbackScene(manager) {
  const state = manager?.sceneState || {};
  const cutoffMs = Number(window.__gwTimelineCutoffMs);
  const events = Number.isFinite(cutoffMs)
    ? (activeFeedEvents || []).filter((ev) => {
        const ts = Date.parse(ev?.timestamp || ev?.observed_at || '');
        return !Number.isFinite(ts) || ts <= cutoffMs;
      })
    : activeFeedEvents;
  return sceneFromGeoint(manager?.entities, manager?.links, {
    layers: state.layers,
    events,
    riskMarkers: cachedRiskMarkers,
    filters: state.filters,
  });
}

export function mountFallback(manager, reason) {
  if (!manager?.container) return null;
  if (!manager.fallback) {
    const camera = manager.sceneState?.camera || {};
    manager.fallback = new Globe2DFallback(manager.container, {
      onSelect: (selection) => selectFallbackItem(manager, selection),
      onRetry: () => retryCesium3D(manager, (mode) => manager.setMode(mode)),
      rotationY: -(Number(camera.lon) || 6.9603) * DEG,
      latitude: Number(camera.lat) || 50.9375,
      scale: 1.05,
    });
  }
  const diagnosis = String(reason || '').trim()
    || webglUnavailableReason()
    || 'Cesium-GEOINT-Engine konnte nicht initialisiert werden.';
  manager.fallback.mount(diagnosis);
  syncManagerFallback(manager);
  return manager.fallback;
}

export function syncManagerFallback(manager) {
  if (!manager?.fallback) return;
  manager.fallback.setScene(buildFallbackScene(manager));
}

export function selectFallbackItem(manager, selection) {
  if (!selection) return;
  const payload = selection.payload || selection;
  const value = payload.entity || payload.relation || payload.event || payload.marker || payload.value || payload;
  const rawLat = value?.position?.lat ?? value?.lat ?? value?.latitude ?? payload.lat;
  const rawLon = value?.position?.lon ?? value?.lon ?? value?.longitude ?? payload.lon;
  const latitude = Number(rawLat);
  const longitude = Number(rawLon);
  const selected = {
    id: value?.id || value?.entity_id || '',
    title: value?.label || value?.title || value?.origin_name || value?.entity_id || '2D-FALLBACK AUSWAHL',
    summary: value?.summary || value?.assessment || 'Auswahl aus dem 2D-Fallback (gleicher GEOINT-Datenbestand).',
    source: 'GEOINT · 2D-FALLBACK',
    lat: Number.isFinite(latitude) ? latitude : 0,
    lon: Number.isFinite(longitude) ? longitude : 0,
    status: 'inference',
    assessment_status: value?.assessment_status || '',
  };
  try {
    manager?.onSelectEntity?.(selected);
  } catch (error) {
    console.error('[GEO_MANAGER] fallback selection failed:', error);
  }
  if (Number.isFinite(latitude) && Number.isFinite(longitude)) {
    manager?.fallback?.setView(latitude, longitude);
  }
}

export async function retryCesium3D(manager, setMode) {
  if (!manager || manager.retrying3D) return false;
  manager.retrying3D = true;
  const previousFallback = manager.fallback;
  try {
    const ok = await setMode('CESIUM_3D');
    if (ok) {
      previousFallback?.destroy();
      manager.fallback = null;
      return true;
    }
    return false;
  } finally {
    manager.retrying3D = false;
  }
}
