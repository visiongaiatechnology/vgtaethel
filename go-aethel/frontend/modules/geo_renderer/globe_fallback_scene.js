// STATUS: DIAMANT VGT SUPREME
// Pure scene adapters for the 2D fallback globe.
//
// This module has no DOM, no canvas and no Cesium reference: it turns the
// SHADOW command surface and the Global Watch GEOINT surface into the flat
// scene model drawn by geo_renderer/globe_fallback.js. Keeping it pure lets the
// Go test suite execute the shipped file directly (same pattern as
// modules/global_watch_projection.js) instead of grepping for strings.

export const SCENE_LIMITS = Object.freeze({
  points: 6000,
  arcs: 900,
  rings: 160,
  regions: 200,
});

export const ENTITY_COLORS = Object.freeze({
  AIRCRAFT: '#00d2ff',
  MIL_AIRCRAFT: '#ffaa00',
  VESSEL: '#39ffd5',
  SATELLITE: '#00ff66',
  CAMERA: '#ffff00',
  FIRE: '#ff5a1f',
  EARTHQUAKE: '#ff9a3c',
  VOLCANO: '#f43f5e',
  CONFLICT: '#ff4557',
  CYBER: '#b84dff',
  MILITARY_INSTALLATION: '#ff7a2f',
  INFRASTRUCTURE: '#8ab4ff',
  DEFAULT: '#00f0ff',
});

export const DOMAIN_COLORS = Object.freeze({
  geo: '#39ff14',
  cyber: '#ff004f',
  economic: '#ff7b00',
  humanitarian: '#9d4edd',
  conflict: '#ff4557',
  space: '#00ff66',
  default: '#00f0ff',
});

const ENTITY_LAYER = Object.freeze({
  AIRCRAFT: 'aircraft',
  MIL_AIRCRAFT: 'military',
  VESSEL: 'vessels',
  SATELLITE: 'satellites',
  CAMERA: 'cameras',
  FIRE: 'fires',
  EARTHQUAKE: 'earthquakes',
  VOLCANO: 'volcanoes',
  CONFLICT: 'news',
  CYBER: 'news',
  INFRASTRUCTURE: 'news',
});

const EARTH_RADIUS_M = 6371000;

export function finiteCoordinate(value, minimum, maximum) {
  const numeric = Number(value);
  if (!Number.isFinite(numeric) || numeric < minimum || numeric > maximum) return null;
  return numeric;
}

function coordinatePair(latitude, longitude) {
  const lat = finiteCoordinate(latitude, -90, 90);
  const lon = finiteCoordinate(longitude, -180, 180);
  if (lat == null || lon == null || (lat === 0 && lon === 0)) return null;
  return { lat, lon };
}

export function emptyScene() {
  return { rings: [], regions: [], points: [], arcs: [] };
}

export function sceneSize(scene) {
  const value = scene && typeof scene === 'object' ? scene : emptyScene();
  return {
    rings: Array.isArray(value.rings) ? value.rings.length : 0,
    regions: Array.isArray(value.regions) ? value.regions.length : 0,
    points: Array.isArray(value.points) ? value.points.length : 0,
    arcs: Array.isArray(value.arcs) ? value.arcs.length : 0,
  };
}

export function conflictColor(level) {
  if (level === 'WAR') return '#ff244d';
  if (level === 'ESCALATION') return '#ff7a2f';
  if (level === 'TENSION') return '#e6c84c';
  return '#38c878';
}

export function conflictRadiusMeters(level) {
  if (level === 'WAR') return 420000;
  if (level === 'ESCALATION') return 300000;
  return 210000;
}

export function linkActionColor(action) {
  const value = String(action || '');
  if (value.includes('CYBER')) return '#b84dff';
  if (value === 'MILITARY_SUPPORT') return '#55beff';
  return '#ff4557';
}

export function riskBandColor(risk) {
  const value = Math.max(0, Math.min(100, Number(risk) || 0));
  if (value > 60) return { fill: 'rgba(255,0,79,0.22)', stroke: 'rgba(255,0,79,0.75)' };
  if (value > 25) return { fill: 'rgba(255,123,0,0.2)', stroke: 'rgba(255,123,0,0.7)' };
  return { fill: 'rgba(57,255,20,0.16)', stroke: 'rgba(57,255,20,0.65)' };
}

export function entityColor(type) {
  return ENTITY_COLORS[String(type || '').toUpperCase()] || ENTITY_COLORS.DEFAULT;
}

export function entityLayer(type) {
  return ENTITY_LAYER[String(type || '').toUpperCase()] || '';
}

export function eventDomainColor(domain) {
  return DOMAIN_COLORS[String(domain || '').toLowerCase()] || DOMAIN_COLORS.default;
}

function entityRadius(type) {
  const value = String(type || '').toUpperCase();
  if (value === 'MIL_AIRCRAFT' || value === 'MILITARY_INSTALLATION') return 4.2;
  if (value === 'SATELLITE' || value === 'VESSEL') return 3.2;
  if (value === 'FIRE' || value === 'EARTHQUAKE' || value === 'VOLCANO') return 3.6;
  return 2.8;
}

function layerVisible(layers, name) {
  if (!layers || typeof layers !== 'object') return true;
  if (!name) return true;
  return layers[name] !== false;
}

function typeAllowed(entityTypes, type) {
  if (!Array.isArray(entityTypes) || entityTypes.length === 0) return true;
  return entityTypes.includes(String(type || '').toUpperCase());
}

/**
 * SHADOW command globe -> 2D scene. Mirrors the evidence gate of
 * ShadowCommandGlobe.setData: only evidence-bound regions/vectors are drawn.
 */
