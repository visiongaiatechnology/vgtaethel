// STATUS: DIAMANT VGT SUPREME
// Shared 2D fallback globe: the guaranteed non-dark surface for Cesium views.
//
// Cesium 1.122 requests a WebGL2 context; in WebView2 that request fails with
// "The browser supports WebGL, but initialization failed." when the GPU/ANGLE
// path is blocked (hardware acceleration off, driver blocklist, RDP, VM).
// Whatever the cause, a 3D view must not end as a silent black box: this module
// diagnoses the real reason, renders a functional orthographic canvas globe from
// the same region/link/entity data, shows a visible banner
// ("3D NICHT VERFÜGBAR — 2D-FALLBACK") with that reason and offers a retry.
//
// One helper, two call sites:
//   shadow_globe.js  -> sceneFromShadow()   (SHADOW command globe)
//   geo_manager.js   -> sceneFromGeoint()   (Global Watch live globe)
// Projection is the shipped single-source helper (global_watch_projection.js),
// borders are the embedded local world atlas: no CDN is involved.

import { createProjection } from '../global_watch_projection.js';
import { emptyScene, sceneSize } from './globe_fallback_scene.js';
import { webglUnavailableReason } from './globe_fallback_diagnosis.js';
import {
  FALLBACK_BORDERS_ASSET,
  loadLocalBorders,
  toScreen,
  regionRadiusPx,
  drawAtmosphere,
  drawOceanSphere,
  drawLimb,
  drawGraticule,
  drawBorders,
  drawSceneContent,
  injectFallbackStyles,
  removeFallbackStylesIfUnused,
} from './globe_fallback_render.js';
import {
  scheduleFallbackBannerLayout,
  cancelFallbackBannerLayout,
} from './globe_fallback_layout.js';

export { FALLBACK_BORDERS_ASSET, webglUnavailableReason };

export const FALLBACK_BANNER_TEXT = '3D NICHT VERFÜGBAR — 2D-FALLBACK';
export const FALLBACK_RETRY_LABEL = '3D ERNEUT VERSUCHEN';
export const FALLBACK_RETRYING_TEXT = '3D-INITIALISIERUNG LÄUFT …';
export const FALLBACK_RETRY_FAILED_TEXT = '3D-INITIALISIERUNG ERNEUT FEHLGESCHLAGEN — 2D-FALLBACK BLEIBT AKTIV.';
export const FALLBACK_ROOT_ATTRIBUTE = 'data-globe-fallback';
export const FALLBACK_BANNER_ATTRIBUTE = 'data-globe-fallback-banner';
export const FALLBACK_REASON_ATTRIBUTE = 'data-globe-fallback-reason';
export const FALLBACK_RETRY_ATTRIBUTE = 'data-globe-fallback-retry';
export const FALLBACK_STATUS_ATTRIBUTE = 'data-globe-fallback-status';

const DEG = Math.PI / 180;
const RAD = 180 / Math.PI;
const DEFAULT_ROTATION_Y = -15 * DEG;
const DEFAULT_ROTATION_X = 28 * DEG;
const MIN_SCALE = 0.55;
const MAX_SCALE = 2.6;

function finiteNumber(value, fallback) {
  const numeric = Number(value);
  return Number.isFinite(numeric) ? numeric : fallback;
}

function prefersReducedMotion() {
  try {
    return Boolean(window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches);
  } catch (_) {
    return false;
  }
}

export class Globe2DFallback {
  constructor(container, options = {}) {
    this.container = container || null;
    this.host = options.host || container || null;
    this.onRetry = typeof options.onRetry === 'function' ? options.onRetry : null;
    this.onSelect = typeof options.onSelect === 'function' ? options.onSelect : () => {};
    this.idleRotation = options.idleRotation !== false;
    this.tacticalMode = options.tacticalMode === true;
    this.sceneLabels = options.labels === true;
    this.scene = emptyScene();
    this.reason = '';
    this.rotY = finiteNumber(options.rotationY, DEFAULT_ROTATION_Y);
    this.rotX = Math.max(-Math.PI / 2, Math.min(Math.PI / 2,
      finiteNumber(options.latitude, DEFAULT_ROTATION_X * RAD) * DEG));
    this.scale = Math.max(MIN_SCALE, Math.min(MAX_SCALE, finiteNumber(options.scale, 1.05)));
    this.initialView = { rotY: this.rotY, rotX: this.rotX, scale: this.scale };
    this.mounted = false;
    this.destroyed = false;
    this.retrying = false;
    this.retryCount = 0;
    this.drawCount = 0;
    this.dragging = false;
    this.dragDistance = 0;
    this.lastPointer = { x: 0, y: 0 };
    this.borders = [];
    this.cssWidth = 0;
    this.cssHeight = 0;
    this.dpr = 1;
    this.dom = {};
    this.panelHost = null;
    this.frameLoop = 0;
    this.lastHintAt = 0;
    this.resizeObserver = null;
    this.renderPending = false;
    this.bound = {};
  }

