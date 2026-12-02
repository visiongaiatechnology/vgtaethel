// STATUS: DIAMANT VGT SUPREME
// Module: frontend/modules/osint/texture_atlas_borders.js
// Purpose: Local TopoJSON world atlas — arc/ring decoding, atlas loading and the
//   projected country-border / graticule paths drawn on the globe. Split mechanically
//   from texture_atlas.js; the public entry stays texture_atlas.js (re-export).

import {
  localGlobeRotY,
  localGlobeRotX,
  localGlobeScale,
  localAtlasBorders, setLocalAtlasBorders,
  incrementLocalAtlasVersion, localAtlasVersion,
  projectedAtlasCache, setProjectedAtlasCache,
  projectedGridCache, setProjectedGridCache,
  earthTexReady,
  earthTexSource,
  setCountryRiskPolygons,
  cachedRiskMarkers,
} from './state.js';

const RISK_COUNTRY_ISO_MAP = Object.freeze({
  GERMANY: ['276'],
  FRANCE: ['250'],
  USA: ['840'],
  UKRAINE: ['804'],
  UK: ['826'],
  RUSSIA: ['643'],
  IRAN: ['364'],
  CHINA: ['156'],
  ISRAEL: ['376'],
  TAIWAN: ['158'],
  POLAND: ['616'],
  BALTICS: ['233', '428', '440'],
});

function splitAntimeridianRing(ring, regionID) {
  if (!Array.isArray(ring) || ring.length < 3) return [];
  const clipped = [];
  for (const pt of ring) {
    let lon = Number(pt?.[0]);
    let lat = Number(pt?.[1]);
    if (!Number.isFinite(lon) || !Number.isFinite(lat)) continue;
    lat = Math.max(-58, Math.min(75.5, lat));
    if (regionID === 'FRANCE' && (lon < -8 || lat < 40)) return [];
    clipped.push([lon, lat]);
  }
  if (clipped.length < 3) return [];
  let maxJump = 0;
  for (let i = 1; i < clipped.length; i++) {
    maxJump = Math.max(maxJump, Math.abs(clipped[i][0] - clipped[i - 1][0]));
  }
  if (maxJump <= 90) return [clipped];
  // Antimeridian wrap (e.g. Chukotka in Russia): keep the primary Eastern mainland portion cleanly.
  const eastern = clipped.filter(([lon]) => lon >= 15);
  if (eastern.length >= 12) {
    if (eastern[0][0] !== eastern[eastern.length - 1][0]) eastern.push(eastern[0]);
    return [eastern];
  }
  return [];
}

export function extractRiskCountryPolygons(topology) {
  const geometries = topology?.objects?.countries?.geometries;
  if (!Array.isArray(geometries)) return {};
  const byISO = new Map();
  for (const geom of geometries) {
    if (geom?.id != null) byISO.set(String(geom.id), geom);
  }
  const result = {};
  for (const [regionID, isoList] of Object.entries(RISK_COUNTRY_ISO_MAP)) {
    const collected = [];
    for (const iso of isoList) {
      const geom = byISO.get(iso);
      if (!geom) continue;
      const polys = geom.type === 'Polygon' ? [geom.arcs] : geom.type === 'MultiPolygon' ? geom.arcs : [];
      for (const poly of polys) {
        const outer = stitchTopoRing(topology, poly?.[0]);
        const safeRings = splitAntimeridianRing(outer, regionID);
        for (const r of safeRings) {
          if (r.length >= 6) collected.push(r);
        }
      }
    }
    collected.sort((a, b) => b.length - a.length);
    if (collected.length) result[regionID] = collected.slice(0, regionID === 'BALTICS' ? 4 : 3);
  }
  return result;
}
import { projectLatLon } from './projection.js';
import { loadEarthTexture } from './texture_atlas_earth.js';

export function decodeTopoArc(topology, arcIndex) {
    const reversed = arcIndex < 0;
    const raw = topology.arcs?.[reversed ? ~arcIndex : arcIndex];
    if (!Array.isArray(raw)) return [];
    const scale = topology.transform?.scale || [1, 1];
    const translate = topology.transform?.translate || [0, 0];
    let x = 0, y = 0;
    const points = raw.map(delta => {
        x += Number(delta[0]) || 0;
        y += Number(delta[1]) || 0;
        return [x * scale[0] + translate[0], y * scale[1] + translate[1]];
    });
    return reversed ? points.reverse() : points;
}

export function stitchTopoRing(topology, arcIndexes) {
    const points = [];
    (arcIndexes || []).forEach(index => {
        const arc = decodeTopoArc(topology, index);
        if (arc.length) points.push(...(points.length ? arc.slice(1) : arc));
    });
    return points;
}

export function decodeWorldAtlas(topology) {
    const geometries = topology?.objects?.countries?.geometries;
    if (!Array.isArray(geometries)) return [];
    const borders = [];
    geometries.forEach(geometry => {
        const polygons = geometry.type === 'Polygon' ? [geometry.arcs] : geometry.type === 'MultiPolygon' ? geometry.arcs : [];
        polygons.forEach(polygon => {
            const rings = (polygon || []).map(ring => stitchTopoRing(topology, ring)).filter(ring => ring.length > 2);
            if (rings.length) borders.push(rings);
        });
    });
    return borders;
}