export function sceneFromShadow(regions, links) {
  const scene = emptyScene();
  const list = Array.isArray(regions) ? regions : [];
  for (const region of list) {
    if (scene.regions.length >= SCENE_LIMITS.regions) break;
    if (!Array.isArray(region?.evidence_ids) || region.evidence_ids.length === 0) continue;
    const point = coordinatePair(region.latitude, region.longitude);
    if (!point) continue;
    scene.regions.push({
      lat: point.lat,
      lon: point.lon,
      radiusM: conflictRadiusMeters(region.conflict_level),
      color: conflictColor(region.conflict_level),
      label: `${region.region_name || region.region_id || 'REGION'} · ${region.conflict_level || 'STABLE'}`,
      payload: { type: 'region', value: region },
    });
  }
  const vectors = Array.isArray(links) ? links : [];
  for (const link of vectors) {
    if (scene.arcs.length >= SCENE_LIMITS.arcs) break;
    if (!Array.isArray(link?.evidence_ids) || link.evidence_ids.length === 0) continue;
    const from = coordinatePair(link.attacker_latitude, link.attacker_longitude);
    const to = coordinatePair(link.target_latitude, link.target_longitude);
    if (!from || !to) continue;
    scene.arcs.push({
      from,
      to,
      color: linkActionColor(link.action),
      width: 2,
      payload: { type: 'link', value: link },
    });
  }
  return scene;
}

/**
 * Global Watch GEOINT -> 2D scene. `layers` is sharedSceneState.layers, so the
 * operator's layer toggles also control the fallback. `events` and
 * `riskMarkers` are the same OSINT feed / risk surfaces the Cesium entity
 * renderer draws, which keeps the fallback content-identical.
 */
export function sceneFromGeoint(entities, links, options = {}) {
  const scene = emptyScene();
  const layers = options.layers && typeof options.layers === 'object' ? options.layers : {};
  const entityTypes = Array.isArray(options.entityTypes) ? options.entityTypes : [];
  const filters = options.filters && typeof options.filters === 'object' ? options.filters : {};

  const list = Array.isArray(entities) ? entities : [];
  for (const entity of list) {
    if (scene.points.length >= SCENE_LIMITS.points) break;
    const position = entity?.position || {};
    const point = coordinatePair(position.lat, position.lon);
    if (!point) continue;
    const type = String(entity.type || '').toUpperCase();
    if (!typeAllowed(entityTypes.length ? entityTypes : filters.entityTypes, type)) continue;
    if (!layerVisible(layers, entityLayer(type))) continue;
    scene.points.push({
      lat: point.lat,
      lon: point.lon,
      color: entityColor(type),
      radius: entityRadius(type),
      label: String(entity.label || entity.id || type),
      category: type,
      payload: { kind: 'entity', entity },
    });
  }

  const relations = Array.isArray(links) ? links : [];
  for (const relation of relations) {
    if (scene.arcs.length >= SCENE_LIMITS.arcs) break;
    if (filters.relationCategories?.length && !filters.relationCategories.includes(String(relation?.category || '').toUpperCase())) continue;
    const origin = relation?.origin || {};
    const target = relation?.target || {};
    const from = coordinatePair(origin.lat, origin.lon);
    const to = coordinatePair(target.lat, target.lon);
    if (!from || !to) continue;
    const category = String(relation.category || '').toUpperCase();
    const color = category === 'CYBER' ? '#b84dff' : category === 'KINETIC' ? '#ff4557' : '#55beff';
    scene.arcs.push({ from, to, color, width: 1.6, payload: { kind: 'relation', relation } });
  }

  const events = Array.isArray(options.events) ? options.events : [];
  if (layerVisible(layers, 'news') && layerVisible(layers, 'events')) {
    for (const event of events) {
      if (scene.points.length >= SCENE_LIMITS.points) break;
      if (event?.has_geo !== true) continue;
      const point = coordinatePair(event.lat ?? event.latitude, event.lon ?? event.longitude);
      if (!point) continue;
      scene.points.push({
        lat: point.lat,
        lon: point.lon,
        color: eventDomainColor(event.domain),
        radius: 3.4,
        label: String(event.title || event.source || 'OSINT'),
        category: String(event.domain || 'news').toUpperCase(),
        payload: { kind: 'event', event },
      });
    }
  }

  const markers = Array.isArray(options.riskMarkers) ? options.riskMarkers : [];
  if (layerVisible(layers, 'risks')) {
    for (const marker of markers) {
      const markerRings = Array.isArray(marker?.rings) && marker.rings.length
        ? marker.rings
        : (Array.isArray(marker?.ring) ? [marker.ring] : []);
      const band = riskBandColor(marker?.overall_risk);
      for (const ring of markerRings) {
        if (scene.rings.length >= SCENE_LIMITS.rings * 3) break;
        if (!Array.isArray(ring) || ring.length < 3) continue;
        const coordinates = [];
        for (const pair of ring) {
          if (!Array.isArray(pair) || pair.length < 2) continue;
          const lon = finiteCoordinate(pair[0], -180, 180);
          const lat = finiteCoordinate(pair[1], -90, 90);
          if (lon == null || lat == null) continue;
          coordinates.push([lon, lat]);
        }
        if (coordinates.length < 3) continue;
        scene.rings.push({
          coordinates,
          fill: band.fill,
          stroke: band.stroke,
          payload: { kind: 'risk', marker },
        });
      }
    }
  }

  return scene;
}

export { EARTH_RADIUS_M };