  mount(reason = '') {
    if (this.destroyed || !this.host) return this;
    if (this.mounted) { this.setReason(reason); this.requestRender(); return this; }
    try {
      const position = window.getComputedStyle?.(this.host)?.position;
      if (!position || position === 'static') this.host.style.position = 'relative';
    } catch (_) {}
    injectFallbackStyles();

    const wrapper = document.createElement('div');
    wrapper.className = this.tacticalMode ? 'globe-fallback globe-fallback--tactical' : 'globe-fallback';
    wrapper.setAttribute(FALLBACK_ROOT_ATTRIBUTE, '2d');
    wrapper.setAttribute('role', 'region');
    wrapper.setAttribute('aria-label', this.tacticalMode ? 'Taktischer SHADOW-Globus' : '2D-Fallback-Globus');

    const canvas = document.createElement('canvas');
    canvas.className = 'globe-fallback-canvas';
    canvas.setAttribute('aria-label', 'Orthographischer 2D-Notfallglobus mit denselben Regionen und Verbindungen');
    canvas.tabIndex = 0;

    const banner = document.createElement('div');
    banner.className = 'globe-fallback-banner';
    banner.setAttribute(FALLBACK_BANNER_ATTRIBUTE, 'true');
    banner.setAttribute('role', this.tacticalMode ? 'status' : 'alert');
    const title = document.createElement('strong');
    title.textContent = this.tacticalMode ? 'TACTICAL 3D PROJECTION' : FALLBACK_BANNER_TEXT;
    const reasonText = document.createElement('span');
    reasonText.className = 'globe-fallback-reason';
    reasonText.setAttribute(FALLBACK_REASON_ATTRIBUTE, 'text');
    const retryButton = document.createElement('button');
    retryButton.type = 'button';
    retryButton.className = 'globe-fallback-retry';
    retryButton.setAttribute(FALLBACK_RETRY_ATTRIBUTE, 'true');
    retryButton.textContent = this.tacticalMode ? 'CESIUM 3D' : FALLBACK_RETRY_LABEL;
    retryButton.addEventListener('click', () => { void this.retry(); });
    const status = document.createElement('span');
    status.className = 'globe-fallback-status';
    status.setAttribute(FALLBACK_STATUS_ATTRIBUTE, 'true');
    status.setAttribute('role', 'status');
    status.setAttribute('aria-live', 'polite');
    banner.append(title, reasonText, retryButton, status);

    const hint = document.createElement('div');
    hint.className = 'globe-fallback-hint';

    wrapper.append(canvas, banner, hint);
    this.host.appendChild(wrapper);
    this.panelHost = this.host.closest?.('.shadow-panel') || null;
    this.panelHost?.classList.add('globe-fallback-panel');
    this.dom = { wrapper, canvas, ctx: canvas.getContext('2d'), banner, reasonText, retryButton, status, hint };
    this.mounted = true;
    this.setReason(reason);
    this.bindEvents();
    this.observeResize();
    this.resize();
    this.requestRender();
    this.start();
    void loadLocalBorders().then((borders) => {
      if (this.destroyed) return;
      this.borders = borders;
      this.requestRender();
    });
    return this;
  }

  setScene(scene) {
    this.scene = !scene || typeof scene !== 'object' ? emptyScene() : {
      rings: Array.isArray(scene.rings) ? scene.rings : [],
      regions: Array.isArray(scene.regions) ? scene.regions : [],
      points: Array.isArray(scene.points) ? scene.points : [],
      arcs: Array.isArray(scene.arcs) ? scene.arcs : [],
    };
    if (this.dom.wrapper) {
      const size = sceneSize(this.scene);
      this.dom.wrapper.dataset.scenePoints = String(size.points);
      this.dom.wrapper.dataset.sceneArcs = String(size.arcs);
      this.dom.wrapper.dataset.sceneRings = String(size.rings);
      this.dom.wrapper.dataset.sceneRegions = String(size.regions);
    }
    this.requestRender();
    return this;
  }

