// Diagnostics options plus the satellite, CCTV camera and regional-risk
// synchronisers, moved verbatim from ./geo_entity_renderer.js (repository
// 500-line rule). The public entry imports the options and installs the class
// methods on GeoEntityRenderer.prototype.
import { getGlyphImage, classifyEntityGlyph } from './aircraft_icons.js';
import { percentFromInteger, formatPercent } from '../osint/confidence.js';
import { cachedRiskMarkers, activeFeedEvents, cableData, citiesData, cameraData, satData, localAtlasBorders, localAtlasVersion } from '../osint/state.js';
import { isEarthquakeEvent, parseMagnitudeFromEvent, magnitudeBandColor, isVolcanoEvent } from '../osint/hazards.js';
import { generateArcPositions } from './arc_geometry.js';

export const DEFAULT_RENDER_OPTIONS = Object.freeze({
  quality: Object.freeze({
    maxVisibleEntities: 2500,
    trailPoints: 16,
    trailDensity: 2,
    entityDrawDistance: 20000000,
    labelDistance: 500000,
    relationDistance: 12000000,
  }),
  trails: true,
  relations: true,
  budgetLevel: 0,
  visibility: Object.freeze({
    riskOverlayMinAltitude: 3000000,
    satelliteMinAltitude: 400000,
    aircraftMaxAltitude: 7000000,
    vesselMaxAltitude: 4500000,
    cameraMaxAltitude: 450000,
    hazardMaxAltitude: 5500000,
    cityMaxAltitude: 2500000,
    relationMinAltitude: 120000,
    relationMaxAltitude: 16000000,
  }),
});

