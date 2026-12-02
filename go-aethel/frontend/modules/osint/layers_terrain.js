// Terrain-style globe layers (borders, day/night terminator, regional risk
// polygons), moved verbatim from ./layers.js (repository 500-line rule). The public
// entry spreads this group into globeLayers so its key order is unchanged.
import { cachedRiskMarkers } from './state.js';
import { projectLatLon } from './projection.js';
import { drawLocalAtlasBorders } from './texture_atlas.js';

export const terrainLayerGroup = {
  borders: {
    visible: true,
    draw(ctx, cw, ch, rotY, rotX, scale) {
      drawLocalAtlasBorders(ctx, cw, ch);
    }
  },
  daynight: {
    visible: true,
    draw(ctx, cw, ch, rotY, rotX, scale) {
      const cx = cw / 2;
      const cy = ch / 2;
      const r = Math.min(cw, ch) * 0.42 * scale;
      const now = new Date();
      const utcHour = now.getUTCHours() + now.getUTCMinutes() / 60.0;
      const yearStartUTC = Date.UTC(now.getUTCFullYear(), 0, 0);
      const dayOfYear = Math.floor((now.getTime() - yearStartUTC) / 86400000);
      const fractionalYear = (2 * Math.PI / 365) * (dayOfYear - 1 + (utcHour - 12) / 24);
      const subsolarLat = (180 / Math.PI) * (
        0.006918
        - 0.399912 * Math.cos(fractionalYear)
        + 0.070257 * Math.sin(fractionalYear)
        - 0.006758 * Math.cos(2 * fractionalYear)
        + 0.000907 * Math.sin(2 * fractionalYear)
        - 0.002697 * Math.cos(3 * fractionalYear)
        + 0.00148 * Math.sin(3 * fractionalYear)
      );
      let subsolarLon = ((utcHour - 12) * 15) % 360;
      if (subsolarLon > 180) subsolarLon -= 360;
      if (subsolarLon < -180) subsolarLon += 360;
      const sun = projectLatLon(subsolarLat, subsolarLon, rotY, rotX, scale, cw, ch);
      let dx = sun.x - cx;
      let dy = sun.y - cy;
      const length = Math.hypot(dx, dy);
      if (length < 0.0001) {
        dx = 1;
        dy = 0;
      } else {
        dx /= length;
        dy /= length;
      }
      ctx.save();
      ctx.beginPath();
      ctx.arc(cx, cy, r, 0, Math.PI * 2);
      ctx.clip();
      const terminator = ctx.createLinearGradient(
        cx + dx * r, cy + dy * r,
        cx - dx * r, cy - dy * r
      );
      const sunDepth = Math.max(-1, Math.min(1, Number(sun.z2) || 0));
      const baseline = Math.max(0, -sunDepth) * 0.18;
      terminator.addColorStop(0, `rgba(2,4,18,${baseline.toFixed(3)})`);
      terminator.addColorStop(0.42, `rgba(2,4,18,${(baseline + 0.02).toFixed(3)})`);
      terminator.addColorStop(0.60, `rgba(2,4,18,${(baseline + 0.12).toFixed(3)})`);
      terminator.addColorStop(1, `rgba(2,4,18,${Math.min(0.46, baseline + 0.34).toFixed(3)})`);
      ctx.fillStyle = terminator;
      ctx.fillRect(cx - r, cy - r, r * 2, r * 2);
      ctx.restore();
    }
  },
  risks: {
    visible: true,
    draw(ctx, cw, ch, rotY, rotX, scale) {
      const cx = cw / 2;
      const cy = ch / 2;
      const globeR = Math.min(cw, ch) * 0.42 * scale;
      const riskBand = (risk) => {
        if (risk > 60) {
          return { fill: 'rgba(255,0,79,0.28)', stroke: 'rgba(255,0,79,0.72)', pin: 'rgba(255,0,79,0.55)' };
        }
        if (risk > 25) {
          return { fill: 'rgba(255,123,0,0.26)', stroke: 'rgba(255,123,0,0.70)', pin: 'rgba(255,123,0,0.52)' };
        }
        return { fill: 'rgba(57,255,20,0.22)', stroke: 'rgba(57,255,20,0.65)', pin: 'rgba(57,255,20,0.48)' };
      };

      // Primary representation: semi-transparent region polygon fill + outline.
      ctx.save();
      ctx.beginPath();
      ctx.arc(cx, cy, globeR, 0, Math.PI * 2);
      ctx.clip();
      (cachedRiskMarkers || []).forEach((m) => {
        const risk = Math.max(0, Math.min(100, Number(m.overall_risk) || 0));
        const band = riskBand(risk);
        const rings = Array.isArray(m.rings) && m.rings.length ? m.rings : (Array.isArray(m.ring) && m.ring.length >= 3 ? [m.ring] : []);
        for (const ring of rings) {
          if (!Array.isArray(ring) || ring.length < 3) continue;
          let started = false;
          let frontCount = 0;
          ctx.beginPath();
          for (let i = 0; i < ring.length; i++) {
            const lon = Number(ring[i][0]);
            const lat = Number(ring[i][1]);
            if (!Number.isFinite(lat) || !Number.isFinite(lon)) continue;
            const p = projectLatLon(lat, lon, rotY, rotX, scale, cw, ch);
            if (!p.visible) {
              // Break path when wrapping behind the globe so fill does not smear.
              if (started && frontCount >= 2) {
                ctx.closePath();
                ctx.fillStyle = band.fill;
                ctx.fill();
                ctx.strokeStyle = band.stroke;
                ctx.lineWidth = Math.max(0.8, 1.1 * scale);
                ctx.stroke();
                ctx.beginPath();
                started = false;
                frontCount = 0;
              }
              continue;
            }
            if (!started) {
              ctx.moveTo(p.x, p.y);
              started = true;
            } else {
              ctx.lineTo(p.x, p.y);
            }
            frontCount++;
          }
          if (started && frontCount >= 3) {
            ctx.closePath();
            ctx.fillStyle = band.fill;
            ctx.fill();
            ctx.strokeStyle = band.stroke;
            ctx.lineWidth = Math.max(0.8, 1.15 * scale);
            ctx.stroke();
          }
        }
      });
      ctx.restore();

      // Secondary cue: small score pin at centroid (does not replace polygon).
      (cachedRiskMarkers || []).forEach((m) => {
        if (m.lat == null || m.lon == null) return;
        const p = projectLatLon(m.lat, m.lon, rotY, rotX, scale, cw, ch);
        if (!p.visible) return;
        const risk = Math.max(0, Math.min(100, Number(m.overall_risk) || 0));
        const band = riskBand(risk);
        const rad = 2.4 + (risk / 100) * 3.2;
        ctx.save();
        ctx.beginPath();
        ctx.arc(p.x, p.y, rad, 0, Math.PI * 2);
        ctx.fillStyle = band.pin;
        ctx.fill();
        ctx.strokeStyle = band.stroke;
        ctx.lineWidth = 1;
        ctx.stroke();
        if (scale >= 1.0) {
          ctx.fillStyle = 'rgba(255,255,255,0.9)';
          ctx.font = '6px monospace';
          ctx.fillText(String(Math.round(risk)), p.x + rad + 2, p.y + 2);
        }
        ctx.restore();
      });
    }
  },
};