  setReason(reason = '') {
    this.reason = String(reason || 'Ursache nicht protokolliert.').trim() || 'Ursache nicht protokolliert.';
    if (this.dom.reasonText) {
      this.dom.reasonText.textContent = this.tacticalMode ? 'LOCAL VECTOR + EVIDENCE OVERLAY' : `GRUND: ${this.reason}`;
      this.dom.reasonText.title = this.reason;
    }
    if (this.dom.wrapper) {
      this.dom.wrapper.dataset.fallbackReason = this.reason;
      this.dom.wrapper.setAttribute('aria-description', this.reason);
    }
    scheduleFallbackBannerLayout(this.dom.wrapper, this.dom.banner, this.host);
    return this;
  }

  setStatus(text = '') {
    if (this.dom.status) this.dom.status.textContent = String(text || '');
    if (this.dom.wrapper) this.dom.wrapper.dataset.status = String(text || '');
    scheduleFallbackBannerLayout(this.dom.wrapper, this.dom.banner, this.host);
    return this;
  }

  setView(latitude, longitude, scale = this.scale) {
    this.rotY = -finiteNumber(longitude, 0) * DEG;
    this.rotX = Math.max(-Math.PI / 2, Math.min(Math.PI / 2, finiteNumber(latitude, 0) * DEG));
    this.scale = Math.max(MIN_SCALE, Math.min(MAX_SCALE, finiteNumber(scale, this.scale)));
    this.requestRender();
    return this;
  }

  resetView() {
    this.rotY = this.initialView.rotY;
    this.rotX = this.initialView.rotX;
    this.scale = this.initialView.scale;
    this.requestRender();
    return this;
  }

  async retry() {
    if (this.destroyed || this.retrying) return false;
    this.retrying = true;
    this.retryCount += 1;
    if (this.dom.wrapper) this.dom.wrapper.dataset.retryCount = String(this.retryCount);
    if (this.dom.retryButton) this.dom.retryButton.disabled = true;
    this.setStatus(FALLBACK_RETRYING_TEXT);
    try {
      const ok = this.onRetry ? await this.onRetry() : false;
      if (this.destroyed) return Boolean(ok);
      this.setStatus(ok ? '3D AKTIV' : FALLBACK_RETRY_FAILED_TEXT);
      return Boolean(ok);
    } catch (error) {
      if (!this.destroyed) {
        this.setStatus(`3D-INITIALISIERUNG FEHLGESCHLAGEN: ${error instanceof Error ? error.message : String(error)}`);
      }
      return false;
    } finally {
      this.retrying = false;
      if (!this.destroyed && this.dom.retryButton) this.dom.retryButton.disabled = false;
    }
  }

  start() {
    if (this.frameLoop || this.timer || this.destroyed) return;
    let lastNow = 0;
    const step = (now) => {
      this.timer = null;
      if (this.destroyed) return;
      const dt = lastNow ? Math.min(100, Math.max(0, now - lastNow)) : 16;
      lastNow = now;
      if (this.shouldAnimate()) {
        this.rotY += 0.000018 * dt;
        if (this.rotY > Math.PI) this.rotY -= Math.PI * 2;
        this.draw();
      }
      if (!this.destroyed && this.frameLoop) {
        this.frameLoop = window.requestAnimationFrame(step);
      }
    };
    this.frameLoop = window.requestAnimationFrame(step);
  }

  stop() {
    if (this.frameLoop) window.cancelAnimationFrame(this.frameLoop);
    this.frameLoop = 0;
    if (this.timer) window.clearTimeout(this.timer);
    this.timer = null;
  }

  shouldAnimate() {
    if (!this.idleRotation || this.dragging || prefersReducedMotion()) return false;
    if (typeof document !== 'undefined' && document.hidden) return false;
    return this.isVisible();
  }

  isVisible() {
    if (!this.host || !this.mounted) return false;
    if (!this.host.isConnected || this.host.clientWidth <= 20 || this.host.clientHeight <= 20) return false;
    try {
      if (this.host.closest('.hidden')) return false;
    } catch (_) {}
    return true;
  }

  requestRender() {
    if (!this.mounted || this.destroyed || this.renderPending) return;
    this.renderPending = true;
    const run = () => {
      this.renderPending = false;
      this.draw();
    };
    if (typeof window.requestAnimationFrame === 'function') window.requestAnimationFrame(run);
    else window.setTimeout(run, 16);
  }