export const satelliteCameraRiskMethods = {
  syncSatellites(entities, layerVisibility) {
    const C = window.Cesium;
    const isVisible = layerVisibility.satellites !== false;
    const currentSatIDs = new Set();

    if (!isVisible) {
      for (const [id, ent] of this.entityMap.entries()) {
        if (id.startsWith('sat:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.entityMap.delete(id);
        }
      }
      return;
    }

    const liveSats = entities.filter(e => e.type === 'SATELLITE');
    const allSats = [...liveSats];

    satData.forEach(s => {
      const sid = `sat:${s.name}`;
      if (!allSats.some(e => e.id === sid || e.label === s.name)) {
        allSats.push({
          id: sid,
          type: 'SATELLITE',
          label: s.name,
          position: { lat: s.lat, lon: s.lon, alt: s.alt || 550000 }
        });
      }
    });

    for (const sat of allSats) {
      if (!sat.position) continue;
      const sid = sat.id.startsWith('sat:') ? sat.id : `sat:${sat.id}`;
      currentSatIDs.add(sid);

      const lat = Number(sat.position.lat);
      const lon = Number(sat.position.lon);
      const alt = Number(sat.position.alt || 500000);
      const position = C.Cartesian3.fromDegrees(lon, lat, alt);
      const selected = this.sceneState?.selectedEntity?.id === sat.id
        || this.sceneState?.selectedEntity?.id === sid
        || this.sceneState?.trackedEntityId === sat.id
        || this.sceneState?.trackedEntityId === sid;

      let cSat = this.entityMap.get(sid);

      if (!cSat) {
        const isISS = sat.label && sat.label.includes('ISS');
        const imgUri = getGlyphImage('satellite', isISS ? '#00ffaa' : '#00ff66', 36).src;

        const config = {
          id: sid,
          name: sat.label,
          position: position,
          billboard: {
            image: imgUri,
            width: isISS ? 34 : 26,
            height: isISS ? 34 : 26,
            scaleByDistance: new C.NearFarScalar(2.0e6, 1.0, 3.0e7, 0.4),
            // POINT 4 FIX: Satellites ONLY visible when zoomed OUT in space (> 1,200 km)
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, 45000000),
          },
          label: {
            show: selected,
            text: `🛰 ${sat.label} (${Math.round(alt / 1000)}km)`,
            font: 'bold 12px monospace',
            fillColor: C.Color.fromCssColorString(isISS ? '#00ffaa' : '#00ff66'),
            outlineColor: C.Color.BLACK,
            outlineWidth: 3,
            showBackground: true,
            backgroundColor: C.Color.fromCssColorString('rgba(4, 10, 24, 0.85)'),
            backgroundPadding: new C.Cartesian2(6, 3),
            style: C.LabelStyle.FILL_AND_OUTLINE,
            verticalOrigin: C.VerticalOrigin.BOTTOM,
            pixelOffset: new C.Cartesian2(0, -14),
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, 18000000),
          },
        };

        try {
          cSat = this.viewer.entities.add(config);
          cSat._aethelEntity = sat;
          sat._cesiumEntity = cSat;
          this.entityMap.set(sid, cSat);
        } catch (_) {}
      } else {
        cSat.position = position;
        if (cSat.label) cSat.label.show = selected;
        cSat._aethelEntity = sat;
      }
    }
    for (const [id, entity] of this.entityMap.entries()) {
      if (id.startsWith('sat:') && !currentSatIDs.has(id)) {
        try { this.viewer.entities.remove(entity); } catch (_) {}
        this.entityMap.delete(id);
      }
    }
  },

  syncCameras(entities, layerVisibility) {
    const C = window.Cesium;
    const maximumAltitude = Number(this.options.visibility?.cameraMaxAltitude) || 450000;
    const entityDrawDistance = Number(this.options.quality?.entityDrawDistance) || 20000000;
    const isVisible = (layerVisibility.cameras !== false) && (layerVisibility.cctv !== false);
    const currentCamIDs = new Set();

    if (!isVisible) {
      for (const [id, ent] of this.entityMap.entries()) {
        if (id.startsWith('cam:')) {
          try { this.viewer.entities.remove(ent); } catch (_) {}
          this.entityMap.delete(id);
        }
      }
      return;
    }

    const liveCams = entities.filter(e => e.type === 'CAMERA');
    const allCams = [...liveCams];

    cameraData.forEach((c, idx) => {
      const cid = `cam:static:${idx}`;
      if (!allCams.some(e => e.id === cid || e.label === c.name)) {
        allCams.push({
          id: cid,
          type: 'CAMERA',
          label: c.name,
          position: { lat: c.lat, lon: c.lon, alt: 10 },
          stream: c.stream || ''
        });
      }
    });

    for (const cam of allCams) {
      if (!cam.position) continue;
      const cid = cam.id.startsWith('cam:') ? cam.id : `cam:${cam.id}`;
      currentCamIDs.add(cid);

      const lat = Number(cam.position.lat);
      const lon = Number(cam.position.lon);
      const position = C.Cartesian3.fromDegrees(lon, lat, 15);

      let cCam = this.entityMap.get(cid);

      if (!cCam) {
        const imgUri = getGlyphImage('camera', '#ffff00', 36).src;
        const config = {
          id: cid,
          name: cam.label,
          position: position,
          billboard: {
            image: imgUri,
            width: 26,
            height: 26,
            scaleByDistance: new C.NearFarScalar(5.0e3, 1.2, 6.0e6, 0.4),
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, entityDrawDistance),
          },
          label: {
            text: `📷 ${cam.label}`,
            font: 'bold 12px monospace',
            fillColor: C.Color.fromCssColorString('#ffff00'),
            outlineColor: C.Color.BLACK,
            outlineWidth: 3,
            showBackground: true,
            backgroundColor: C.Color.fromCssColorString('rgba(4, 10, 24, 0.85)'),
            backgroundPadding: new C.Cartesian2(6, 3),
            style: C.LabelStyle.FILL_AND_OUTLINE,
            verticalOrigin: C.VerticalOrigin.BOTTOM,
            pixelOffset: new C.Cartesian2(0, -12),
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, Math.min(maximumAltitude, 250000)),
          },
        };

        try {
          cCam = this.viewer.entities.add(config);
          cCam._aethelEntity = cam;
          cam._cesiumEntity = cCam;
          this.entityMap.set(cid, cCam);
        } catch (_) {}
      } else {
        cCam.position = position;
        if (cCam.billboard) cCam.billboard.distanceDisplayCondition = new C.DistanceDisplayCondition(0, entityDrawDistance);
        cCam._aethelEntity = cam;
      }
    }
    for (const [id, entity] of this.entityMap.entries()) {
      if (id.startsWith('cam:') && !currentCamIDs.has(id)) {
        try { this.viewer.entities.remove(entity); } catch (_) {}
        this.entityMap.delete(id);
      }
    }
  },

  syncRegionalRisks(layerVisibility) {
    const C = window.Cesium;
    const isVisible = layerVisibility.risks !== false;
    const currentRiskIDs = new Set();

    if (!isVisible) {
      for (const ent of this.riskEntityMap.values()) {
        try { this.viewer.entities.remove(ent); } catch (_) {}
      }
      this.riskEntityMap.clear();
      return;
    }

    const markers = cachedRiskMarkers || [];
    for (const m of markers) {
      const riskId = `risk:${m.id || m.name || m.lat + '_' + m.lon}`;
      currentRiskIDs.add(riskId);

      const risk = Math.max(0, Math.min(100, Number(m.overall_risk) || 0));
      const hexColor = risk > 60 ? '#ff004f' : risk > 25 ? '#ff7b00' : '#34d399';
      const cColor = C.Color.fromCssColorString(hexColor);

      let cRisk = this.riskEntityMap.get(riskId);

      if (!cRisk) {
        const config = {
          id: riskId,
          name: `${m.name || m.id} (Risk: ${Math.round(risk)}%)`,
        };

        if (m.lat != null && m.lon != null) {
          config.position = C.Cartesian3.fromDegrees(Number(m.lon), Number(m.lat), 15000);
          config.point = {
            pixelSize: 10,
            color: cColor,
            outlineColor: C.Color.WHITE,
            outlineWidth: 2,
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, 18000000),
          };
          config.label = {
            text: `RISK · ${m.name || m.id} · ${Math.round(risk)}%`,
            font: '600 10px ui-monospace, SFMono-Regular, Consolas, monospace',
            fillColor: cColor,
            outlineColor: C.Color.BLACK,
            outlineWidth: 1,
            showBackground: true,
            backgroundColor: C.Color.fromCssColorString('rgba(3, 8, 14, 0.92)'),
            backgroundPadding: new C.Cartesian2(7, 4),
            style: C.LabelStyle.FILL_AND_OUTLINE,
            verticalOrigin: C.VerticalOrigin.BOTTOM,
            pixelOffset: new C.Cartesian2(0, -14),
            distanceDisplayCondition: new C.DistanceDisplayCondition(0, 14000000),
          };
        }

        const ringList = Array.isArray(m.rings) && m.rings.length
          ? m.rings
          : (Array.isArray(m.ring) && m.ring.length >= 3 ? [m.ring] : []);
        if (ringList.length > 0 && ringList[0].length >= 3) {
          const flatPrimary = [];
          for (const pair of ringList[0]) {
            const lon = Number(pair?.[0]);
            const lat = Number(pair?.[1]);
            if (Number.isFinite(lon) && Number.isFinite(lat)) flatPrimary.push(lon, lat);
          }
          if (flatPrimary.length >= 6) {
            config.polygon = {
              hierarchy: new C.PolygonHierarchy(C.Cartesian3.fromDegreesArray(flatPrimary)),
              height: 0,
              material: cColor.withAlpha(0.16),
              outline: true,
              outlineColor: cColor.withAlpha(0.72),
              arcType: C.ArcType.GEODESIC,
            };
          }
        } else if (m.lat != null && m.lon != null) {
          const radius = 220000 + risk * 6500;
          config.ellipse = {
            semiMajorAxis: radius,
            semiMinorAxis: radius * 0.72,
            material: cColor.withAlpha(0.12),
            outline: true,
            outlineColor: cColor.withAlpha(0.58),
          };
        }

        try {
          cRisk = this.viewer.entities.add(config);
          cRisk._aethelEntity = {
            id: riskId, type: 'REGIONAL_RISK', label: m.name || m.id || 'Regional risk',
            position: { lat: Number(m.lat), lon: Number(m.lon), alt: 15000 },
            confidence: percentFromInteger(m.confidence),
            assessment_status: m.assessment_status || (percentFromInteger(m.confidence) !== null ? 'ASSESSED' : 'UNASSESSED'),
            metadata: { assessment: m.assessment || m.driver || '' },
          };
          this.riskEntityMap.set(riskId, cRisk);
        } catch (_) {}
      } else {
        if (cRisk.point) cRisk.point.color = cColor;
        if (cRisk.label) {
          cRisk.label.text = `RISK · ${m.name || m.id} · ${Math.round(risk)}%`;
          cRisk.label.fillColor = cColor;
        }
        if (cRisk.ellipse) {
          cRisk.ellipse.material = cColor.withAlpha(0.12);
          cRisk.ellipse.outlineColor = cColor.withAlpha(0.58);
        }
      }
    }

    for (const [id, ent] of this.riskEntityMap.entries()) {
      if (!currentRiskIDs.has(id)) {
        try { this.viewer.entities.remove(ent); } catch (_) {}
        this.riskEntityMap.delete(id);
      }
    }
  },
};
