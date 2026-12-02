// STATUS: DIAMANT VGT SUPREME
// Drawing primitives for the shared 2D fallback globe.
//
// Pure projection/canvas work only: the fallback class in globe_fallback.js
// owns DOM, interaction and lifecycle. Borders come from the embedded local
// world atlas (assets/world-atlas-110m.topojson) via the same topojson decoder
// the rest of Global Watch uses — no CDN, no external tile request.

import {
  project,
  normalizeLongitude,
  clampLatitude,
} from '../global_watch_projection.js';
import { decodeWorldAtlas } from '../osint/texture_atlas.js';
import { EARTH_RADIUS_M } from './globe_fallback_scene.js';

export const FALLBACK_BORDERS_ASSET = './assets/world-atlas-110m.topojson';

const DEG = Math.PI / 180;
const RAD = 180 / Math.PI;

let localBordersCache = null;
let localBordersPromise = null;

export async function loadLocalBorders() {  if (localBordersCache) return localBordersCache;
  if (localBordersPromise) return localBordersPromise;
  localBordersPromise = (async () => {
    try {
      const url = new URL(FALLBACK_BORDERS_ASSET, document.baseURI).toString();
      const response = await fetch(url, { cache: 'force-cache' });
      if (!response.ok) throw new Error(`HTTP ${response.status}`);
      const topology = await response.json();
      localBordersCache = decodeWorldAtlas(topology);
    } catch (error) {
      window.runtime?.LogWarning?.(`[GLOBE_FALLBACK] local world atlas unavailable: ${String(error)}`);
      localBordersCache = [];
    }
    return localBordersCache;
  })();
  return localBordersPromise;
}

export function toScreen(projection, latitude, longitude) {
  return project(projection, latitude, longitude);
}

export function regionRadiusPx(projection, region) {
  const angular = Math.min(0.35, Math.abs(Number(region?.radiusM) || 0) / EARTH_RADIUS_M);
  return Math.max(3, projection.radius * Math.sin(angular));
}

export function alphaColor(color, alpha) {
  const value = String(color || '').trim();
  if (value.startsWith('rgba(') || value.startsWith('rgb(')) return value;
  if (!value.startsWith('#')) return `rgba(0,240,255,${alpha})`;
  const hex = value.length === 4
    ? value.slice(1).split('').map((part) => part + part).join('')
    : value.slice(1, 7);
  const numeric = Number.parseInt(hex, 16);
  if (!Number.isFinite(numeric)) return `rgba(0,240,255,${alpha})`;
  return `rgba(${(numeric >> 16) & 255},${(numeric >> 8) & 255},${numeric & 255},${alpha})`;
}

function toUnitVector(latitude, longitude) {
  const phi = clampLatitude(latitude) * DEG;
  const lambda = normalizeLongitude(longitude) * DEG;
  return {
    x: Math.cos(phi) * Math.sin(lambda),
    y: Math.sin(phi),
    z: Math.cos(phi) * Math.cos(lambda),
  };
}

/** Great-circle samples used to keep arcs on the orthographic sphere. */
export function arcSamples(from, to, steps) {
  const a = toUnitVector(from.lat, from.lon);
  const b = toUnitVector(to.lat, to.lon);
  const dot = Math.max(-1, Math.min(1, a.x * b.x + a.y * b.y + a.z * b.z));
  const omega = Math.acos(dot);
  const sinOmega = Math.sin(omega);
  const points = [];
  for (let index = 0; index <= steps; index++) {
    const t = index / steps;
    let x;
    let y;
    let z;
    if (sinOmega < 1e-6) {
      x = a.x + (b.x - a.x) * t;
      y = a.y + (b.y - a.y) * t;
      z = a.z + (b.z - a.z) * t;
    } else {
      const k1 = Math.sin((1 - t) * omega) / sinOmega;
      const k2 = Math.sin(t * omega) / sinOmega;
      x = a.x * k1 + b.x * k2;
      y = a.y * k1 + b.y * k2;
      z = a.z * k1 + b.z * k2;
    }
    const length = Math.hypot(x, y, z) || 1;
    x /= length;
    y /= length;
    z /= length;
    points.push({
      lat: Math.asin(Math.max(-1, Math.min(1, y))) * RAD,
      lon: normalizeLongitude(Math.atan2(x, z) * RAD),
      t,
    });
  }
  return points;
}

export function drawAtmosphere(ctx, projection) {
  const { centerX: cx, centerY: cy, radius } = projection;
  const halo = ctx.createRadialGradient(cx, cy, radius * 0.7, cx, cy, radius * 1.16);
  halo.addColorStop(0, 'rgba(32,120,190,0.18)');
  halo.addColorStop(1, 'rgba(0,0,0,0)');
  ctx.fillStyle = halo;
  ctx.beginPath();
  ctx.arc(cx, cy, radius * 1.16, 0, Math.PI * 2);
  ctx.fill();
}