  resize() {
    if (!this.mounted || !this.dom.canvas) return;
    const width = Math.max(1, Math.round(this.host?.clientWidth || 0));
    const height = Math.max(1, Math.round(this.host?.clientHeight || 0));
    this.dpr = Math.min(1.5, Math.max(1, Number(window.devicePixelRatio) || 1));
    this.cssWidth = width;
    this.cssHeight = height;
    const pixelWidth = Math.max(1, Math.round(width * this.dpr));
    const pixelHeight = Math.max(1, Math.round(height * this.dpr));
    if (this.dom.canvas.width !== pixelWidth) this.dom.canvas.width = pixelWidth;
    if (this.dom.canvas.height !== pixelHeight) this.dom.canvas.height = pixelHeight;
    if (this.dom.wrapper) this.dom.wrapper.dataset.canvasPixels = `${pixelWidth}x${pixelHeight}`;
    scheduleFallbackBannerLayout(this.dom.wrapper, this.dom.banner, this.host);
    this.requestRender();
  }

  observeResize() {
    if (typeof ResizeObserver === 'function' && this.host) {
      this.resizeObserver = new ResizeObserver(() => this.resize());
      this.resizeObserver.observe(this.host);
    }
    this.bound.windowResize = () => this.resize();
    window.addEventListener('resize', this.bound.windowResize);
  }

  bindEvents() {
    const canvas = this.dom.canvas;
    if (!canvas) return;
    this.bound.pointerDown = (event) => {
      if (event.button != null && event.button !== 0) return;
      this.dragging = true;
      this.dragDistance = 0;
      this.lastPointer = { x: event.clientX, y: event.clientY };
      try { canvas.setPointerCapture?.(event.pointerId); } catch (_) {}
      canvas.focus?.();
      event.preventDefault?.();
    };
    this.bound.pointerMove = (event) => {
      if (!this.dragging) return;
      const deltaX = event.clientX - this.lastPointer.x;
      const deltaY = event.clientY - this.lastPointer.y;
      this.lastPointer = { x: event.clientX, y: event.clientY };
      this.dragDistance += Math.abs(deltaX) + Math.abs(deltaY);
      this.rotY += deltaX * 0.0055;
      this.rotX = Math.max(-Math.PI / 2, Math.min(Math.PI / 2, this.rotX - deltaY * 0.006));
      this.requestRender();
    };
    this.bound.pointerUp = (event) => {
      if (!this.dragging) return;
      this.dragging = false;
      try { canvas.releasePointerCapture?.(event.pointerId); } catch (_) {}
      if (this.dragDistance < 6) this.handleClick(event);
    };
    this.bound.wheel = (event) => {
      this.scale = Math.max(MIN_SCALE, Math.min(MAX_SCALE, this.scale - (Number(event.deltaY) || 0) * 0.0014));
      this.requestRender();
      event.preventDefault?.();
    };
    this.bound.keyDown = (event) => {
      let handled = true;
      switch (event.key) {
        case 'ArrowLeft': this.rotY -= 0.12; break;
        case 'ArrowRight': this.rotY += 0.12; break;
        case 'ArrowUp': this.rotX = Math.min(Math.PI / 2, this.rotX + 5 * DEG); break;
        case 'ArrowDown': this.rotX = Math.max(-Math.PI / 2, this.rotX - 5 * DEG); break;
        case '+': case '=': this.scale = Math.max(MIN_SCALE, this.scale * 1.1); break;
        case '-': case '_': this.scale = Math.min(MAX_SCALE, this.scale / 1.1); break;
        case 'Home': case 'r': case 'R': this.resetView(); break;
        default: handled = false;
      }
      if (handled) {
        this.requestRender();
        event.preventDefault?.();
      }
    };
    canvas.addEventListener('pointerdown', this.bound.pointerDown);
    canvas.addEventListener('pointermove', this.bound.pointerMove);
    canvas.addEventListener('pointerup', this.bound.pointerUp);
    canvas.addEventListener('pointercancel', this.bound.pointerUp);
    canvas.addEventListener('wheel', this.bound.wheel, { passive: false });
    canvas.addEventListener('keydown', this.bound.keyDown);
  }

  unbindEvents() {
    const canvas = this.dom.canvas;
    if (canvas) {
      canvas.removeEventListener('pointerdown', this.bound.pointerDown);
      canvas.removeEventListener('pointermove', this.bound.pointerMove);
      canvas.removeEventListener('pointerup', this.bound.pointerUp);
      canvas.removeEventListener('pointercancel', this.bound.pointerUp);
      canvas.removeEventListener('wheel', this.bound.wheel);
      canvas.removeEventListener('keydown', this.bound.keyDown);
    }
    if (this.bound.windowResize) window.removeEventListener('resize', this.bound.windowResize);
    this.bound = {};
  }