export async function loadLocalWorldAtlas(requestRenderFn) {
    try {
        const response = await fetch('./assets/world-atlas-110m.topojson', {cache: 'force-cache'});
        if (!response.ok) throw new Error('atlas asset unavailable');
        const topology = await response.json();
        const borders = decodeWorldAtlas(topology);
        const countryPolys = extractRiskCountryPolygons(topology);
        setCountryRiskPolygons(countryPolys);
        if (Array.isArray(cachedRiskMarkers) && cachedRiskMarkers.length) {
          for (const m of cachedRiskMarkers) {
            const polyRings = countryPolys[String(m.region_id || '').toUpperCase()];
            if (polyRings && polyRings.length) {
              m.rings = polyRings;
              m.ring = polyRings[0];
            }
          }
        }
        setLocalAtlasBorders(borders);
        incrementLocalAtlasVersion();
        setProjectedAtlasCache(null);
        if (earthTexSource !== 'jpg') {
            void loadEarthTexture(requestRenderFn);
        } else if (requestRenderFn) {
            requestRenderFn();
        }
    } catch (error) {
        console.warn('Local World Atlas unavailable; using reduced local border fallback.', error);
        void loadEarthTexture(requestRenderFn);
    }
}

export function projectAtlasPoint(lat, lon, scale, cw, ch) {
    const p = projectLatLon(lat, lon, localGlobeRotY, localGlobeRotX, scale, cw, ch);
    return {
        x: p.x,
        y: p.y,
        front: p.visible,
    };
}

export function getProjectedAtlasPaths(cw, ch) {
    const key = [
        localAtlasVersion,
        cw,
        ch,
        localGlobeScale,
        localGlobeRotY,
        localGlobeRotX,
    ].join('|');
    if (projectedAtlasCache && projectedAtlasCache.key === key) return projectedAtlasCache.paths;

    const paths = [];
    localAtlasBorders.forEach(polygon => polygon.forEach(ring => {
        if (!ring || ring.length < 2) return;
        let current = [];
        for (let index = 0; index < ring.length; index++) {
            const point = projectAtlasPoint(ring[index][1], ring[index][0], localGlobeScale, cw, ch);
            if (!point.front) {
                if (current.length > 1) paths.push(current);
                current = [];
                continue;
            }
            current.push(point);
        }
        if (current.length > 1) paths.push(current);
    }));
    setProjectedAtlasCache({ key, paths });
    return paths;
}

export function getProjectedGridPaths(cw, ch) {
    const key = [cw, ch, localGlobeScale, localGlobeRotY, localGlobeRotX].join('|');
    if (projectedGridCache && projectedGridCache.key === key) return projectedGridCache.paths;
    const paths = [];
    const appendPath = (points) => {
        let current = [];
        points.forEach(([lat, lon]) => {
            const point = projectLatLon(lat, lon, localGlobeRotY, localGlobeRotX, localGlobeScale, cw, ch);
            if (!point.visible) {
                if (current.length > 1) paths.push(current);
                current = [];
                return;
            }
            current.push(point);
        });
        if (current.length > 1) paths.push(current);
    };
    for (let lon = -180; lon < 180; lon += 30) {
        const points = [];
        for (let lat = -80; lat <= 80; lat += 4) points.push([lat, lon]);
        appendPath(points);
    }
    for (let lat = -60; lat <= 60; lat += 30) {
        const points = [];
        for (let lon = -180; lon <= 180; lon += 4) points.push([lat, lon]);
        appendPath(points);
    }
    setProjectedGridCache({ key, paths });
    return paths;
}

export function drawLocalAtlasBorders(ctx, cw, ch) {
    if (!localAtlasBorders.length) return false;
    const r = Math.min(cw, ch) * 0.42 * localGlobeScale;
    const cx = cw / 2;
    const cy = ch / 2;
    const textured = earthTexReady;
    ctx.save();
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.clip();
    const projectedPaths = getProjectedAtlasPaths(cw, ch);
    if (textured) {
        ctx.strokeStyle = 'rgba(200, 240, 255, 0.42)';
        ctx.lineWidth = Math.max(0.5, Math.min(1.05, 0.75 * localGlobeScale));
        ctx.lineJoin = 'round';
        ctx.lineCap = 'round';
        ctx.beginPath();
        projectedPaths.forEach(path => {
            ctx.moveTo(path[0].x, path[0].y);
            for (let index = 1; index < path.length; index++) ctx.lineTo(path[index].x, path[index].y);
        });
        ctx.stroke();
        ctx.restore();
        return true;
    }
    ctx.fillStyle = 'rgba(0, 140, 190, 0.14)';
    ctx.strokeStyle = 'rgba(0, 230, 255, 0.55)';
    ctx.lineWidth = Math.max(0.65, Math.min(1.2, 0.85 * localGlobeScale));
    ctx.lineJoin = 'round';
    ctx.lineCap = 'round';

    ctx.beginPath();
    projectedPaths.forEach(path => {
        ctx.moveTo(path[0].x, path[0].y);
        for (let index = 1; index < path.length; index++) ctx.lineTo(path[index].x, path[index].y);
    });
    ctx.stroke();

    localAtlasBorders.forEach(polygon => polygon.forEach(ring => {
        let allFront = true;
        const pts = [];
        for (let i = 0; i < ring.length; i++) {
            const point = projectAtlasPoint(ring[i][1], ring[i][0], localGlobeScale, cw, ch);
            if (!point.front) {
                allFront = false;
                break;
            }
            pts.push(point);
        }
        if (!allFront || pts.length < 3) return;
        ctx.beginPath();
        ctx.moveTo(pts[0].x, pts[0].y);
        for (let i = 1; i < pts.length; i++) ctx.lineTo(pts[i].x, pts[i].y);
        ctx.closePath();
        ctx.fill();
    }));
    ctx.restore();
    return true;
}
