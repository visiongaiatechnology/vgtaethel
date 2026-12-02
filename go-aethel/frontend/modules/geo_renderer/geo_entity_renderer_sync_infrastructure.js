// View/scene root, arc, infrastructure and teardown methods, moved verbatim
// from ./geo_entity_renderer.js (repository 500-line rule). The public entry
// installs these class methods on GeoEntityRenderer.prototype.
import { getGlyphImage, classifyEntityGlyph } from './aircraft_icons.js';
import { percentFromInteger, formatPercent } from '../osint/confidence.js';
import { cachedRiskMarkers, activeFeedEvents, cableData, citiesData, cameraData, satData, localAtlasBorders, localAtlasVersion } from '../osint/state.js';
import { isEarthquakeEvent, parseMagnitudeFromEvent, magnitudeBandColor, isVolcanoEvent } from '../osint/hazards.js';
import { generateArcPositions } from './arc_geometry.js';
import { DEFAULT_RENDER_OPTIONS } from './geo_entity_renderer_satellite_camera_risk.js';

export const syncInfrastructureMethods = {
  setViewer(viewer) {
    this.viewer = viewer;
    this.clear();
  },

  sync(entities = [], layerVisibility = {}, relations = []) {
    if (!this.viewer || !window.Cesium) return;

    const filters = this.sceneState?.filters || {};
    const typeFilter = new Set(Array.isArray(filters.entityTypes) ? filters.entityTypes : []);
    const minimumConfidence = Math.max(0, Math.min(100, Number(filters.minimumConfidence) || 0));
    const cutoff = Date.now() - Math.max(1, Math.min(168, Number(this.sceneState?.timeWindowHours) || 72)) * 3600000;
    const quality = this.options.quality || DEFAULT_RENDER_OPTIONS.quality;
    const budgetFactor = [1, 0.72, 0.48, 0.28][this.options.budgetLevel] || 1;
    const maximum = Math.max(100, Math.round((Number(quality.maxVisibleEntities) || 2500) * budgetFactor));
    const timelineCutoff = Number(window.__gwTimelineCutoffMs);
    const eligibleEntities = entities
      .filter(entity => entity && entity.id && entity.position)
      .filter(entity => typeFilter.size === 0 || typeFilter.has(String(entity.type)))
      .filter(entity => Number(entity.confidence || 0) >= minimumConfidence)
      .filter(entity => {
        const timestamp = Date.parse(entity.timestamp || entity.updated_at || '');
        if (Number.isFinite(timestamp) && timestamp < cutoff) return false;
        if (Number.isFinite(timelineCutoff) && Number.isFinite(timestamp) && timestamp > timelineCutoff) return false;
        return true;
      })
      .sort((left, right) => Number(right.confidence || 0) - Number(left.confidence || 0));
    const visibleEntities = eligibleEntities.filter(entity => entity.type !== 'SATELLITE').slice(0, maximum);
    const visibleSatellites = eligibleEntities
      .filter(entity => entity.type === 'SATELLITE')
      .sort((left, right) => String(left.id).localeCompare(String(right.id)))
      .slice(0, maximum);

    // 1. Dynamic Live Entities (Aircraft, Mil, Vessels, Live Fires)
    this.syncGeoEntities(visibleEntities, layerVisibility);

    // 2. Satellites (Orbit tracks & space vehicles with space-only LOD)
    this.syncSatellites(visibleSatellites, layerVisibility);

    // 3. CCTV Surveillance Cameras (Static & Live mesh)
    this.syncCameras(visibleEntities, layerVisibility);

    // 4. AI Regional Risk Polygons & Centroid Pins
    this.syncRegionalRisks(layerVisibility);

    // 5. Epistemic Intelligence Relations & Evidence Arcs
    this.syncRelations(relations || [], layerVisibility);

    // 6. Earthquakes & Volcanoes
    this.syncHazards(layerVisibility);

    // 7. Submarine Undersea Cables & Strategic World Cities
    this.syncInfrastructure(layerVisibility);
    this.applyCameraLOD(this.viewer.camera?.positionCartographic?.height ?? this.cameraHeightM);
  },

  generateArc(Cesium, p1, p2, numPoints = 30, maxAltM = 450000) {
    return generateArcPositions(Cesium, p1, p2, numPoints, maxAltM);
  },

  syncInfrastructure(layerVisibility) {
    const C = window.Cesium;
    const cityMaximumAltitude = Number(this.options.visibility?.cityMaxAltitude) || 2500000;

    // Self-hosted country outlines remain independent from the imagery provider.
    const bordersVisible = layerVisibility.borders !== false;
    if (bordersVisible && this.borderAtlasVersion !== localAtlasVersion && Array.isArray(localAtlasBorders) && localAtlasBorders.length) {
      for (const [id, ent] of this.infraEntityMap.entries()) {
        if (id.startsWith('infra:border:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.infraEntityMap.delete(id);
        }
      }
      let borderIndex = 0;
      localAtlasBorders.forEach(polygon => polygon.forEach(ring => {
        if (!Array.isArray(ring) || ring.length < 2) return;
        const coordinates = [];
        ring.forEach(point => {
          const lon = Number(point?.[0]);
          const lat = Number(point?.[1]);
          if (Number.isFinite(lon) && Number.isFinite(lat)) coordinates.push(lon, lat, 1400);
        });
        if (coordinates.length < 6) return;
        const borderId = `infra:border:${borderIndex++}`;
        try {
          const border = this.viewer.entities.add({
            id: borderId,
            polyline: {
              positions: C.Cartesian3.fromDegreesArrayHeights(coordinates),
              width: 1.35,
              material: C.Color.fromCssColorString('#72d9ff').withAlpha(0.68),
              arcType: C.ArcType.GEODESIC,
              distanceDisplayCondition: new C.DistanceDisplayCondition(0, 18000000),
            },
          });
          this.infraEntityMap.set(borderId, border);
        } catch (_) {}
      }));
      this.borderAtlasVersion = localAtlasVersion;
    } else if (!bordersVisible) {
      for (const [id, ent] of this.infraEntityMap.entries()) {
        if (id.startsWith('infra:border:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.infraEntityMap.delete(id);
        }
      }
      this.borderAtlasVersion = -1;
    }

    // 1. Undersea Submarine Fiber Optic Cables
    const cablesVisible = layerVisibility.cables !== false;
    const cableId = 'infra:cables';
    if (cablesVisible && !this.infraEntityMap.has(cableId) && Array.isArray(cableData)) {
      cableData.forEach((line, idx) => {
        const lineId = `infra:cable:${idx}`;
        const flat = [];
        line.forEach(pt => flat.push(Number(pt[0]), Number(pt[1])));
        try {
          const cableEnt = this.viewer.entities.add({
            id: lineId,
            polyline: {
              positions: C.Cartesian3.fromDegreesArray(flat),
              width: 2.0,
              material: C.Color.fromCssColorString('#ff00ff').withAlpha(0.65),
              distanceDisplayCondition: new C.DistanceDisplayCondition(0, 20000000),
            },
          });
          this.infraEntityMap.set(lineId, cableEnt);
        } catch (_) {}
      });
      this.infraEntityMap.set(cableId, true);
    } else if (!cablesVisible && this.infraEntityMap.has(cableId)) {
      for (const [id, ent] of this.infraEntityMap.entries()) {
        if (id.startsWith('infra:cable:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.infraEntityMap.delete(id);
        }
      }
      this.infraEntityMap.delete(cableId);
    }

    // 2. Strategic World Cities & Geopolitical Capitals
    const citiesVisible = layerVisibility.cities !== false;
    const citiesKey = 'infra:cities';
    if (citiesVisible && !this.infraEntityMap.has(citiesKey) && Array.isArray(citiesData)) {
      citiesData.forEach((city, idx) => {
        const cityId = `infra:city:${idx}`;
        try {
          const cityEnt = this.viewer.entities.add({
            id: cityId,
            name: city.name,
            position: C.Cartesian3.fromDegrees(Number(city.lon), Number(city.lat), 0),
            point: {
              pixelSize: city.isCapital ? 6 : 4.5,
              color: C.Color.fromCssColorString('#ffdc78'),
              outlineColor: C.Color.BLACK,
              outlineWidth: 1.5,
              distanceDisplayCondition: new C.DistanceDisplayCondition(0, cityMaximumAltitude),
            },
            label: {
              text: `📍 ${city.name}`,
              font: 'bold 12px sans-serif',
              fillColor: C.Color.fromCssColorString('#ffdc78'),
              outlineColor: C.Color.BLACK,
              outlineWidth: 3,
              showBackground: true,
              backgroundColor: C.Color.fromCssColorString('rgba(4, 10, 24, 0.85)'),
              backgroundPadding: new C.Cartesian2(6, 3),
              style: C.LabelStyle.FILL_AND_OUTLINE,
              verticalOrigin: C.VerticalOrigin.BOTTOM,
              pixelOffset: new C.Cartesian2(0, -10),
              distanceDisplayCondition: new C.DistanceDisplayCondition(0, Math.min(cityMaximumAltitude, city.isCapital ? 1200000 : 500000)),
            },
          });
          cityEnt._aethelEntity = {
            id: cityId, type: 'CITY', label: city.name,
            position: { lat: Number(city.lat), lon: Number(city.lon), alt: 0 },
            // A bundled reference city is not an intelligence assessment. It has no
            // confidence and must not display as "100% observed" like a live contact.
            source: 'LOCAL REFERENCE', assessment_status: 'REFERENCE', confidence: null,
          };
          this.infraEntityMap.set(cityId, cityEnt);
        } catch (_) {}
      });
      this.infraEntityMap.set(citiesKey, true);
    } else if (!citiesVisible && this.infraEntityMap.has(citiesKey)) {
      for (const [id, ent] of this.infraEntityMap.entries()) {
        if (id.startsWith('infra:city:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.infraEntityMap.delete(id);
        }
      }
      this.infraEntityMap.delete(citiesKey);
    }
  },

  clear() {
    if (this.viewer) {
      for (const cEnt of this.entityMap.values()) {
        try { this.viewer.entities.remove(cEnt); } catch (_) {}
      }
      for (const cEnt of this.riskEntityMap.values()) {
        try { this.viewer.entities.remove(cEnt); } catch (_) {}
      }
      for (const cEnt of this.hazardEntityMap.values()) {
        try { this.viewer.entities.remove(cEnt); } catch (_) {}
      }
      for (const cEnt of this.infraEntityMap.values()) {
        if (cEnt && typeof cEnt === 'object') {
          try { this.viewer.entities.remove(cEnt); } catch (_) {}
        }
      }
      for (const cEnt of this.relationEntityMap.values()) {
        try { this.viewer.entities.remove(cEnt); } catch (_) {}
      }
    }
    this.entityMap.clear();
    this.riskEntityMap.clear();
    this.hazardEntityMap.clear();
    this.infraEntityMap.clear();
    this.relationEntityMap.clear();
  },

};
