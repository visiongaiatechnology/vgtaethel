// STATUS: DIAMANT VGT SUPREME
// Local-only imagery layer manager for the Cesium 3D globe.
//
// Every provider an operator can select maps to the Natural Earth II tileset
// that ships inside the binary (see local_imagery.js). There is no ArcGIS,
// CARTO, Bing/Ion or Google tile request: Aethel must stay usable fully offline.
// Provider selection only changes the tone grade, never the data source.

import { MAP_PROVIDERS } from './geo_scene_state.js';
import {
  createLocalImageryProvider,
  createSameOriginHighResProvider,
  styleLocalImageryLayer,
  LOCAL_IMAGERY_LABEL,
} from './local_imagery.js';

export class GeoLayerManager {
  constructor(viewer, sceneState) {
    this.viewer = viewer;
    this.sceneState = sceneState;
    this.activeImageryLayer = null;
    this.highResImageryLayer = null;
    this.terrainProvider = null;
    this.qualityProfile = null;
  }

  setViewer(viewer) {
    this.viewer = viewer;
  }

  applyQualityProfile(profile, maximumNetworkRequests = 24) {
    if (!profile || !window.Cesium) return;
    this.qualityProfile = profile;
    const C = window.Cesium;
    const requestLimit = Math.max(4, Math.min(64, Math.round(Number(maximumNetworkRequests) || 24)));
    if (C.RequestScheduler) {
      C.RequestScheduler.maximumRequests = requestLimit;
      C.RequestScheduler.maximumRequestsPerServer = Math.max(2, Math.min(18, Math.ceil(requestLimit / 3)));
    }
    this.viewer?.scene?.requestRender();
  }

  removeActiveImagery() {
    if (this.highResImageryLayer && this.viewer) {
      try {
        this.viewer.imageryLayers.remove(this.highResImageryLayer, true);
      } catch (_) {}
    }
    this.highResImageryLayer = null;
    if (!this.activeImageryLayer || !this.viewer) {
      this.activeImageryLayer = null;
      return;
    }
    try {
      this.viewer.imageryLayers.remove(this.activeImageryLayer, true);
    } catch (_) {}
    this.activeImageryLayer = null;
  }

  /** Layer 0 is guaranteed embedded Natural Earth II; Layer 1 overlays high-res same-origin tiles when online. */
  async setMapProvider(providerKey = MAP_PROVIDERS.ARCGIS_SATELLITE) {
    if (!this.viewer || !window.Cesium) return false;
    const C = window.Cesium;
    const key = String(providerKey || MAP_PROVIDERS.ARCGIS_SATELLITE);
    this.removeActiveImagery();
    if (this.viewer.scene?.globe) this.viewer.scene.globe.show = true;

    try {
      const baseProvider = await createLocalImageryProvider(C);
      if (baseProvider) {
        this.activeImageryLayer = this.viewer.imageryLayers.addImageryProvider(baseProvider, 0);
        styleLocalImageryLayer(this.activeImageryLayer, key);
      }
      const highResProvider = createSameOriginHighResProvider(C, key);
      if (highResProvider) {
        this.highResImageryLayer = this.viewer.imageryLayers.addImageryProvider(highResProvider, this.activeImageryLayer ? 1 : 0);
        if (key === MAP_PROVIDERS.CARTO_DARK) {
          this.highResImageryLayer.brightness = 0.88;
          this.highResImageryLayer.contrast = 1.12;
        }
        this.sceneState.setMapProvider(key, 'LIVE');
      } else if (baseProvider) {
        this.sceneState.setMapProvider(key, 'LOCAL');
        window.runtime?.LogInfo?.(`[MAP_STACK] ${LOCAL_IMAGERY_LABEL} · provider=${key}`);
      } else {
        this.sceneState.setMapProvider(key, 'OFFLINE');
        window.runtime?.LogWarning?.('[MAP_STACK] local imagery unavailable; vector-only globe');
      }
      const hudLabel = document.getElementById('cesium-hud-provider');
      if (hudLabel) hudLabel.textContent = `PROVIDER: ${key.replace(/_/g, ' ')}`;
      this.initTerrain();
      this.viewer.scene.requestRender();
      return Boolean(baseProvider || highResProvider);
    } catch (error) {
      console.warn('[MAP_STACK] local provider init error:', error);
      this.sceneState.setMapProvider(key, 'OFFLINE');
      return false;
    }
  }

  async initTerrain() {
    if (!this.viewer || !window.Cesium) return;
    const C = window.Cesium;
    // Ellipsoid terrain keeps the 3D view stable without any terrain service.
    try {
      this.terrainProvider = new C.EllipsoidTerrainProvider();
      this.viewer.terrainProvider = this.terrainProvider;
    } catch (_) {}
  }

  destroy() {
    this.removeActiveImagery();
    this.terrainProvider = null;
  }
}