export function drawOceanSphere(ctx, projection) {
  const { centerX: cx, centerY: cy, radius } = projection;
  const ocean = ctx.createRadialGradient(cx - radius * 0.22, cy - radius * 0.26, radius * 0.1, cx, cy, radius);
  ocean.addColorStop(0, '#0d3450');
  ocean.addColorStop(0.55, '#082338');
  ocean.addColorStop(1, '#03101c');
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.fillStyle = ocean;
  ctx.fill();
  ctx.clip();
}

export function drawLimb(ctx, projection) {
  const { centerX: cx, centerY: cy, radius } = projection;
  ctx.strokeStyle = 'rgba(120,205,255,0.45)';
  ctx.lineWidth = 1.2;
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.stroke();
}

export function drawGraticule(ctx, projection) {
  const { centerX: cx, centerY: cy, radius } = projection;
  ctx.save();
  ctx.strokeStyle = 'rgba(96,168,224,0.16)';
  ctx.lineWidth = 0.7;
  for (let lon = -180; lon < 180; lon += 30) {
    ctx.beginPath();
    let started = false;
    for (let lat = -80; lat <= 80; lat += 4) {
      const screen = toScreen(projection, lat, lon);
      if (!screen.visible) { started = false; continue; }
      if (!started) { ctx.moveTo(screen.x, screen.y); started = true; } else ctx.lineTo(screen.x, screen.y);
    }
    ctx.stroke();
  }
  for (let lat = -60; lat <= 60; lat += 30) {
    ctx.beginPath();
    let started = false;
    for (let lon = -180; lon <= 180; lon += 4) {
      const screen = toScreen(projection, lat, lon);
      if (!screen.visible) { started = false; continue; }
      if (!started) { ctx.moveTo(screen.x, screen.y); started = true; } else ctx.lineTo(screen.x, screen.y);
    }
    ctx.stroke();
  }
  ctx.strokeStyle = 'rgba(96,168,224,0.28)';
  ctx.beginPath();
  ctx.arc(cx, cy, radius, 0, Math.PI * 2);
  ctx.stroke();
  ctx.restore();
}

export function drawBorders(ctx, projection, borders, scale, dimmed = false) {
  if (!Array.isArray(borders) || !borders.length) return;
  ctx.save();
  ctx.strokeStyle = dimmed ? 'rgba(150,215,255,0.4)' : 'rgba(168,226,255,0.48)';
  ctx.lineWidth = Math.max(0.55, Math.min(1.1, 0.72 * (Number(scale) || 1)));
  ctx.lineJoin = 'round';
  ctx.lineCap = 'round';
  const minStep = 1.35;
  ctx.beginPath();
  for (let pIdx = 0; pIdx < borders.length; pIdx++) {
    const polygon = borders[pIdx];
    for (let rIdx = 0; rIdx < polygon.length; rIdx++) {
      const ring = polygon[rIdx];
      if (!Array.isArray(ring) || ring.length < 2) continue;
      let started = false;
      let lastX = -9999;
      let lastY = -9999;
      const lastIndex = ring.length - 1;
      for (let cIdx = 0; cIdx < ring.length; cIdx++) {
        const coordinate = ring[cIdx];
        if (!Array.isArray(coordinate) || coordinate.length < 2) { started = false; continue; }
        const lon = Number(coordinate[0]);
        const lat = Number(coordinate[1]);
        if (!Number.isFinite(lon) || !Number.isFinite(lat)) { started = false; continue; }
        const screen = toScreen(projection, lat, lon);
        if (!screen.visible) { started = false; continue; }
        if (!started) {
          ctx.moveTo(screen.x, screen.y);
          lastX = screen.x;
          lastY = screen.y;
          started = true;
        } else if (cIdx === lastIndex || Math.abs(screen.x - lastX) + Math.abs(screen.y - lastY) >= minStep) {
          ctx.lineTo(screen.x, screen.y);
          lastX = screen.x;
          lastY = screen.y;
        }
      }
    }
  }
  ctx.stroke();
  ctx.restore();
}

function drawRiskRings(ctx, projection, rings) {
  for (const ring of rings) {
    const coordinates = Array.isArray(ring?.coordinates) ? ring.coordinates : [];
    ctx.beginPath();
    let started = false;
    for (const coordinate of coordinates) {
      const screen = toScreen(projection, coordinate[1], coordinate[0]);
      if (!screen.visible) {
        if (started) { ctx.stroke(); ctx.beginPath(); started = false; }
        continue;
      }
      if (!started) { ctx.moveTo(screen.x, screen.y); started = true; } else ctx.lineTo(screen.x, screen.y);
    }
    if (!started) continue;
    ctx.closePath();
    ctx.fillStyle = ring.fill || 'rgba(255,0,79,0.2)';
    ctx.fill();
    ctx.strokeStyle = ring.stroke || 'rgba(255,0,79,0.7)';
    ctx.lineWidth = 1;
    ctx.stroke();
  }
}

