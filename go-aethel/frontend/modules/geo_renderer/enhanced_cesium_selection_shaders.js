// Entity/relation selection adapters, camera commands and sensor shader handling,
// moved verbatim from ./enhanced_cesium_renderer.js (repository 500-line rule).
// The public entry installs these class methods on the prototype after the class
// declaration; the method syntax and every body stay unchanged.
import { SENSOR_SHADERS } from './renderer_interface.js';
import { percentFromInteger } from '../osint/confidence.js';

export const rendererSelectionAndShaderMethods = {
  relationSelection(relation) {
    const latitude = (Number(relation.origin?.lat) + Number(relation.target?.lat)) / 2;
    const longitude = (Number(relation.origin?.lon) + Number(relation.target?.lon)) / 2;
    return {
      id: relation.id,
      title: `${relation.origin_name} → ${relation.target_name}`,
      summary: `${relation.action} · ${relation.assessment || 'Keine zusätzliche Bewertung.'}`,
      source: 'SHADOW OSINT',
      domain: relation.category === 'CYBER' ? 'cyber' : 'conflict',
      status: 'inference',
      assessment_status: relation.assessment_status,
      attribution_status: relation.attribution_status,
      confidence: percentFromInteger(relation.confidence),
      evidence_ids: relation.evidence_ids,
      source_ids: relation.source_ids,
      report_id: relation.report_id,
      location_precision: `${relation.origin_precision} → ${relation.target_precision}`,
      lat: Number.isFinite(latitude) ? latitude : null,
      lon: Number.isFinite(longitude) ? longitude : null,
      timestamp: relation.timestamp,
      provenance: 'shadow-evidence-adapter',
    };
  },

  entitySelection(entity) {
    const assessment = String(entity.assessment_status || 'RAW');
    return {
      id: entity.id,
      title: entity.label || entity.id,
      summary: entity.metadata?.assessment || entity.classification || 'Keine zusätzliche Bewertung.',
      source: entity.source || 'GEOINT',
      domain: String(entity.type || 'entity').toLowerCase(),
      status: ['SUPPORTED', 'ASSESSED', 'CORRELATED'].includes(assessment) ? 'inference' : assessment === 'CONFIRMED' ? 'verified' : 'raw',
      assessment_status: assessment,
      location_precision: entity.location_precision || 'UNKNOWN',
      confidence: percentFromInteger(entity.confidence),
      freshness: Number(entity.freshness || 0),
      evidence_ids: Array.isArray(entity.evidence) ? entity.evidence : [],
      source_ids: Array.isArray(entity.source_ids) ? entity.source_ids : [],
      lat: Number(entity.position?.lat),
      lon: Number(entity.position?.lon),
      altitude: Number(entity.position?.alt || 0),
      timestamp: entity.timestamp,
      track_id: ['AIRCRAFT', 'MIL_AIRCRAFT', 'VESSEL', 'SATELLITE'].includes(entity.type) ? entity.id : '',
      provenance: 'geoint-entity-bus',
      stream: entity.type === 'CAMERA' ? String(entity.stream || '') : '',
    };
  },

  focusPickedEntity(entity) {
    const lat = Number(entity?.position?.lat);
    const lon = Number(entity?.position?.lon);
    if (!Number.isFinite(lat) || !Number.isFinite(lon)) return;
    const objectAltitude = Math.max(0, Number(entity.position?.alt) || 0);
    const focusAltitude = entity.type === 'CAMERA' ? 9000
      : entity.type === 'VESSEL' ? 22000
        : entity.type === 'SATELLITE' ? Math.max(1500000, objectAltitude + 700000)
          : ['EARTHQUAKE', 'VOLCANO', 'FIRE'].includes(entity.type) ? 120000
            : ['AIRCRAFT', 'MIL_AIRCRAFT'].includes(entity.type) ? Math.max(55000, objectAltitude + 35000)
              : 65000;
    this.cameraController.flyTo(lat, lon, focusAltitude, focusAltitude < 150000 ? -42 : -68, 0, 1.2);
  },

  async ensureCesium() {
    if (window.Cesium) return true;
    return new Promise((resolve) => {
      let count = 0;
      const t = setInterval(() => {
        if (window.Cesium) {
          clearInterval(t);
          resolve(true);
        } else if (++count > 40) {
          clearInterval(t);
          resolve(false);
        }
      }, 100);
    });
  },

  startTelemetryLoop() {
    if (this.telemetryInterval) clearTimeout(this.telemetryInterval);
    const C = window.Cesium;

    const tick = () => {
      if (!this.viewer || !C) return;
      try {
        const cam = this.viewer.camera;
        const altM = cam.positionCartographic.height;
        const altKm = Math.round(altM / 1000);
        const lat = C.Math.toDegrees(cam.positionCartographic.latitude).toFixed(2);
        const lon = C.Math.toDegrees(cam.positionCartographic.longitude).toFixed(2);
        const scalePreset = this.sceneState.deriveScalePreset(altM);
        const performanceState = this.performanceController?.diagnostics() || { averageFPS: 0, budgetLevel: 0 };
        const visibleEntities = this.entityRenderer.visibleCount();
        const tileCount = Number(this.viewer.scene.globe?._surface?._tilesToRender?.length || 0);
        this.sceneState.diagnostics = { ...this.sceneState.diagnostics, averageFPS: performanceState.averageFPS, visibleEntities, tileCount, budgetLevel: performanceState.budgetLevel };

        const telemEl = document.getElementById('cesium-hud-telemetry');
        const mapCoordsEl = document.getElementById('gw-map-coords');
        const altStr = altKm >= 1 ? `${altKm.toLocaleString()} km` : `${Math.round(altM)} m`;
        if (telemEl) {
          telemEl.textContent = `LAT: ${lat}° · LON: ${lon}° · ALT: ${altStr} · SCALE: ${scalePreset} · FPS: ${performanceState.averageFPS.toFixed(0)} · VISIBLE: ${visibleEntities}/${this.entities.length} · TILES: ${tileCount} · BUDGET: ${performanceState.budgetLevel}`;
        }
        if (mapCoordsEl) mapCoordsEl.textContent = `LAT ${lat}° · LON ${lon}° · SCALE ${scalePreset} · ALT ${altStr}`;
      } catch (_) {}
      if (this.viewer) this.telemetryInterval = setTimeout(tick, document.hidden ? 5000 : 1000);
    };
    this.telemetryInterval = setTimeout(tick, 1000);
  },

  setData(regions, links, entities) {
    if (Array.isArray(entities)) {
      this.entities = entities;
    }
    this.relations = Array.isArray(links) ? links : [];
    this.entityRenderer.sync(this.entities, this.sceneState.layers, this.relations);
    this.renderGovernor?.request('data-sync');
  },

  setLayers(layerState) {
    if (layerState && typeof layerState === 'object') {
      for (const [k, v] of Object.entries(layerState)) {
        this.sceneState.setLayer(k, v);
      }
      this.entityRenderer.sync(this.entities, this.sceneState.layers, this.relations);
      this.renderGovernor?.request('layer-change');
    }
  },

  // Camera commands
  focus(lat, lon, zoomOrScale) {
    let alt = 50000;
    if (zoomOrScale) {
      const z = Number(zoomOrScale);
      alt = z > 5 ? Math.max(800, 40000000 / Math.pow(2, z)) : Math.max(2000, 3000000 / z);
    }
    this.cameraController.focus(lat, lon, alt);
  },

  flyTo(lat, lon, altitude, pitch = -35, heading = 0, duration = 2.0) {
    this.cameraController.flyTo(lat, lon, altitude, pitch, heading, duration);
  },

  focusRegion(regionKey) {
    this.cameraController.focusRegion(regionKey);
  },

  trackEntity(entityId) {
    if (!entityId) {
      this.cameraController.stopTracking();
      return;
    }
    const ent = this.entities.find(e => e.id === entityId);
    if (ent) {
      this.cameraController.track(ent);
    }
  },

  zoomIn() {
    this.cameraController.zoomIn();
  },

  zoomOut() {
    this.cameraController.zoomOut();
  },

  resetGlobe() {
    this.cameraController.resetGlobe();
  },

  async setMapProvider(providerKey, apiKey = '') {
    return this.layerManager.setMapProvider(providerKey, apiKey);
  },

  applyShader(shaderType) {
    this.activeShader = shaderType;
    this.sceneState.setSensorMode(shaderType);
    const C = window.Cesium;
    if (!this.viewer || !C) return;

    const shaderTag = document.getElementById('cesium-hud-shader');
    if (shaderTag) shaderTag.textContent = `SENSOR: ${shaderType}`;

    if (this.postProcessStage) {
      try {
        this.viewer.scene.postProcessStages.remove(this.postProcessStage);
      } catch (_) {}
      this.postProcessStage = null;
    }

    if (shaderType === SENSOR_SHADERS.NORMAL || !this.qualityProfile.sensorEffects || this.qualityProfile.postProcessingLevel === 'off' || !this.qualityProfile.postProcessing || this.budgetLevel >= 2) {
      this.renderGovernor?.request('shader-disabled');
      return;
    }

    let fragmentShader = '';
    switch (shaderType) {
      case SENSOR_SHADERS.FLIR_WHITE_HOT:
        fragmentShader = `
          uniform sampler2D colorTexture;
          varying vec2 v_textureCoordinates;
          void main() {
            vec4 color = texture2D(colorTexture, v_textureCoordinates);
            float lum = dot(color.rgb, vec3(0.299, 0.587, 0.114));
            gl_FragColor = vec4(vec3(lum * 1.35), color.a);
          }`;
        break;

      case SENSOR_SHADERS.FLIR_IRONBOW:
        fragmentShader = `
          uniform sampler2D colorTexture;
          varying vec2 v_textureCoordinates;
          void main() {
            vec4 color = texture2D(colorTexture, v_textureCoordinates);
            float lum = dot(color.rgb, vec3(0.299, 0.587, 0.114));
            vec3 iron = clamp(vec3(
              sin(lum * 3.1415 - 0.2) * 1.5,
              sin(lum * 3.1415 * 0.7) * 1.2,
              cos(lum * 3.1415 * 0.5) * 1.8
            ), 0.0, 1.0);
            gl_FragColor = vec4(iron, color.a);
          }`;
        break;

      case SENSOR_SHADERS.NVG_GREEN:
        fragmentShader = `
          uniform sampler2D colorTexture;
          varying vec2 v_textureCoordinates;
          void main() {
            vec4 color = texture2D(colorTexture, v_textureCoordinates);
            float lum = dot(color.rgb, vec3(0.299, 0.587, 0.114));
            vec3 nvg = vec3(0.1, 1.0, 0.3) * lum * 1.4;
            gl_FragColor = vec4(nvg, color.a);
          }`;
        break;

      case SENSOR_SHADERS.CRT_HUD:
        fragmentShader = `
          uniform sampler2D colorTexture;
          varying vec2 v_textureCoordinates;
          void main() {
            vec4 color = texture2D(colorTexture, v_textureCoordinates);
            float scanline = sin(v_textureCoordinates.y * 750.0) * 0.08;
            vec3 crt = color.rgb - scanline;
            crt *= vec3(0.88, 1.08, 1.15);
            gl_FragColor = vec4(crt, color.a);
          }`;
        break;
    }

    if (fragmentShader) {
      try {
        this.postProcessStage = new C.PostProcessStage({ fragmentShader });
        this.viewer.scene.postProcessStages.add(this.postProcessStage);
        this.renderGovernor?.request('shader-change');
      } catch (_) {}
    }
  },

};