  handleClick(event) {
    const rect = this.dom.canvas?.getBoundingClientRect?.();
    if (!rect) return;
    const hit = this.hitTest((event.clientX ?? 0) - rect.left, (event.clientY ?? 0) - rect.top);
    if (!hit) return;
    if (this.dom.wrapper) {
      this.dom.wrapper.dataset.selected = String(hit.category || hit.payload?.type || hit.payload?.kind || '');
    }
    try { this.onSelect(hit.payload); } catch (error) { console.error('[GLOBE_FALLBACK] selection handler failed:', error); }
    this.requestRender();
  }

  projection() {
    return createProjection(this.rotY, this.rotX, this.scale,
      Math.max(1, this.cssWidth), Math.max(1, this.cssHeight));
  }

  hitTest(x, y) {
    const projection = this.projection();
    const points = this.scene.points;
    for (let index = points.length - 1; index >= 0; index--) {
      const point = points[index];
      const screen = toScreen(projection, point.lat, point.lon);
      if (!screen.visible) continue;
      const limit = Math.max(9, (Number(point.radius) || 3) + 6);
      if (Math.hypot(screen.x - x, screen.y - y) <= limit) return point;
    }
    for (const region of this.scene.regions) {
      const screen = toScreen(projection, region.lat, region.lon);
      if (!screen.visible) continue;
      const limit = Math.max(10, regionRadiusPx(projection, region));
      if (Math.hypot(screen.x - x, screen.y - y) <= limit) return region;
    }
    for (const arc of this.scene.arcs) {
      for (const endpoint of [arc.from, arc.to]) {
        const screen = toScreen(projection, endpoint.lat, endpoint.lon);
        if (screen.visible && Math.hypot(screen.x - x, screen.y - y) <= 10) return arc;
      }
    }
    return null;
  }

  draw() {
    if (!this.mounted || this.destroyed) return;
    const ctx = this.dom.ctx;
    if (!ctx) return;
    const width = this.cssWidth || this.host?.clientWidth || 0;
    const height = this.cssHeight || this.host?.clientHeight || 0;
    if (width < 2 || height < 2) return;
    ctx.setTransform(this.dpr || 1, 0, 0, this.dpr || 1, 0, 0);
    ctx.clearRect(0, 0, width, height);
    const projection = this.projection();
    const now = typeof performance !== 'undefined' ? performance.now() : Date.now();
    const animate = this.idleRotation && !this.dragging && !prefersReducedMotion();
    drawAtmosphere(ctx, projection);
    ctx.save();
    drawOceanSphere(ctx, projection);
    drawGraticule(ctx, projection);
    drawBorders(ctx, projection, this.borders, this.scale, Boolean(this.scene.points.length));
    drawSceneContent(ctx, projection, this.scene, {
      animate, now, scale: this.scale, labels: this.sceneLabels,
    });
    ctx.restore();
    drawLimb(ctx, projection);
    this.drawHint();
    this.drawCount += 1;
    if (this.dom.wrapper) this.dom.wrapper.dataset.drawn = String(this.drawCount);
  }

  drawHint() {
    if (!this.dom.hint) return;
    const now = typeof performance !== 'undefined' ? performance.now() : Date.now();
    if (this.lastHintAt && now - this.lastHintAt < 250) return;
    this.lastHintAt = now;
    const size = sceneSize(this.scene);
    const view = `LON ${(-this.rotY * RAD).toFixed(1)}° · LAT ${(this.rotX * RAD).toFixed(1)}° · ZOOM ${this.scale.toFixed(2)}×`;
    this.dom.hint.textContent =
      `2D · ${size.points + size.regions} OBJEKTE · ${size.arcs} VEKTOREN · ${size.rings} RISIKOFLÄCHEN · ${view} · ZIEHEN=ROTIEREN · RAD=ZOOM`;
  }

  destroy() {
    if (this.destroyed) return;
    this.destroyed = true;
    this.stop();
    this.unbindEvents();
    cancelFallbackBannerLayout(this.dom.wrapper);
    this.resizeObserver?.disconnect?.();
    this.resizeObserver = null;
    this.dom.wrapper?.parentNode?.removeChild(this.dom.wrapper);
    this.panelHost?.classList.remove('globe-fallback-panel');
    this.panelHost = null;
    this.dom = {};
    this.mounted = false;
    removeFallbackStylesIfUnused();
  }
}