function drawRegions(ctx, projection, regions, animate, now, scale) {
  for (const region of regions) {
    const screen = toScreen(projection, region.lat, region.lon);
    if (!screen.visible) continue;
    const baseRadius = regionRadiusPx(projection, region);
    const pulse = animate ? 1 + 0.08 * Math.sin(now / 420) : 1;
    ctx.beginPath();
    ctx.arc(screen.x, screen.y, baseRadius * pulse, 0, Math.PI * 2);
    ctx.fillStyle = alphaColor(region.color || '#38c878', 0.2);
    ctx.fill();
    ctx.strokeStyle = alphaColor(region.color || '#38c878', 0.85);
    ctx.lineWidth = Math.max(1, 1.2 * scale);
    ctx.stroke();
    ctx.fillStyle = region.color || '#38c878';
    ctx.beginPath();
    ctx.arc(screen.x, screen.y, Math.max(2, 2.4 * scale), 0, Math.PI * 2);
    ctx.fill();
    if (region.label) {
      ctx.fillStyle = 'rgba(236,246,255,0.9)';
      ctx.font = '9px ui-monospace, Consolas, monospace';
      ctx.fillText(String(region.label).slice(0, 42), screen.x + baseRadius + 4, screen.y + 3);
    }
  }
}

function drawArcs(ctx, projection, arcs) {
  for (const arc of arcs) {
    const samples = arcSamples(arc.from, arc.to, 32);
    ctx.beginPath();
    let started = false;
    let lastVisible = null;
    for (const sample of samples) {
      const screen = toScreen(projection, sample.lat, sample.lon);
      if (!screen.visible) { started = false; continue; }
      const lift = 1 + 0.05 * Math.sin(Math.PI * sample.t);
      const x = projection.centerX + (screen.x - projection.centerX) * lift;
      const y = projection.centerY + (screen.y - projection.centerY) * lift;
      if (!started) { ctx.moveTo(x, y); started = true; } else ctx.lineTo(x, y);
      lastVisible = { x, y };
    }
    if (!started) continue;
    ctx.strokeStyle = alphaColor(arc.color || '#ff4557', 0.9);
    ctx.lineWidth = Math.max(1, Number(arc.width) || 2);
    ctx.stroke();
    if (lastVisible) {
      ctx.fillStyle = arc.color || '#ff4557';
      ctx.beginPath();
      ctx.arc(lastVisible.x, lastVisible.y, 2.4, 0, Math.PI * 2);
      ctx.fill();
    }
  }
}

function drawPoints(ctx, projection, points, animate, now, scale, forceLabels) {
  const showLabels = forceLabels || (points.length <= 120 && scale >= 1.05);
  for (const point of points) {
    const screen = toScreen(projection, point.lat, point.lon);
    if (!screen.visible) continue;
    const radius = Math.max(2, Number(point.radius) || 2.8);
    const glow = animate ? 1 + 0.1 * Math.sin(now / 260 + radius) : 1;
    ctx.fillStyle = point.color || '#00f0ff';
    ctx.beginPath();
    ctx.arc(screen.x, screen.y, radius * glow, 0, Math.PI * 2);
    ctx.fill();
    if (showLabels && point.label) {
      ctx.fillStyle = 'rgba(214,236,255,0.75)';
      ctx.font = '8px ui-monospace, Consolas, monospace';
      ctx.fillText(String(point.label).slice(0, 34), screen.x + radius + 3, screen.y + 2);
    }
  }
}

/** Draw the flat scene (risk rings, regions, conflict arcs, entity/event points). */
export function drawSceneContent(ctx, projection, scene, options = {}) {
  const rings = Array.isArray(scene?.rings) ? scene.rings : [];
  const regions = Array.isArray(scene?.regions) ? scene.regions : [];
  const arcs = Array.isArray(scene?.arcs) ? scene.arcs : [];
  const points = Array.isArray(scene?.points) ? scene.points : [];
  const scale = Number(options.scale) || 1;
  const now = options.now || 0;
  const animate = options.animate === true;
  drawRiskRings(ctx, projection, rings);
  drawRegions(ctx, projection, regions, animate, now, scale);
  drawArcs(ctx, projection, arcs);
  drawPoints(ctx, projection, points, animate, now, scale, options.labels === true);
}

// The fallback styles are shipped as frontend/styles/globe_fallback.css and linked from
// index.html. Injecting a <style> element at runtime violated `style-src-elem 'self'` in the
// real CSP, so both helpers are intentionally no-ops kept for API compatibility.
export function injectFallbackStyles() {}

export function removeFallbackStylesIfUnused() {}
