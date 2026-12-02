#!/usr/bin/env python3
"""Real WebGL-pixel proof for the Cesium 3D globe (task-36 / T1/P1d).

Why this exists
---------------
The reported symptom is "the 3D globe stays dark". A `Page.captureScreenshot` of a
headless Chrome run showed a black globe host, but a screenshot of a WebGL canvas is
not proof: a canvas created with `preserveDrawingBuffer: false` (Cesium's default)
may be blank in a capture, and the compositor path in headless can differ from the
drawing buffer. This probe therefore reads the pixels from *inside* the page, from
the actual Cesium drawing buffer:

  1. an init script (CDP `Page.addScriptToEvaluateOnNewDocument`) wraps
     `window.Cesium.Viewer` before the deferred app modules can construct one, so
     every Viewer instance the app creates is reachable from the probe;
  2. for each controlled phase it forces one synchronous `viewer.render()` and calls
     `gl.readPixels` on the real drawing buffer in the same JS task, then repeats the
     read inside Cesium's own `scene.postRender` on a real render-loop frame (so a
     "manual render only" artifact is ruled out);
  3. it records imagery layers (`scene.globe.imageryLayers`), each provider type /
     local URL, the terrain provider, camera lat/lon/height, scene flags
     (globe.show, HDR, atmosphere, skybox, tilesLoaded, renderError) and the
     drawingBuffer / context identity (WebGL2 vs WebGL1, renderer string);
  4. CDP Network events are summarised for the local `vendor/cesium/**` and
     `assets/**` files the page really requested (no CDN, no external host);
  5. a clipped host screenshot is captured as well and decoded with a small
     stdlib PNG reader, so the "screenshot is black while pixels are coloured"
     comparison is evidence, not an assumption.

It runs against the SHIPPED binary in real authenticated server mode and reuses the
isolation/auth/CDP plumbing of server_e2e.py (stdlib only, no third-party packages).

Usage
-----
    python qa_ui_harness/globe3d_pixels.py
    python qa_ui_harness/globe3d_pixels.py --label after-fix --verbose
    python qa_ui_harness/globe3d_pixels.py --skip-shadow --keep-temp

Evidence is written under go-aethel/docs/evidence/qa/globe3d/ (gitignored).
Cleanup: only the child PIDs this script started (AETHEL server, Chrome handle).
"""
from __future__ import annotations

import argparse
import base64
import json
import os
import secrets
import shutil
import struct
import sys
import tempfile
import time
import traceback
import urllib.error
import urllib.request
import zlib
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HARNESS_DIR = Path(__file__).resolve().parent
sys.path.insert(0, str(HARNESS_DIR))

import server_e2e as e2e  # noqa: E402  - stdlib-only sibling harness
from run_qa import DevTools, chrome_version, collect_console, start_chrome, stop_process  # noqa: E402

EVIDENCE_ROOT = e2e.AETHEL_DIR / "docs" / "evidence" / "qa" / "globe3d"

VERBOSE = False


def log(message: str) -> None:
    print(f"[globe3d] {message}", flush=True)


def debug(message: str) -> None:
    if VERBOSE:
        print(f"[globe3d:dbg] {message}", flush=True)


# --------------------------------------------------------------------------- JS ---
# Runs before any page script. `var Cesium = (()=>{...})()` in vendor/cesium/Cesium.js
# assigns the global through an accessor defined here, so Viewer is wrapped at
# assignment time - before the deferred ES modules (app.js) can construct one.
INIT_HOOK_JS = r"""
(() => {
  if (window.__qaGlobe3D) return;
  const state = {
    createdAt: Date.now(),
    cesiumAssignedAt: 0,
    viewerWrappedAt: 0,
    viewers: [],
    webglContexts: [],
    wrapErrors: [],
    violations: [],
    errors: [],
    unhandled: [],
    renderErrors: [],
    imageryErrors: [],
    pendingSample: null,
  };
  window.__qaGlobe3D = state;

  const describe = (error) => String((error && (error.stack || error.message)) || error).slice(0, 900);

  document.addEventListener('securitypolicyviolation', (event) => {
    if (state.violations.length < 120) {
      state.violations.push({
        directive: String(event.effectiveDirective || event.violatedDirective || ''),
        blockedURI: String(event.blockedURI || '').slice(0, 300),
        sourceFile: String(event.sourceFile || '').slice(0, 300),
        sample: String(event.sample || '').slice(0, 160),
      });
    }
  }, true);
  window.addEventListener('error', (event) => {
    if (state.errors.length < 120) state.errors.push(String((event && (event.message || event.error)) || 'error').slice(0, 400));
  });
  window.addEventListener('unhandledrejection', (event) => {
    if (state.unhandled.length < 120) state.unhandled.push(String((event && event.reason && (event.reason.message || event.reason)) || 'rejection').slice(0, 400));
  });

  const safe = function (fn, fallback) {
    try {
      const value = fn();
      return value === undefined ? (fallback === undefined ? null : fallback) : value;
    } catch (error) {
      return fallback === undefined ? null : fallback;
    }
  };

  // Read the *whole* default framebuffer once and reduce it to statistics. Must be
  // called in the same JS task as the render / inside postRender.
  const readPixels = function (entry, label) {
    const viewer = entry.viewer;
    const scene = viewer.scene;
    const canvas = scene.canvas;
    const gl = canvas.getContext('webgl2') || canvas.getContext('webgl');
    const result = { label: label, width: 0, height: 0 };
    if (!gl) { result.error = 'no WebGL context on scene.canvas'; return result; }
    if (gl.isContextLost()) { result.error = 'WebGL context lost'; return result; }
    try {
      while (gl.getError() !== gl.NO_ERROR) { /* drain stale errors */ }
      const w = gl.drawingBufferWidth;
      const h = gl.drawingBufferHeight;
      result.width = w;
      result.height = h;
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.disable(gl.SCISSOR_TEST);
      gl.finish();
      const bytes = new Uint8Array(w * h * 4);
      gl.readPixels(0, 0, w, h, gl.RGBA, gl.UNSIGNED_BYTE, bytes);
      result.glError = gl.getError();

      const gridCols = 8;
      const gridRows = 6;
      const cells = gridCols * gridRows;
      const gridCount = new Array(cells).fill(0);
      const gridTotal = new Array(cells).fill(0);
      const dominant = Object.create(null);
      let nonBlack4 = 0;
      let nonBlack8 = 0;
      let nonBlack32 = 0;
      let solidBlack = 0;
      let earthTone = 0;
      let sumR = 0;
      let sumG = 0;
      let sumB = 0;
      let maxChannel = 0;
      for (let y = 0; y < h; y++) {
        // readPixels is bottom-up; flip so the grid reads like the screenshot (top row first).
        const row = Math.min(gridRows - 1, Math.floor(((h - 1 - y) * gridRows) / h));
        for (let x = 0; x < w; x++) {
          const i = (y * w + x) * 4;
          const r = bytes[i];
          const g = bytes[i + 1];
          const b = bytes[i + 2];
          const m = r > g ? (r > b ? r : b) : (g > b ? g : b);
          sumR += r; sumG += g; sumB += b;
          if (m > maxChannel) maxChannel = m;
          const cell = row * gridCols + Math.min(gridCols - 1, Math.floor((x * gridCols) / w));
          gridTotal[cell] += 1;
          if (m > 4) nonBlack4++;
          if (m > 8) { nonBlack8++; gridCount[cell] += 1; }
          if (m > 32) nonBlack32++;
          if (m <= 2) solidBlack++;
          if (m > 8) {
            if (b > r + 12 && b >= g) earthTone++;                 // ocean / atmosphere blue
            else if (g > r + 8 && g >= b) earthTone++;             // land green
            else if (r > 90 && g > 70 && b < 110) earthTone++;     // desert / tan
          }
          const key = ((r >> 4) << 8) | ((g >> 4) << 4) | (b >> 4);
          dominant[key] = (dominant[key] || 0) + 1;
        }
      }
      const total = w * h;
      const pct = (value) => Math.round((1000 * value) / total) / 10;
      const top = Object.keys(dominant)
        .map(function (key) {
          const k = Number(key);
          const r = ((k >> 8) & 15) * 16 + 8;
          const g = ((k >> 4) & 15) * 16 + 8;
          const b = (k & 15) * 16 + 8;
          return {
            color: '#' + [r, g, b].map(function (v) { return v.toString(16).padStart(2, '0'); }).join(''),
            percent: Math.round((1000 * dominant[key]) / total) / 10,
          };
        })
        .sort(function (a, b) { return b.percent - a.percent; })
        .slice(0, 12);
      result.totalPixels = total;
      result.nonBlack4Percent = pct(nonBlack4);
      result.nonBlack8Percent = pct(nonBlack8);
      result.nonBlack32Percent = pct(nonBlack32);
      result.solidBlackPercent = pct(solidBlack);
      result.earthTonePercent = pct(earthTone);
      result.averageRGB = [Math.round(sumR / total), Math.round(sumG / total), Math.round(sumB / total)];
      result.maxChannel = maxChannel;
      result.dominantColors = top;
      result.gridNonBlack8Percent = gridCount.map(function (count, index) {
        return gridTotal[index] ? Math.round((1000 * count) / gridTotal[index]) / 10 : null;
      });
      result.gridLayout = { cols: gridCols, rows: gridRows, order: 'top-left to bottom-right, whole buffer' };
      return result;
    } catch (error) {
      result.error = describe(error);
      return result;
    }
  };

  // Metadata that does not depend on a fresh frame.
  const describeViewer = function (entry) {
    const viewer = entry.viewer;
    const scene = viewer.scene;
    const C = window.Cesium;
    const canvas = scene && scene.canvas;
    const out = {
      hostId: entry.hostId,
      hostClass: entry.hostClass,
      createdAt: entry.at,
      viewerFrames: entry.frames || 0,
      lastFrameAt: entry.lastFrameAt || 0,
      isDestroyed: safe(function () { return viewer.isDestroyed(); }),
      canvas: canvas ? safe(function () {
        const rect = canvas.getBoundingClientRect();
        const style = getComputedStyle(canvas);
        return {
          drawingBufferWidth: canvas.width,
          drawingBufferHeight: canvas.height,
          clientWidth: canvas.clientWidth,
          clientHeight: canvas.clientHeight,
          rect: { x: Math.round(rect.x), y: Math.round(rect.y), width: Math.round(rect.width), height: Math.round(rect.height) },
          style: { display: style.display, visibility: style.visibility, opacity: style.opacity },
        };
      }) : null,
      host: document.getElementById(entry.hostId) ? safe(function () {
        const host = document.getElementById(entry.hostId);
        const rect = host.getBoundingClientRect();
        return {
          present: true,
          rect: { x: Math.round(rect.x), y: Math.round(rect.y), width: Math.round(rect.width), height: Math.round(rect.height) },
          cesiumWidget: Boolean(host.querySelector('.cesium-widget')),
          globeFallback: Boolean(host.querySelector('.globe-fallback')),
          canvases: host.querySelectorAll('canvas').length,
        };
      }) : { present: false },
    };
    const gl = canvas ? (canvas.getContext('webgl2') || canvas.getContext('webgl')) : null;
    out.webgl = gl ? safe(function () {
      const debugInfo = gl.getExtension('WEBGL_debug_renderer_info');
      return {
        isWebGL2: typeof WebGL2RenderingContext !== 'undefined' && gl instanceof WebGL2RenderingContext,
        contextLost: gl.isContextLost(),
        drawingBufferWidth: gl.drawingBufferWidth,
        drawingBufferHeight: gl.drawingBufferHeight,
        version: gl.getParameter(gl.VERSION),
        vendor: gl.getParameter(gl.VENDOR),
        renderer: gl.getParameter(gl.RENDERER),
        unmaskedVendor: debugInfo ? gl.getParameter(debugInfo.UNMASKED_VENDOR_WEBGL) : null,
        unmaskedRenderer: debugInfo ? gl.getParameter(debugInfo.UNMASKED_RENDERER_WEBGL) : null,
        maxTextureSize: gl.getParameter(gl.MAX_TEXTURE_SIZE),
        extensions: (gl.getSupportedExtensions() || []).slice(0, 120),
      };
    }) : null;
    out.scene = safe(function () {
      const sceneOut = {
        mode: scene.mode,
        highDynamicRange: scene.highDynamicRange,
        backgroundColor: scene.backgroundColor && scene.backgroundColor.toCssColorString ? scene.backgroundColor.toCssColorString() : null,
        globeShow: scene.globe ? scene.globe.show : null,
        globeBaseColor: scene.globe && scene.globe.baseColor && scene.globe.baseColor.toCssColorString ? scene.globe.baseColor.toCssColorString() : null,
        globeEnableLighting: scene.globe ? scene.globe.enableLighting : null,
        globeShowGroundAtmosphere: scene.globe ? scene.globe.showGroundAtmosphere : null,
        globeAtmosphereBrightnessShift: scene.globe ? scene.globe.atmosphereBrightnessShift : null,
        globeTilesLoaded: scene.globe ? scene.globe.tilesLoaded : null,
        tilesToRender: scene.globe && scene.globe._surface && scene.globe._surface._tilesToRender ? scene.globe._surface._tilesToRender.length : null,
        skyBoxShow: scene.skyBox ? scene.skyBox.show : null,
        skyAtmosphereShow: scene.skyAtmosphere ? scene.skyAtmosphere.show : null,
        sunShow: scene.sun ? scene.sun.show : null,
        moonShow: scene.moon ? scene.moon.show : null,
        fogEnabled: scene.fog ? scene.fog.enabled : null,
        scene3DOnly: scene.scene3DOnly,
        frameNumber: scene.frameState ? scene.frameState.frameNumber : null,
        renderErrorEventObservers: scene._renderError && typeof scene._renderError.numberOfListeners === 'number' ? scene._renderError.numberOfListeners : null,
        postProcessStages: scene.postProcessStages ? safe(function () { return scene.postProcessStages.length; }) : null,
        surface: safe(function () {
          const surface = scene.globe && scene.globe._surface;
          if (!surface) return null;
          return {
            tilesToRender: surface._tilesToRender ? surface._tilesToRender.length : null,
            tileLoadQueueHigh: surface._tileLoadQueueHigh ? surface._tileLoadQueueHigh.length : null,
            tileLoadQueueMedium: surface._tileLoadQueueMedium ? surface._tileLoadQueueMedium.length : null,
            tileLoadQueueLow: surface._tileLoadQueueLow ? surface._tileLoadQueueLow.length : null,
            tileCacheSize: safe(function () { return surface._tileCache ? surface._tileCache.size : null; }),
            tileProviderReady: safe(function () { return surface.tileProvider ? surface.tileProvider.ready : null; }),
            imageryLayersUpdated: safe(function () { return surface.tileProvider ? surface.tileProvider._imageryLayersUpdatedEvent ? 'event' : 'none' : null; }),
          };
        }),
      };
      return sceneOut;
    });
    out.imagery = safe(function () {
      const collection = (scene.globe && scene.globe.imageryLayers) || viewer.imageryLayers;
      if (!collection) return { layerCount: null, layers: [], collectionPath: 'missing' };
      const layers = [];
      for (let index = 0; index < collection.length; index++) {
        const layer = collection.get(index);
        const provider = layer.imageryProvider;
        layers.push({
          index: index,
          show: layer.show,
          alpha: layer.alpha,
          brightness: layer.brightness,
          contrast: layer.contrast,
          saturation: layer.saturation,
          gamma: layer.gamma,
          providerType: provider && provider.constructor ? provider.constructor.name : String(provider),
          providerReady: safe(function () { return provider.ready; }),
          providerUrl: safe(function () { return String(provider.url || provider._url || ''); }),
          tileWidth: safe(function () { return provider.tileWidth; }),
          tileHeight: safe(function () { return provider.tileHeight; }),
          minimumLevel: safe(function () { return provider.minimumLevel; }),
          maximumLevel: safe(function () { return provider.maximumLevel; }),
          tilingScheme: safe(function () { return provider.tilingScheme && provider.tilingScheme.constructor.name; }),
          rectangle: safe(function () {
            const rect = provider.rectangle;
            return rect ? { west: rect.west, south: rect.south, east: rect.east, north: rect.north } : null;
          }),
          errorEvent: safe(function () { return provider.errorEvent ? 'present' : 'absent'; }),
        });
      }
      return { layerCount: collection.length, layers: layers, collectionPath: 'scene.globe.imageryLayers' };
    });
    out.terrain = safe(function () {
      const provider = scene.terrainProvider;
      return {
        providerType: provider && provider.constructor ? provider.constructor.name : String(provider),
        ready: safe(function () { return provider.ready; }),
        tilingScheme: safe(function () { return provider.tilingScheme && provider.tilingScheme.constructor.name; }),
      };
    });
    out.camera = safe(function () {
      const camera = viewer.camera;
      const carto = C && C.Cartographic ? C.Cartographic.fromCartesian(camera.positionWC) : null;
      return {
        latitudeDeg: carto && C ? C.Math.toDegrees(carto.latitude) : null,
        longitudeDeg: carto && C ? C.Math.toDegrees(carto.longitude) : null,
        heightM: carto ? carto.height : safe(function () { return camera.positionCartographic.height; }),
        headingDeg: C ? C.Math.toDegrees(camera.heading) : null,
        pitchDeg: C ? C.Math.toDegrees(camera.pitch) : null,
        rollDeg: C ? C.Math.toDegrees(camera.roll) : null,
      };
    });
    out.entities = safe(function () { return viewer.entities ? viewer.entities.values.length : null; });
    out.renderLoop = safe(function () {
      return { useDefaultRenderLoop: viewer.useDefaultRenderLoop, requestRenderMode: scene.requestRenderMode, targetFrameRate: viewer.targetFrameRate, resolutionScale: viewer.resolutionScale };
    });
    return out;
  };

  const rememberViewer = function (viewer, container) {
    const entry = {
      viewer: viewer,
      hostId: container && container.id ? String(container.id) : '',
      hostClass: container && container.className ? String(container.className).slice(0, 140) : '',
      at: Date.now(),
      frames: 0,
      lastFrameAt: 0,
    };
    state.viewers.push(entry);
    try {
      const scene = viewer.scene;
      // Cesium swallows render exceptions into scene._renderError (rethrowRenderErrors
      // defaults to false). Without this listener a broken scene is silently black.
      if (scene && scene._renderError && typeof scene._renderError.addEventListener === 'function') {
        entry.removeRenderError = scene._renderError.addEventListener(function (sceneArg, error) {
          if (state.renderErrors.length < 80) {
            state.renderErrors.push({
              at: Date.now(),
              message: describe(error),
              stack: String((error && error.stack) || '').slice(0, 1600),
            });
          }
        });
      }
      if (scene && scene.postRender && typeof scene.postRender.addEventListener === 'function') {
        entry.removePostRender = scene.postRender.addEventListener(function () {
          entry.frames += 1;
          entry.lastFrameAt = Date.now();
          const pending = state.pendingSample;
          if (pending && pending.hostId === entry.hostId) {
            try {
              pending.result = readPixels(entry, 'renderLoopFrame');
            } catch (error) {
              pending.error = describe(error);
            }
            try { pending.resolve(); } catch (_) { /* already resolved */ }
          }
        });
      }
    } catch (error) {
      state.wrapErrors.push('postRender: ' + describe(error));
    }
    return entry;
  };

  // Cesium's module exports are defined as getter-only properties (`{get: ...}`), so
  // `Cesium.Viewer = Wrapped` silently does nothing. The app reads `window.Cesium.Viewer`
  // through a Proxy instead: every other property is forwarded to the real namespace.
  const OriginalViewerRef = { current: null, wrapped: false };
  const WrappedViewer = function () {
    const args = Array.prototype.slice.call(arguments);
    const viewer = Reflect.construct(OriginalViewerRef.current, args);
    try { rememberViewer(viewer, args[0] || null); } catch (error) { state.wrapErrors.push('record: ' + describe(error)); }
    return viewer;
  };
  const installProxy = function (raw) {
    if (!raw) return raw;
    if (OriginalViewerRef.wrapped) return state.cesiumProxy || raw;
    const OriginalViewer = raw.Viewer;
    if (typeof OriginalViewer !== 'function') return raw;
    OriginalViewerRef.current = OriginalViewer;
    OriginalViewerRef.wrapped = true;
    WrappedViewer.prototype = OriginalViewer.prototype;
    try { Object.setPrototypeOf(WrappedViewer, OriginalViewer); } catch (_) {}
    try {
      state.viewerWrappedAt = Date.now();
      state.cesiumProxy = new Proxy(raw, {
        get: function (target, property, receiver) {
          if (property === 'Viewer') return WrappedViewer;
          if (property === '__qaRaw') return target;
          return Reflect.get(target, property, receiver);
        },
        set: function (target, property, value) {
          return Reflect.set(target, property, value);
        },
      });
      return state.cesiumProxy;
    } catch (error) {
      state.wrapErrors.push('proxy: ' + describe(error));
      return raw;
    }
  };

  let cesiumValue = null;
  let rawCesiumValue = null;
  try {
    Object.defineProperty(window, 'Cesium', {
      configurable: true,
      enumerable: true,
      get: function () { return cesiumValue; },
      set: function (value) {
        rawCesiumValue = value;
        state.cesiumAssignedAt = Date.now();
        cesiumValue = installProxy(value);
      },
    });
  } catch (error) {
    state.wrapErrors.push('defineProperty: ' + describe(error));
  }
  let tries = 0;
  const timer = setInterval(function () {
    tries += 1;
    if (!cesiumValue && (window.Cesium || rawCesiumValue)) {
      rawCesiumValue = window.Cesium || rawCesiumValue;
      cesiumValue = installProxy(rawCesiumValue);
    }
    if (OriginalViewerRef.wrapped || tries > 2400) clearInterval(timer);
  }, 5);

  // Independent evidence that the page's canvases really receive WebGL contexts.
  const originalGetContext = HTMLCanvasElement.prototype.getContext;
  HTMLCanvasElement.prototype.getContext = function (type, attrs) {
    const context = originalGetContext.call(this, type, attrs);
    if (context && (type === 'webgl2' || type === 'webgl' || type === 'experimental-webgl')) {
      try {
        state.webglContexts.push({
          canvasId: String(this.id || ''),
          canvasClass: String(this.className || '').slice(0, 140),
          type: type,
          attrs: attrs ? {
            alpha: attrs.alpha,
            antialias: attrs.antialias,
            depth: attrs.depth,
            stencil: attrs.stencil,
            preserveDrawingBuffer: attrs.preserveDrawingBuffer,
            powerPreference: attrs.powerPreference,
            failIfMajorPerformanceCaveat: attrs.failIfMajorPerformanceCaveat,
          } : null,
          at: Date.now(),
        });
      } catch (_) { /* evidence only */ }
    }
    return context;
  };

  // Control experiment: does *any* shader render in this Chrome/SwiftShader? A tiny
  // triangle with gl.readPixels distinguishes "WebGL is broken" from "Cesium is black".
  window.__qaShaderControl = function () {
    const control = { ok: false, notes: [] };
    try {
      const canvas = document.createElement('canvas');
      canvas.width = 64;
      canvas.height = 64;
      const gl = canvas.getContext('webgl2', { preserveDrawingBuffer: true });
      if (!gl) { control.error = 'no WebGL2 context for control canvas'; return control; }
      const debugInfo = gl.getExtension('WEBGL_debug_renderer_info');
      control.renderer = gl.getParameter(gl.RENDERER);
      control.version = gl.getParameter(gl.VERSION);
      control.unmaskedRenderer = debugInfo ? gl.getParameter(debugInfo.UNMASKED_RENDERER_WEBGL) : null;
      const compile = function (type, source) {
        const shader = gl.createShader(type);
        gl.shaderSource(shader, source);
        gl.compileShader(shader);
        const ok = gl.getShaderParameter(shader, gl.COMPILE_STATUS);
        if (!ok) throw new Error(gl.getShaderInfoLog(shader) || 'shader compile failed');
        return shader;
      };
      const program = gl.createProgram();
      gl.attachShader(program, compile(gl.VERTEX_SHADER, 'attribute vec2 p; void main(){ gl_Position = vec4(p, 0.0, 1.0); }'));
      gl.attachShader(program, compile(gl.FRAGMENT_SHADER, 'precision mediump float; void main(){ gl_FragColor = vec4(0.10, 0.85, 0.35, 1.0); }'));
      gl.linkProgram(program);
      if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(program) || 'link failed');
      gl.useProgram(program);
      const buffer = gl.createBuffer();
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-0.9, -0.9, 0.9, -0.9, 0.0, 0.9]), gl.STATIC_DRAW);
      const location = gl.getAttribLocation(program, 'p');
      gl.enableVertexAttribArray(location);
      gl.vertexAttribPointer(location, 2, gl.FLOAT, false, 0, 0);
      gl.viewport(0, 0, 64, 64);
      gl.clearColor(0.0, 0.0, 0.0, 1.0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      gl.finish();
      const centre = new Uint8Array(4);
      gl.readPixels(32, 32, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, centre);
      const corner = new Uint8Array(4);
      gl.readPixels(1, 1, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, corner);
      control.centrePixel = Array.prototype.slice.call(centre);
      control.cornerPixel = Array.prototype.slice.call(corner);
      control.error = gl.getError();
      control.ok = centre[1] > 120 && centre[0] < 80;
      if (!control.ok) control.notes.push('triangle did not reach the expected green');
      return control;
    } catch (error) {
      control.error = describe(error);
      return control;
    }
  };

  window.__qaWorkerProbe = function () {
    const result = {
      workerType: typeof Worker,
      blobSupported: typeof Blob !== 'undefined' && typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function',
      violationsBefore: state.violations.length,
      cesiumWorkersType: typeof window.CESIUM_WORKERS,
      cesiumWorkersDescriptor: safe(function () {
        const descriptor = Object.getOwnPropertyDescriptor(window, 'CESIUM_WORKERS');
        if (!descriptor) return null;
        return { configurable: descriptor.configurable, writable: descriptor.writable, hasGetter: typeof descriptor.get === 'function' };
      }),
      supportsEsmWebWorkers: safe(function () { return window.Cesium && window.Cesium.FeatureDetection ? window.Cesium.FeatureDetection.supportsEsmWebWorkers() : null; }),
    };
    try {
      const blob = new Blob(['self.onmessage=function(){ self.postMessage(1); };'], { type: 'text/javascript' });
      const url = URL.createObjectURL(blob);
      result.objectUrl = url;
      const worker = new Worker(url);
      result.created = true;
      worker.terminate();
      URL.revokeObjectURL(url);
    } catch (error) {
      result.created = false;
      result.error = describe(error);
    }
    result.violationsAfter = state.violations.length;
    result.workerViolations = state.violations.slice(result.violationsBefore).map(function (violation) { return violation.directive + ' ' + violation.blockedURI; });
    return result;
  };

  window.__qaSnapshot = function () {
    return {
      cesiumPresent: Boolean(window.Cesium),
      cesiumVersion: safe(function () { return window.Cesium.VERSION || window.CESIUM_VERSION; }),
      cesiumAssignedAt: state.cesiumAssignedAt,
      viewerWrappedAt: state.viewerWrappedAt,
      viewers: state.viewers.map(function (entry) {
        return {
          hostId: entry.hostId,
          hostClass: entry.hostClass,
          at: entry.at,
          frames: entry.frames || 0,
          isDestroyed: safe(function () { return entry.viewer.isDestroyed(); }),
        };
      }),
      webglContexts: state.webglContexts,
      violations: state.violations,
      errors: state.errors,
      unhandled: state.unhandled,
      renderErrors: state.renderErrors,
      imageryErrors: state.imageryErrors,
      wrapErrors: state.wrapErrors,
    };
  };

  // Full sample: metadata + two independent pixel reads (manual render and a real
  // render-loop frame), optional PNG of the drawing buffer.
  window.__qaSample = async function (hostId, options) {
    const opts = options || {};
    const state = window.__qaGlobe3D;
    const out = { hostId: String(hostId), requestedAt: new Date().toISOString(), found: false };
    if (!state) { out.error = 'init hook state missing'; return out; }
    const alive = state.viewers.filter(function (entry) {
      try { return !entry.viewer.isDestroyed(); } catch (_) { return false; }
    });
    let entry = alive.find(function (candidate) { return candidate.hostId === String(hostId); });
    if (!entry && opts.allowFirst) entry = alive[0];
    out.knownHosts = alive.map(function (candidate) { return candidate.hostId; });
    if (!entry) { out.error = 'no live Cesium Viewer for host ' + hostId; return out; }
    out.found = true;
    out.meta = describeViewer(entry);
    out.documentVisibility = document.visibilityState;
    out.devicePixelRatio = window.devicePixelRatio;

    const viewer = entry.viewer;
    const scene = viewer.scene;
    const canvas = scene.canvas;
    const previousLoop = viewer.useDefaultRenderLoop;

    // Imagery provider errors are events, not exceptions: attach once so a failed
    // local tileset is visible as evidence instead of a silent black globe.
    try {
      const collection = (scene.globe && scene.globe.imageryLayers) || viewer.imageryLayers;
      if (collection) {
        for (let index = 0; index < collection.length; index++) {
          const provider = collection.get(index).imageryProvider;
          if (provider && provider.errorEvent && typeof provider.errorEvent.addEventListener === 'function' && !provider.errorEvent.__qaHooked) {
            provider.errorEvent.__qaHooked = true;
            provider.errorEvent.addEventListener(function (error) {
              if (state.imageryErrors.length < 60) {
                state.imageryErrors.push({ at: Date.now(), provider: provider.constructor ? provider.constructor.name : 'unknown', message: describe(error) });
              }
            });
          }
        }
      }
    } catch (error) {
      out.imageryHookError = describe(error);
    }

    // (1) Manual synchronous render + readPixels, same JS task.
    if (!opts.skipManual && !window.__qaSkipManualRender) {
      try {
      viewer.useDefaultRenderLoop = false;
      try { viewer.resize(); } catch (error) { out.resizeError = describe(error); }
      const started = performance.now();
      viewer.render();
      out.manualRenderMs = Math.round((performance.now() - started) * 10) / 10;
      out.manualRender = readPixels(entry, 'manualRender');
    } catch (error) {
      out.manualRenderError = describe(error);
    }
    } // end manual render (skippable)

    // (2) A real render-loop frame: read inside scene.postRender.
    try {
      viewer.useDefaultRenderLoop = true;
      await new Promise(function (resolve, reject) {
        const timer = setTimeout(function () {
          state.pendingSample = null;
          reject(new Error('postRender sample timeout'));
        }, 5000);
        state.pendingSample = {
          hostId: entry.hostId,
          resolve: function () {
            clearTimeout(timer);
            const pending = state.pendingSample;
            state.pendingSample = null;
            if (pending && pending.result) { out.renderLoopFrame = pending.result; resolve(); }
            else { out.renderLoopFrameError = (pending && pending.error) || 'no pixel result'; resolve(); }
          },
        };
        try { scene.requestRender(); } catch (_) {}
      });
    } catch (error) {
      out.renderLoopFrameError = describe(error);
      state.pendingSample = null;
    } finally {
      try { viewer.useDefaultRenderLoop = previousLoop; if (previousLoop) scene.requestRender(); } catch (_) {}
    }

    if (opts.wantPng) {
      try { out.canvasPngDataUrl = canvas.toDataURL('image/png'); } catch (error) { out.canvasPngError = describe(error); }
    }
    return out;
  };
})();
"""

WAIT_VIEWER_JS = r"""
(() => {
  const state = window.__qaGlobe3D || null;
  const viewers = state ? state.viewers.map((entry) => ({
    hostId: entry.hostId,
    frames: entry.frames || 0,
    destroyed: (() => { try { return entry.viewer.isDestroyed(); } catch (_) { return true; } })(),
  })) : [];
  return {
    readyState: document.readyState,
    hook: Boolean(state),
    cesium: Boolean(window.Cesium),
    viewers: viewers,
    widget: Boolean(document.querySelector('#cesium-3d-stage .cesium-widget, #shadow-conflict-globe .cesium-widget')),
    fallback: Boolean(document.querySelector('#cesium-3d-stage .globe-fallback, #shadow-conflict-globe .globe-fallback, .globe-fallback')),
  };
})()
"""

VIEW_STATE_JS = r"""
(() => {
  const globalWatch = document.getElementById('view-global-watch');
  const shadow = document.getElementById('view-shadow');
  const gate = document.getElementById('aethel-auth-gate');
  return {
    readyState: document.readyState,
    gateHidden: Boolean(gate && gate.classList.contains('hidden')),
    globalWatchVisible: Boolean(globalWatch && !globalWatch.classList.contains('hidden')),
    shadowVisible: Boolean(shadow && !shadow.classList.contains('hidden')),
    shadowHost: Boolean(document.getElementById('shadow-conflict-globe')),
    shadowFallback: Boolean(document.querySelector('#shadow-conflict-globe .globe-fallback')),
    globalWatchFallback: Boolean(document.querySelector('#osint-globe .globe-fallback, #cesium-3d-stage .globe-fallback')),
    globalWatchStage: Boolean(document.querySelector('#osint-globe .cesium-widget, #cesium-3d-stage .cesium-widget')),
  };
})()
"""


# ------------------------------------------------------------------ PNG reader ---
def png_pixel_stats(path: Path) -> dict:
    """Decode a non-interlaced 8-bit PNG (stdlib only) and report non-black share.

    Chrome's Page.captureScreenshot emits 8-bit RGB/RGBA without interlacing; this
    decoder supports those. Anything else is reported instead of guessed.
    """
    try:
        raw = path.read_bytes()
    except OSError as error:
        return {"error": f"{type(error).__name__}: {error}"}
    if raw[:8] != b"\x89PNG\r\n\x1a\n":
        return {"error": "not a PNG"}
    pos = 8
    width = height = bit_depth = color_type = interlace = None
    idat = bytearray()
    try:
        while pos + 8 <= len(raw):
            length = struct.unpack(">I", raw[pos : pos + 4])[0]
            kind = raw[pos + 4 : pos + 8]
            data = raw[pos + 8 : pos + 8 + length]
            pos += 12 + length
            if kind == b"IHDR":
                width, height, bit_depth, color_type, _compression, _filter, interlace = struct.unpack(">IIBBBBB", data)
            elif kind == b"IDAT":
                idat.extend(data)
            elif kind == b"IEND":
                break
    except struct.error as error:
        return {"error": f"IHDR parse: {error}"}
    if not width or not height:
        return {"error": "missing IHDR"}
    if interlace or bit_depth != 8 or color_type not in (2, 6):
        return {"error": f"unsupported PNG (bitDepth={bit_depth}, colorType={color_type}, interlace={interlace})"}
    channels = 4 if color_type == 6 else 3
    stride = width * channels
    try:
        inflated = zlib.decompress(bytes(idat))
    except zlib.error as error:
        return {"error": f"zlib: {error}"}
    if len(inflated) < (stride + 1) * height:
        return {"error": f"short IDAT ({len(inflated)} bytes)"}
    previous = bytearray(stride)
    non_black = 0
    sampled = 0
    total = 0
    dominant: dict[str, int] = {}
    offset = 0
    try:
        for _row in range(height):
            filter_type = inflated[offset]
            offset += 1
            line = bytearray(inflated[offset : offset + stride])
            offset += stride
            if filter_type == 1:  # Sub
                for i in range(channels, stride):
                    line[i] = (line[i] + line[i - channels]) & 0xFF
            elif filter_type == 2:  # Up
                for i in range(stride):
                    line[i] = (line[i] + previous[i]) & 0xFF
            elif filter_type == 3:  # Average
                for i in range(stride):
                    left = line[i - channels] if i >= channels else 0
                    line[i] = (line[i] + ((left + previous[i]) >> 1)) & 0xFF
            elif filter_type == 4:  # Paeth
                for i in range(stride):
                    a = line[i - channels] if i >= channels else 0
                    b = previous[i]
                    c = previous[i - channels] if i >= channels else 0
                    p = a + b - c
                    pa, pb, pc = abs(p - a), abs(p - b), abs(p - c)
                    predictor = a if (pa <= pb and pa <= pc) else (b if pb <= pc else c)
                    line[i] = (line[i] + predictor) & 0xFF
            elif filter_type != 0:
                return {"error": f"unsupported PNG filter {filter_type}"}
            previous = line
            for x in range(0, stride, channels):
                r, g, b = line[x], line[x + 1], line[x + 2]
                maximum = max(r, g, b)
                total += 1
                if maximum > 8:
                    non_black += 1
                key = f"#{(r >> 4) << 4:02x}{(g >> 4) << 4:02x}{(b >> 4) << 4:02x}"
                dominant[key] = dominant.get(key, 0) + 1
            sampled += 1
    except (IndexError, ValueError) as error:
        return {"error": f"scanline: {error}"}
    top = sorted(dominant.items(), key=lambda item: item[1], reverse=True)[:8]
    return {
        "width": width,
        "height": height,
        "colorType": color_type,
        "rowsDecoded": sampled,
        "nonBlack8Percent": round(100.0 * non_black / total, 2) if total else 0.0,
        "dominantColors": [{"color": key, "percent": round(100.0 * count / total, 2)} for key, count in top],
    }


# --------------------------------------------------------------- network recap ---
LOCAL_ASSET_PREFIXES = ("vendor/cesium/", "assets/", "Workers/", "Widgets/")
LOCAL_ASSET_MARKERS = ("NaturalEarthII", "earth_day", "world-atlas", "Cesium.js", "cesium_base.js")


def _is_local_asset(url: str) -> bool:
    lowered = url.lower()
    return any(marker.lower() in lowered for marker in LOCAL_ASSET_MARKERS) or any(
        prefix.lower() in lowered for prefix in LOCAL_ASSET_PREFIXES
    )


def summarize_network(events: list, start_index: int = 0) -> dict:
    from urllib.parse import urlsplit

    requests: dict[str, dict] = {}
    failures: list[dict] = []
    external_hosts: dict[str, int] = {}
    for event in events[start_index:]:
        method = event.get("method")
        params = event.get("params") or {}
        if method == "Network.requestWillBeSent":
            request = params.get("request") or {}
            url = str(request.get("url", ""))
            requests[url] = {
                "url": url[:400],
                "type": str(params.get("type", "")),
                "status": None,
                "fromDiskCache": None,
            }
            try:
                host = urlsplit(url).hostname or ""
            except ValueError:
                host = ""
            if host and host not in ("127.0.0.1", "localhost"):
                external_hosts[host] = external_hosts.get(host, 0) + 1
        elif method == "Network.responseReceived":
            response = params.get("response") or {}
            url = str(response.get("url", ""))
            entry = requests.setdefault(url, {"url": url[:400], "type": str(params.get("type", "")), "status": None, "fromDiskCache": None})
            entry["status"] = int(response.get("status") or 0)
            entry["fromDiskCache"] = bool(response.get("fromDiskCache"))
            entry["mimeType"] = str(response.get("mimeType", ""))[:80]
        elif method == "Network.loadingFailed":
            error = str(params.get("errorText", ""))
            if error and error != "net::ERR_ABORTED":
                failures.append({"url": str(params.get("url", ""))[:300], "error": error[:140]})

    asset_requests = {url: entry for url, entry in requests.items() if _is_local_asset(url)}
    local_asset_rows = sorted(asset_requests.values(), key=lambda row: row["url"])[:120]
    status_counts: dict[str, int] = {}
    for row in asset_requests.values():
        key = str(row.get("status"))
        status_counts[key] = status_counts.get(key, 0) + 1
    failed_assets = [row for row in local_asset_rows if (row.get("status") or 0) >= 400 or row.get("status") is None]
    imagery_patterns = {
        "NaturalEarthII": sum(1 for url in asset_requests if "NaturalEarthII" in url),
        "Assets": sum(1 for url in asset_requests if "/Assets/" in url or "vendor/cesium/Assets" in url),
        "assets_earth_day": sum(1 for url in asset_requests if "earth_day" in url),
        "Workers": sum(1 for url in asset_requests if "/Workers/" in url or "Workers/" in url),
        "SkyBox": sum(1 for url in asset_requests if "SkyBox" in url),
    }
    return {
        "request_count": len(requests),
        "local_asset_request_count": len(asset_requests),
        "local_asset_status_counts": status_counts,
        "local_asset_failed": failed_assets[:40],
        "local_asset_patterns": imagery_patterns,
        "local_asset_requests": local_asset_rows,
        "external_hosts": external_hosts,
        "loading_failed": failures[:40],
    }


# ------------------------------------------------------- frontend fix override ---
FIX_FRONTEND_OVERRIDES = {
    "/modules/geo_renderer/local_worker_transport.js": "modules/geo_renderer/local_worker_transport.js",
    "/modules/geo_renderer/enhanced_cesium_renderer.js": "modules/geo_renderer/enhanced_cesium_renderer.js",
    "/modules/shadow_globe.js": "modules/shadow_globe.js",
}


class FrontendOverrideProxy:
    """Same authenticated server and same embedded assets, except that the named
    frontend files are served from the working tree instead of the binary.

    This is the documented "served frontend copy" path for verifying a JS-only fix
    without rebuilding AETHEL.exe: index.html, CSP header, session, API and every
    other asset still come from the shipped binary; only the candidate fix files do
    not. Every other request is forwarded verbatim (CSP header included).
    """

    def __init__(self, target_base: str, frontend_dir: Path, overrides: dict[str, str]):
        self.target = target_base
        self.frontend_dir = frontend_dir
        self.overrides = {url: frontend_dir / relative for url, relative in overrides.items()}
        self.hits: dict[str, int] = {url: 0 for url in overrides}
        self.port = e2e.free_port()
        self.base = f"http://127.0.0.1:{self.port}"
        proxy = self

        class Handler(BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.0"

            def log_message(self, *args):
                return

            def _serve_override(self, target: Path) -> bool:
                try:
                    body = target.read_bytes()
                except OSError:
                    return False
                content_type = "application/javascript; charset=utf-8"
                if target.suffix == ".css":
                    content_type = "text/css; charset=utf-8"
                elif target.suffix == ".html":
                    content_type = "text/html; charset=utf-8"
                self.send_response(200)
                self.send_header("Content-Type", content_type)
                self.send_header("Content-Length", str(len(body)))
                self.send_header("Cache-Control", "no-store")
                self.end_headers()
                try:
                    self.wfile.write(body)
                except (BrokenPipeError, ConnectionResetError, OSError):
                    pass
                return True

            def _forward(self):
                path = urlsplit(self.path).path
                if path in proxy.overrides:
                    if path in proxy.hits:
                        proxy.hits[path] += 1
                    if self._serve_override(proxy.overrides[path]):
                        return
                length = int(self.headers.get("Content-Length") or 0)
                body = self.rfile.read(length) if length else None
                url = proxy.target + self.path
                request = urllib.request.Request(url, data=body, method=self.command)
                for key, value in self.headers.items():
                    if key.lower() in ("host", "connection", "content-length", "accept-encoding", "transfer-encoding"):
                        continue
                    request.add_header(key, value)
                try:
                    response = urllib.request.urlopen(request, timeout=180)
                    status = int(response.status)
                    headers = response.headers
                except urllib.error.HTTPError as error:
                    response = error
                    status = int(error.code)
                    headers = error.headers
                self.send_response(status)
                for key, value in headers.items():
                    if key.lower() in ("connection", "transfer-encoding", "content-length"):
                        continue
                    self.send_header(key, value)
                self.end_headers()
                try:
                    while True:
                        chunk = response.read(65536)
                        if not chunk:
                            break
                        self.wfile.write(chunk)
                        self.wfile.flush()
                except (BrokenPipeError, ConnectionResetError, OSError):
                    pass
                finally:
                    try:
                        response.close()
                    except Exception:  # noqa: BLE001
                        pass

            do_GET = _forward
            do_POST = _forward
            do_PUT = _forward
            do_DELETE = _forward
            do_HEAD = _forward

        from http.server import ThreadingHTTPServer as _ThreadingHTTPServer

        self.httpd = _ThreadingHTTPServer(("127.0.0.1", self.port), Handler)
        self.httpd.daemon_threads = True
        self.thread = Thread(target=self.httpd.serve_forever, daemon=True)

    def start(self):
        self.thread.start()
        return self

    def stop(self):
        self.httpd.shutdown()
        self.httpd.server_close()


def binary_frontend_diff(server_base: str) -> dict:
    """Prove that the served override files are *not* what the shipped binary has."""
    import hashlib

    rows: dict[str, dict] = {}
    for url, relative in FIX_FRONTEND_OVERRIDES.items():
        try:
            probe = e2e.public_get(server_base, url, timeout=20.0)
            status = probe.get("status")
            headers = probe.get("headers") or {}
        except Exception as error:  # noqa: BLE001 - evidence only
            rows[url] = {"status": None, "error": f"{type(error).__name__}: {error}"}
            continue
        # public_get decodes JSON only; for a JS body it returns json=None, so fetch raw.
        try:
            with urllib.request.urlopen(server_base + url, timeout=20.0) as response:
                raw = response.read()
                status = int(response.status)
        except urllib.error.HTTPError as error:
            raw = error.read()
            status = int(error.code)
        disk = (e2e.AETHEL_DIR / "frontend" / relative)
        rows[url] = {
            "binary_status": status,
            "binary_sha256": hashlib.sha256(raw).hexdigest() if raw else "",
            "binary_bytes": len(raw),
            "disk_sha256": hashlib.sha256(disk.read_bytes()).hexdigest() if disk.is_file() else "",
            "disk_bytes": disk.stat().st_size if disk.is_file() else 0,
            "same": bool(raw) and disk.is_file() and hashlib.sha256(raw).hexdigest() == hashlib.sha256(disk.read_bytes()).hexdigest(),
        }
    return rows


# --------------------------------------------------------------------- helpers ---
def wait_for(devtools: DevTools, expression: str, predicate, timeout: float, label: str, interval: float = 0.3):
    return e2e.wait_js(devtools, expression, predicate, timeout, label, interval)


def viewer_ready(host_id: str):
    def predicate(value) -> bool:
        if not isinstance(value, dict) or not value.get("hook"):
            return False
        return any(
            viewer.get("hostId") == host_id and not viewer.get("destroyed")
            for viewer in value.get("viewers") or []
        )

    return predicate


def click(devtools: DevTools, selector: str) -> bool:
    expression = (
        "(() => { const button = document.getElementById(%r); if (!button) return false; button.click(); return true; })()"
        % selector
    )
    try:
        return bool(devtools.evaluate(expression))
    except Exception as error:  # noqa: BLE001 - recorded by the caller
        debug(f"click {selector} failed: {error}")
        return False


def snapshot_pixels(devtools: DevTools, host_id: str, label: str, want_png: bool = False, skip_manual: bool = False, timeout: float = 60.0) -> dict:
    options = {"wantPng": bool(want_png)}
    if skip_manual:
        options["skipManual"] = True
    expression = f"window.__qaSample({json.dumps(host_id)}, {json.dumps(options)})"
    try:
        return devtools.evaluate(expression, await_promise=True, timeout=timeout) or {}
    except Exception as error:  # noqa: BLE001 - evidence, not a crash
        return {"hostId": host_id, "error": f"{type(error).__name__}: {error}"}


def summarise_sample(sample: dict) -> dict:
    manual = sample.get("manualRender") or {}
    loop_frame = sample.get("renderLoopFrame") or {}
    meta = sample.get("meta") or {}
    imagery = meta.get("imagery") or {}
    return {
        "hostId": sample.get("hostId"),
        "found": sample.get("found"),
        "knownHosts": sample.get("knownHosts"),
        "error": sample.get("error"),
        "manualRender_nonBlack8Percent": manual.get("nonBlack8Percent"),
        "manualRender_earthTonePercent": manual.get("earthTonePercent"),
        "manualRender_averageRGB": manual.get("averageRGB"),
        "manualRender_dominantColors": (manual.get("dominantColors") or [])[:5],
        "renderLoopFrame_nonBlack8Percent": loop_frame.get("nonBlack8Percent"),
        "renderLoopFrame_earthTonePercent": loop_frame.get("earthTonePercent"),
        "renderLoopFrame_averageRGB": loop_frame.get("averageRGB"),
        "renderLoopFrame_dominantColors": (loop_frame.get("dominantColors") or [])[:5],
        "renderLoopFrames": meta.get("viewerFrames"),
        "imageryLayerCount": imagery.get("layerCount"),
        "imageryProviders": [
            {
                "type": layer.get("providerType"),
                "url": layer.get("providerUrl"),
                "ready": layer.get("providerReady"),
                "show": layer.get("show"),
                "brightness": layer.get("brightness"),
                "saturation": layer.get("saturation"),
            }
            for layer in imagery.get("layers") or []
        ],
        "terrainProvider": (meta.get("terrain") or {}).get("providerType"),
        "camera": meta.get("camera"),
        "scene": {
            key: (meta.get("scene") or {}).get(key)
            for key in ("globeShow", "highDynamicRange", "globeBaseColor", "globeTilesLoaded", "tilesToRender", "skyBoxShow", "skyAtmosphereShow", "fogEnabled", "renderError")
        },
        "webgl": {
            key: (meta.get("webgl") or {}).get(key)
            for key in ("isWebGL2", "contextLost", "drawingBufferWidth", "drawingBufferHeight", "version", "unmaskedRenderer", "maxTextureSize")
        },
    }


def boot_ui(devtools: DevTools, url: str, cookie, record: dict, timeout: float, extra_init_source: str | None = None) -> None:
    devtools.call("Runtime.enable")
    devtools.call("Log.enable")
    devtools.call("Page.enable")
    devtools.call("Network.enable")
    if extra_init_source:
        devtools.call("Page.addScriptToEvaluateOnNewDocument", {"source": extra_init_source})
    devtools.call("Page.addScriptToEvaluateOnNewDocument", {"source": INIT_HOOK_JS})
    set_cookie = devtools.call(
        "Network.setCookie",
        {
            "name": cookie.name,
            "value": cookie.value,
            "url": url.rstrip("/") + "/",
            "path": "/",
            "httpOnly": True,
            "sameSite": "Strict",
        },
    )
    record["session_cookie_injected"] = bool(set_cookie.get("success"))
    if not record["session_cookie_injected"]:
        raise RuntimeError(f"Network.setCookie failed: {set_cookie}")
    devtools.call("Page.navigate", {"url": url})
    splash = wait_for(devtools, e2e.SPLASH_JS, lambda value: isinstance(value, dict) and value.get("startVisible"), 60, "splash START button")
    record["splash"] = splash
    click(devtools, "splash-start-button")
    deadline = time.time() + 20
    accepted_warning = False
    while time.time() < deadline:
        try:
            state = devtools.evaluate(e2e.SPLASH_JS)
        except Exception:  # noqa: BLE001 - navigation context churn
            state = {}
        if isinstance(state, dict) and state.get("warningVisible"):
            click(devtools, "startup-warning-btn-accept")
            accepted_warning = True
            time.sleep(0.3)
        if isinstance(state, dict) and not state.get("splashPresent"):
            break
        time.sleep(0.2)
    record["startup_warning_accepted"] = accepted_warning
    boot = wait_for(devtools, e2e.BOOT_JS, lambda value: isinstance(value, dict) and value.get("appReady"), timeout=min(60.0, timeout), label="app ready")
    record["boot"] = boot
    wizard_state = devtools.evaluate(
        """
        (() => {
          const wizard = document.getElementById('setup-wizard');
          const app = document.getElementById('app-container');
          const visible = Boolean(wizard && !wizard.classList.contains('hidden'));
          if (visible && wizard && app) {
            wizard.classList.add('hidden');
            app.classList.remove('hidden');
            return { visible: true, dismissed_by_harness: true };
          }
          return { visible: false, dismissed_by_harness: false };
        })()
        """
    )
    record["setup_wizard"] = wizard_state
    if isinstance(wizard_state, dict) and wizard_state.get("dismissed_by_harness"):
        time.sleep(0.4)


def capture_png(devtools: DevTools, path: Path, clip: dict | None = None) -> dict:
    params = {"format": "png", "captureBeyondViewport": False}
    if clip:
        params["clip"] = clip
    data = devtools.call("Page.captureScreenshot", params)
    path.write_bytes(base64.b64decode(data.get("data", "")))
    stats = png_pixel_stats(path)
    stats["path"] = str(path)
    return stats


def host_rect(devtools: DevTools, host_id: str) -> dict | None:
    expression = (
        "(() => { const host = document.getElementById(%r); if (!host) return null;"
        " const rect = host.getBoundingClientRect(); if (rect.width < 50 || rect.height < 50) return null;"
        " return { x: rect.left, y: rect.top, width: rect.width, height: rect.height }; })()" % host_id
    )
    try:
        value = devtools.evaluate(expression)
        return value if isinstance(value, dict) else None
    except Exception:  # noqa: BLE001 - clipped evidence optional
        return None


def run_boot_checks(devtools: DevTools, record: dict, timeout: float) -> None:
    boot_ui(devtools, record["url"], record["cookie"], record, timeout)


# ------------------------------------------------------------------------ main ---
def main() -> int:
    global VERBOSE
    parser = argparse.ArgumentParser(description="Real WebGL-pixel proof for the AETHEL Cesium 3D globe")
    parser.add_argument("--exe", default=str(e2e.DEFAULT_EXE), help="shipped binary under test")
    parser.add_argument("--label", default="run", help="evidence label")
    parser.add_argument("--ui-timeout", type=float, default=60.0, help="seconds per UI wait phase")
    parser.add_argument("--samples", type=int, default=10, help="pixel sample attempts over time")
    parser.add_argument("--sample-interval", type=float, default=1.0, help="seconds between samples")
    parser.add_argument("--skip-shadow", action="store_true", help="do not probe the SHADOW OSINT globe")
    parser.add_argument("--shadow-first", action="store_true", help="open SHADOW OSINT before Global Watch (proves the SHADOW viewer path on its own, not warmed by the Global Watch renderer)")
    parser.add_argument("--csp-variant", action="append", default=[], help="serve the same authenticated server through server_e2e.CspRewriteProxy with this CSP policy (last one wins)")
    parser.add_argument("--frontend-fix", action="store_true", help="serve ONLY the candidate fix files (local_worker_transport.js, enhanced_cesium_renderer.js, shadow_globe.js) from the working tree through an override proxy; everything else stays the shipped binary")
    parser.add_argument("--chrome-flag", action="append", default=[], help="extra Chrome flag (repeatable)")
    parser.add_argument("--keep-temp", action="store_true", help="keep the temp workspace for debugging")
    parser.add_argument("--init-script", default="", help="path to JS executed via Page.addScriptToEvaluateOnNewDocument before page scripts (candidate fix experiment)")
    parser.add_argument("--gw-pre-script", default="", help="path to a JS expression evaluated after boot and before Global Watch (candidate fix experiment)")
    parser.add_argument("--verbose", action="store_true")
    args = parser.parse_args()
    VERBOSE = args.verbose

    exe = Path(args.exe).resolve()
    temp_root = Path(tempfile.mkdtemp(prefix="aethel-globe3d-pixels-"))
    out_root = EVIDENCE_ROOT
    run_dir = out_root / "runs"
    run_dir.mkdir(parents=True, exist_ok=True)
    stamp = time.strftime("%Y%m%dT%H%M%S")
    run_label = f"globe3d_{stamp}_{args.label}"
    assets_dir = run_dir / run_label
    assets_dir.mkdir(parents=True, exist_ok=True)
    evidence_path = run_dir / f"{run_label}.json"

    report: dict = {
        "task": "task-36",
        "kind": "real-webgl-pixel-proof-cesium-3d",
        "generated_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
        "harness": {
            "script": str(Path(__file__).resolve()),
            "python": sys.version.split()[0],
            "cwd": os.getcwd(),
        },
        "isolation": {
            "temp_root": str(temp_root),
            "operator_workspace_touched": False,
            "operator_password_touched": False,
            "note": (
                "Reuses server_e2e.ChildServer: LOCALAPPDATA/APPDATA/USERPROFILE/TEMP are overridden for the "
                "child server so its runtime workspace (fresh Argon2id seal, config) lives in temp_root. "
                "The operator's real workspace and password are never read or written."
            ),
        },
        "not_tested": [
            "real WebView2 rendering path (Wails desktop; GPU/ANGLE inside WebView2) - this probe uses headless Chrome 158 with --disable-gpu/SwiftShader",
            "physical GPU acceleration (SwiftShader is a software rasteriser)",
            "external imagery/CDN (none by design: local vendor assets only)",
        ],
        "phases": {},
    }
    server = None
    process = None
    devtools = None
    proxy = None
    exit_code = 0
    network_start = 0
    try:
        server = e2e.ChildServer(exe, temp_root)
        report["server"] = server.evidence
        server.start()
        server.wait_ready()
        log_scan = e2e.scan_log(server.read_logs())
        report["server"]["log_scan"] = log_scan
        runtime_root = str(log_scan.get("runtime_root") or "")
        report["isolation"]["runtime_root_from_log"] = runtime_root
        report["isolation"]["runtime_root_in_temp"] = bool(runtime_root) and str(temp_root).lower() in runtime_root.lower()
        if not report["isolation"]["runtime_root_in_temp"]:
            raise SystemExit(
                f"ABORT: server runtime root {runtime_root!r} is not inside the temp workspace {temp_root!r}; refusing to continue."
            )
        log(f"server PID {report['server'].get('pid')} healthy at {server.base}")

        password = "Aethel-QA-" + secrets.token_hex(9) + "!x"
        client = e2e.ApiClient(server.base)
        setup = client.request("POST", "/v1/auth/setup", {"password": password})
        client.request("POST", "/v1/auth/logout")
        login = client.request("POST", "/v1/auth/login", {"password": password})
        client.csrf_token = (login.get("json") or {}).get("csrf_token") or ""
        cookie = client.session_cookie()
        if cookie is None:
            raise SystemExit(f"no session cookie (login status {login.get('status')})")
        provider_setup = client.request(
            "POST",
            "/v1/setup",
            {"api_key": "local"},
            headers={"X-Aethel-CSRF": client.csrf_token},
        )
        health_after = client.request("GET", "/health")
        report["auth"] = {
            "setup_status": setup.get("status"),
            "login_status": login.get("status"),
            "session_cookie": True,
            "provider_setup_status": provider_setup.get("status"),
            "health_after_setup": health_after.get("json"),
            "note": "test-only 'local' provider marker in the isolated temp workspace; no provider call is made with it",
        }
        log(f"authenticated: setup={setup.get('status')} login={login.get('status')} provider_marker={provider_setup.get('status')}")

        ui_base = server.base
        if args.frontend_fix:
            report["frontend_override"] = {
                "mode": "served-frontend-copy",
                "note": (
                    "Only the candidate fix files are served from the working tree; index.html, the real "
                    "CSP header, auth/API and every other asset still come from the shipped binary. This is "
                    "the task-36 approved path to prove a JS-only fix without rebuilding AETHEL.exe."
                ),
                "files": FIX_FRONTEND_OVERRIDES,
                "binary_vs_disk": binary_frontend_diff(server.base),
            }
            proxy = FrontendOverrideProxy(server.base, e2e.AETHEL_DIR / "frontend", FIX_FRONTEND_OVERRIDES).start()
            report["frontend_override"]["base"] = proxy.base
            ui_base = proxy.base
            log(f"frontend fix override active at {proxy.base}")
        if args.csp_variant:
            proxy = e2e.CspRewriteProxy(server.base, args.csp_variant[-1]).start()
            report["csp_proxy"] = {"policy": args.csp_variant[-1], "base": proxy.base, "target": server.base}
            ui_base = proxy.base
            log(f"CSP variant active through header-rewrite proxy {proxy.base}: {args.csp_variant[-1]}")

        chrome = e2e.headless_chrome_binary()
        profile = temp_root / "chrome-profile"
        profile.mkdir(parents=True, exist_ok=True)
        process, websocket_url = start_chrome(chrome, profile, 1440, 900, extra_flags=args.chrome_flag or None)
        report["chrome"] = {
            "binary": chrome,
            "version": chrome_version(chrome),
            "pid": process.pid,
            "flags": ["--headless=new", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage", *(args.chrome_flag or [])],
        }
        log(f"chrome PID {process.pid} {report['chrome']['version']} (headless, --disable-gpu)")
        devtools = DevTools(websocket_url)
        url = ui_base + "/"
        boot_record: dict = {"url": url, "cookie": cookie}
        extra_init_source = ""
        if args.init_script:
            extra_init_source = Path(args.init_script).read_text(encoding="utf-8")
            report["candidate_init_script"] = {"path": str(Path(args.init_script).resolve()), "bytes": len(extra_init_source)}
            log(f"candidate init script registered ({len(extra_init_source)} bytes): {args.init_script}")
        boot_ui(devtools, url, cookie, boot_record, args.ui_timeout, extra_init_source=extra_init_source)
        report["phases"]["boot"] = {key: value for key, value in boot_record.items() if key != "cookie"}
        network_start = len(devtools.events)

        if args.gw_pre_script:
            pre_source = Path(args.gw_pre_script).read_text(encoding="utf-8")
            report["candidate_gw_pre_script"] = {"path": str(Path(args.gw_pre_script).resolve()), "result": devtools.evaluate(pre_source)}
            log(f"candidate pre-Global-Watch script evaluated: {json.dumps(report['candidate_gw_pre_script']['result'])[:300]}")

        report["webgl_shader_control"] = devtools.evaluate("window.__qaShaderControl ? window.__qaShaderControl() : null")
        report["worker_probe"] = devtools.evaluate("window.__qaWorkerProbe ? window.__qaWorkerProbe() : null")
        log(f"WebGL shader control: ok={ (report['webgl_shader_control'] or {}).get('ok') } renderer={ (report['webgl_shader_control'] or {}).get('unmaskedRenderer') }")
        log(f"Worker probe: {json.dumps(report['worker_probe'])[:300]}")

        if args.shadow_first:
            # Prove the SHADOW viewer on its own: if it were warmed by the Global Watch
            # renderer first, the shared worker-transport fix would already be applied.
            log("SHADOW-first warmup: opening SHADOW OSINT before Global Watch")
            first: dict = {"hostId": "shadow-conflict-globe", "order": "shadow-first"}
            first_network_start = len(devtools.events)
            click(devtools, "nav-btn-shadow")
            first_view = wait_for(
                devtools,
                VIEW_STATE_JS,
                lambda value: isinstance(value, dict) and value.get("shadowVisible"),
                args.ui_timeout,
                "SHADOW view visible (shadow-first)",
            )
            first["view_state"] = first_view
            first["host_present"] = bool((first_view or {}).get("shadowHost")) if isinstance(first_view, dict) else False
            first_wait = wait_for(devtools, WAIT_VIEWER_JS, viewer_ready("shadow-conflict-globe"), args.ui_timeout, "SHADOW Cesium Viewer (shadow-first)")
            first["viewer_wait"] = first_wait if not (isinstance(first_wait, dict) and first_wait.get("timeout")) else {"timeout": True, "last": first_wait.get("last")}
            first["viewer_ready"] = not (isinstance(first_wait, dict) and first_wait.get("timeout"))
            first["mode"] = "cesium-3d" if first["viewer_ready"] else "2d-fallback"
            time.sleep(2.0)
            first_samples: list[dict] = []
            first_raw: list[dict] = []
            first_attempts = max(4, args.samples // 2) if first["viewer_ready"] else 0
            for attempt in range(1, first_attempts + 1):
                sample = snapshot_pixels(devtools, "shadow-conflict-globe", f"shadow-first-{attempt}", want_png=(attempt == first_attempts))
                summary = summarise_sample(sample)
                summary["attempt"] = attempt
                first_samples.append(summary)
                first_raw.append(sample)
                log(
                    "SHADOW-first sample %d: manual_non_black=%s renderloop_non_black=%s layers=%s"
                    % (attempt, summary.get("manualRender_nonBlack8Percent"), summary.get("renderLoopFrame_nonBlack8Percent"), summary.get("imageryLayerCount"))
                )
                if attempt < first_attempts:
                    time.sleep(args.sample_interval)
            first["samples"] = first_samples
            final_first = first_raw[-1] if first_raw else {}
            first["final"] = summarise_sample(final_first) if final_first else {}
            first["final_meta"] = final_first.get("meta") or {}
            first["canvas_png"] = None
            if final_first.get("canvasPngDataUrl"):
                png_path = assets_dir / "shadow_first_canvas.png"
                try:
                    png_path.write_bytes(base64.b64decode(final_first["canvasPngDataUrl"].split(",", 1)[-1]))
                    first["canvas_png"] = png_pixel_stats(png_path)
                    first["canvas_png"]["path"] = str(png_path)
                except Exception as error:  # noqa: BLE001
                    first["canvas_png_error"] = f"{type(error).__name__}: {error}"
            first_rect = host_rect(devtools, "shadow-conflict-globe")
            if first_rect:
                first["screenshot_host"] = capture_png(
                    devtools,
                    assets_dir / "shadow_first_host.png",
                    clip={"x": max(0.0, first_rect["x"]), "y": max(0.0, first_rect["y"]), "width": first_rect["width"], "height": first_rect["height"], "scale": 1},
                )
            first["render_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().renderErrors : []") or [])[:20]
            first["imagery_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().imageryErrors : []") or [])[:20]
            first["network"] = summarize_network(devtools.events, first_network_start)
            report["phases"]["shadow_osint_shadow_first"] = first
            log(
                "SHADOW-first: pixels=%s%% layers=%s mode=%s"
                % (
                    (first["final"] or {}).get("renderLoopFrame_nonBlack8Percent"),
                    (first["final"] or {}).get("imageryLayerCount"),
                    first["mode"],
                )
            )
            click(devtools, "nav-btn-global-watch")
            time.sleep(1.0)
            network_start = len(devtools.events)

        # ---- Global Watch: Cesium 3D ----
        log("opening Global Watch (nav-btn-global-watch)")
        record_phase: dict = {"hostId": "cesium-3d-stage"}
        click(devtools, "nav-btn-global-watch")
        viewer_wait = wait_for(devtools, WAIT_VIEWER_JS, viewer_ready("cesium-3d-stage"), args.ui_timeout, "Global Watch Cesium Viewer")
        record_phase["viewer_wait"] = viewer_wait if not (isinstance(viewer_wait, dict) and viewer_wait.get("timeout")) else {"timeout": True, "last": viewer_wait.get("last")}
        view_state = wait_for(
            devtools,
            VIEW_STATE_JS,
            lambda value: isinstance(value, dict) and value.get("globalWatchVisible") and (value.get("gateHidden") or True),
            args.ui_timeout,
            "Global Watch view visible",
        )
        record_phase["view_state"] = view_state
        record_phase["viewer_ready"] = not (isinstance(viewer_wait, dict) and viewer_wait.get("timeout"))
        record_phase["fallback_present"] = bool((view_state or {}).get("globalWatchFallback")) if isinstance(view_state, dict) else None
        record_phase["mode"] = "cesium-3d" if record_phase["viewer_ready"] else ("2d-fallback" if record_phase["fallback_present"] else "unknown")
        if record_phase.get("fallback_present"):
            record_phase["fallback"] = devtools.evaluate(
                """
                (() => {
                  const fallback = document.querySelector('#osint-globe .globe-fallback, #cesium-3d-stage .globe-fallback');
                  if (!fallback) return null;
                  const banner = fallback.querySelector('.globe-fallback-banner strong');
                  const reason = fallback.querySelector('.globe-fallback-reason');
                  return {
                    banner: String((banner && banner.textContent) || '').trim().slice(0, 160),
                    reason: String((reason && reason.textContent) || '').trim().slice(0, 300),
                    drawn: String((fallback.dataset && fallback.dataset.drawn) || ''),
                  };
                })()
                """
            )
        # Let Cesium's asynchronous widget/imagery setup finish before the first sample.
        try:
            devtools.evaluate("window.dispatchEvent(new Event('resize'))")
        except Exception:  # noqa: BLE001
            pass
        time.sleep(2.0)

        samples: list[dict] = []
        best = None
        sample_attempts = args.samples if record_phase.get("viewer_ready") else 0
        for attempt in range(1, sample_attempts + 1):
            want_png = attempt in (1, args.samples)
            sample = snapshot_pixels(devtools, "cesium-3d-stage", f"gw-sample-{attempt}", want_png=want_png)
            summary = summarise_sample(sample)
            summary["attempt"] = attempt
            summary["at"] = time.time()
            samples.append(summary)
            log(
                "GW sample %d: manual_non_black=%s renderloop_non_black=%s layers=%s tilesLoaded=%s frames=%s%s"
                % (
                    attempt,
                    summary.get("manualRender_nonBlack8Percent"),
                    summary.get("renderLoopFrame_nonBlack8Percent"),
                    summary.get("imageryLayerCount"),
                    (summary.get("scene") or {}).get("globeTilesLoaded"),
                    summary.get("renderLoopFrames"),
                    f" error={summary.get('error')}" if summary.get("error") else "",
                )
            )
            loop_score = summary.get("renderLoopFrame_nonBlack8Percent")
            manual_score = summary.get("manualRender_nonBlack8Percent")
            if isinstance(loop_score, (int, float)) and isinstance(manual_score, (int, float)):
                score = min(loop_score, manual_score)
            else:
                score = loop_score if loop_score is not None else manual_score
            if isinstance(score, (int, float)):
                if best is None or score > best["score"]:
                    best = {"score": score, "attempt": attempt, "sample": sample, "summary": summary}
            manual = sample.get("manualRender") or {}
            loop_frame = sample.get("renderLoopFrame") or {}
            if (manual.get("nonBlack8Percent") or 0) > 5 and (loop_frame.get("nonBlack8Percent") or 0) > 5 and attempt >= 3:
                # Two consecutive convincing frames with imagery loaded: no need to wait longer.
                pass
            if attempt < args.samples:
                time.sleep(args.sample_interval)

        record_phase["samples"] = samples
        record_phase["best_attempt"] = best["attempt"] if best else None
        final_sample = best["sample"] if best else {}
        record_phase["final"] = summarise_sample(final_sample)
        record_phase["final_meta"] = final_sample.get("meta") or {}
        # One explicit PNG of the drawing buffer (same-task render + toDataURL).
        png_sample = snapshot_pixels(devtools, "cesium-3d-stage", "gw-final-png", want_png=True, skip_manual=True) if record_phase.get("viewer_ready") else {}
        record_phase["canvas_png"] = None
        if png_sample.get("canvasPngDataUrl"):
            png_path = assets_dir / "global_watch_canvas.png"
            try:
                png_path.write_bytes(base64.b64decode(png_sample["canvasPngDataUrl"].split(",", 1)[-1]))
                record_phase["canvas_png"] = png_pixel_stats(png_path)
                record_phase["canvas_png"]["path"] = str(png_path)
            except Exception as error:  # noqa: BLE001
                record_phase["canvas_png_error"] = f"{type(error).__name__}: {error}"
        else:
            record_phase["canvas_png_error"] = png_sample.get("canvasPngError") or "no canvas PNG returned"
        rect = host_rect(devtools, "osint-globe")
        record_phase["screenshot_full"] = capture_png(devtools, assets_dir / "global_watch_full.png")
        if rect:
            record_phase["screenshot_host"] = capture_png(
                devtools,
                assets_dir / "global_watch_host.png",
                clip={"x": max(0.0, rect["x"]), "y": max(0.0, rect["y"]), "width": rect["width"], "height": rect["height"], "scale": 1},
            )
        canvas_rect = ((record_phase.get("final_meta") or {}).get("canvas") or {}).get("rect")
        if isinstance(canvas_rect, dict) and canvas_rect.get("width", 0) >= 50:
            record_phase["screenshot_canvas"] = capture_png(
                devtools,
                assets_dir / "global_watch_canvas_screenshot.png",
                clip={
                    "x": max(0.0, float(canvas_rect["x"])),
                    "y": max(0.0, float(canvas_rect["y"])),
                    "width": float(canvas_rect["width"]),
                    "height": float(canvas_rect["height"]),
                    "scale": 1,
                },
            )
        record_phase["render_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().renderErrors : []") or [])[:20]
        record_phase["imagery_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().imageryErrors : []") or [])[:20]
        record_phase["network"] = summarize_network(devtools.events, network_start)
        record_phase["csp_violations"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().violations : []") or [])[:40]
        report["phases"]["global_watch"] = record_phase
        log(
            "Global Watch: pixels=%s%% earthTone=%s%% layers=%s terrain=%s screenshot=%s%% dominant=%s"
            % (
                (record_phase["final"] or {}).get("renderLoopFrame_nonBlack8Percent"),
                (record_phase["final"] or {}).get("renderLoopFrame_earthTonePercent"),
                (record_phase["final"] or {}).get("imageryLayerCount"),
                (record_phase["final"] or {}).get("terrainProvider"),
                (record_phase.get("screenshot_host") or {}).get("nonBlack8Percent"),
                ((record_phase["final"] or {}).get("renderLoopFrame_dominantColors") or [])[:3],
            )
        )

        # ---- SHADOW OSINT: same shared Cesium manager ----
        if not args.skip_shadow:
            log("opening SHADOW OSINT (nav-btn-shadow)")
            shadow_network_start = len(devtools.events)
            shadow_phase: dict = {"hostId": "shadow-conflict-globe"}
            click(devtools, "nav-btn-shadow")
            shadow_view = wait_for(devtools, VIEW_STATE_JS, lambda value: isinstance(value, dict) and value.get("shadowVisible"), args.ui_timeout, "SHADOW view visible")
            shadow_phase["view_state"] = shadow_view
            shadow_phase["host_present"] = bool((shadow_view or {}).get("shadowHost")) if isinstance(shadow_view, dict) else False
            shadow_wait = wait_for(devtools, WAIT_VIEWER_JS, viewer_ready("shadow-conflict-globe"), args.ui_timeout, "SHADOW Cesium Viewer")
            shadow_phase["viewer_wait"] = shadow_wait if not (isinstance(shadow_wait, dict) and shadow_wait.get("timeout")) else {"timeout": True, "last": shadow_wait.get("last")}
            shadow_phase["viewer_ready"] = not (isinstance(shadow_wait, dict) and shadow_wait.get("timeout"))
            shadow_phase["fallback_present"] = bool((shadow_view or {}).get("shadowFallback")) if isinstance(shadow_view, dict) else None
            shadow_phase["mode"] = "cesium-3d" if shadow_phase["viewer_ready"] else ("2d-fallback" if shadow_phase["fallback_present"] else "unknown")
            time.sleep(2.0)
            shadow_samples = []
            shadow_best = None
            shadow_sample_attempts = max(4, args.samples // 2) if shadow_phase.get("viewer_ready") else 0
            for attempt in range(1, shadow_sample_attempts + 1):
                sample = snapshot_pixels(devtools, "shadow-conflict-globe", f"shadow-sample-{attempt}", want_png=attempt in (1,))
                summary = summarise_sample(sample)
                summary["attempt"] = attempt
                shadow_samples.append(summary)
                log(
                    "SHADOW sample %d: manual_non_black=%s renderloop_non_black=%s layers=%s%s"
                    % (
                        attempt,
                        summary.get("manualRender_nonBlack8Percent"),
                        summary.get("renderLoopFrame_nonBlack8Percent"),
                        summary.get("imageryLayerCount"),
                        f" error={summary.get('error')}" if summary.get("error") else "",
                    )
                )
                score = summary.get("renderLoopFrame_nonBlack8Percent")
                if score is None:
                    score = summary.get("manualRender_nonBlack8Percent")
                shadow_manual = summary.get("manualRender_nonBlack8Percent")
                if isinstance(score, (int, float)) and isinstance(shadow_manual, (int, float)):
                    score = min(score, shadow_manual)
                if isinstance(score, (int, float)) and (shadow_best is None or score > shadow_best["score"]):
                    shadow_best = {"score": score, "attempt": attempt, "sample": sample, "summary": summary}
                if attempt < max(4, args.samples // 2):
                    time.sleep(args.sample_interval)
            shadow_phase["samples"] = shadow_samples
            shadow_phase["best_attempt"] = shadow_best["attempt"] if shadow_best else None
            final_shadow = shadow_best["sample"] if shadow_best else {}
            shadow_phase["final"] = summarise_sample(final_shadow)
            shadow_phase["final_meta"] = final_shadow.get("meta") or {}
            shadow_png_sample = snapshot_pixels(devtools, "shadow-conflict-globe", "shadow-final-png", want_png=True, skip_manual=True) if shadow_phase.get("viewer_ready") else {}
            shadow_phase["canvas_png"] = None
            if shadow_png_sample.get("canvasPngDataUrl"):
                png_path = assets_dir / "shadow_canvas.png"
                try:
                    png_path.write_bytes(base64.b64decode(shadow_png_sample["canvasPngDataUrl"].split(",", 1)[-1]))
                    shadow_phase["canvas_png"] = png_pixel_stats(png_path)
                    shadow_phase["canvas_png"]["path"] = str(png_path)
                except Exception as error:  # noqa: BLE001
                    shadow_phase["canvas_png_error"] = f"{type(error).__name__}: {error}"
            else:
                shadow_phase["canvas_png_error"] = shadow_png_sample.get("canvasPngError") or "no canvas PNG returned"
            shadow_rect = host_rect(devtools, "shadow-conflict-globe")
            shadow_phase["screenshot_full"] = capture_png(devtools, assets_dir / "shadow_full.png")
            if shadow_rect:
                shadow_phase["screenshot_host"] = capture_png(
                    devtools,
                    assets_dir / "shadow_host.png",
                    clip={"x": max(0.0, shadow_rect["x"]), "y": max(0.0, shadow_rect["y"]), "width": shadow_rect["width"], "height": shadow_rect["height"], "scale": 1},
                )
            shadow_canvas_rect = ((shadow_phase.get("final_meta") or {}).get("canvas") or {}).get("rect")
            if isinstance(shadow_canvas_rect, dict) and shadow_canvas_rect.get("width", 0) >= 50:
                shadow_phase["screenshot_canvas"] = capture_png(
                    devtools,
                    assets_dir / "shadow_canvas_screenshot.png",
                    clip={
                        "x": max(0.0, float(shadow_canvas_rect["x"])),
                        "y": max(0.0, float(shadow_canvas_rect["y"])),
                        "width": float(shadow_canvas_rect["width"]),
                        "height": float(shadow_canvas_rect["height"]),
                        "scale": 1,
                    },
                )
            shadow_phase["render_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().renderErrors : []") or [])[:20]
            shadow_phase["imagery_errors"] = (devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot().imageryErrors : []") or [])[:20]
            shadow_phase["network"] = summarize_network(devtools.events, shadow_network_start)
            report["phases"]["shadow_osint"] = shadow_phase
            log(
                "SHADOW: host=#shadow-conflict-globe pixels=%s%% layers=%s screenshot=%s%%"
                % (
                    (shadow_phase["final"] or {}).get("renderLoopFrame_nonBlack8Percent"),
                    (shadow_phase["final"] or {}).get("imageryLayerCount"),
                    (shadow_phase.get("screenshot_host") or {}).get("nonBlack8Percent"),
                )
            )

        # ---- global observations ----
        devtools.drain_events(0.5)
        report["network_all"] = summarize_network(devtools.events, 0)
        console = collect_console(devtools)
        report["console"] = {"messages": console["messages"][:80], "errors": console["errors"][:50], "uncaught": console["uncaught"][:25]}
        report["hook_snapshot"] = devtools.evaluate("window.__qaSnapshot ? window.__qaSnapshot() : null")
        report["csp_violations_total"] = len((report.get("hook_snapshot") or {}).get("violations") or [])
        glob = report["phases"].get("global_watch") or {}
        px = (glob.get("final") or {}).get("renderLoopFrame_nonBlack8Percent")
        shot = (glob.get("screenshot_canvas") or {}).get("nonBlack8Percent")
        render_errors = glob.get("render_errors") or []
        imagery_errors = glob.get("imagery_errors") or []
        report["verdict"] = {
            "global_watch_mode": glob.get("mode"),
            "global_watch_viewer_created": bool((glob.get("final") or {}).get("found")),
            "global_watch_pixels_non_black_percent": px,
            "global_watch_pixels_earth_tone_percent": (glob.get("final") or {}).get("renderLoopFrame_earthTonePercent"),
            "global_watch_pixels_are_black": (px is not None and px < 1.0),
            "global_watch_globe_renders": bool(
                px is not None
                and px >= 90
                and ((glob.get("final") or {}).get("renderLoopFrame_earthTonePercent") or 0) >= 5
                and ((glob.get("final") or {}).get("imageryLayerCount") or 0) >= 1
            ),
            "global_watch_visually_dark": bool(
                px is None or px < 20 or ((glob.get("final") or {}).get("renderLoopFrame_earthTonePercent") or 0) < 1
            ),
            "global_watch_renderloop_and_manual_agree": (
                abs(((glob.get("final") or {}).get("renderLoopFrame_nonBlack8Percent") or 0)
                    - ((glob.get("final") or {}).get("manualRender_nonBlack8Percent") or 0))
                <= 2.0
            ),
            "global_watch_imagery_layers": (glob.get("final") or {}).get("imageryLayerCount"),
            "global_watch_terrain": (glob.get("final") or {}).get("terrainProvider"),
            "global_watch_screenshot_non_black_percent": shot,
            "screenshot_contradicts_pixels": (shot is not None and shot < 1.0 and px is not None and px >= 5.0),
            "cesium_render_errors": render_errors[:5],
            "imagery_provider_errors": imagery_errors[:5],
            "worker_probe_created": (report.get("worker_probe") or {}).get("created"),
            "cesium_workers_global_type": (report.get("worker_probe") or {}).get("cesiumWorkersType"),
            "cesium_worker_script_requests": ((report.get("network_all") or {}).get("local_asset_patterns") or {}).get("Workers"),
            "imagery_tile_requests": ((report.get("network_all") or {}).get("local_asset_patterns") or {}).get("NaturalEarthII"),
            "shader_control_ok": (report.get("webgl_shader_control") or {}).get("ok"),
        }
        worker_violations = [
            violation
            for violation in ((report.get("hook_snapshot") or {}).get("violations") or [])
            if violation.get("directive") == "worker-src"
        ]
        report["verdict"]["worker_csp_violations_total"] = len(worker_violations)
        report["verdict"]["worker_csp_violations_from_cesium"] = sum(
            1 for violation in worker_violations if "Cesium.js" in str(violation.get("sourceFile") or "")
        )
        if isinstance(proxy, FrontendOverrideProxy):
            report["verdict"]["frontend_override_hits"] = proxy.hits
        shadow_phase = report["phases"].get("shadow_osint") or {}
        if shadow_phase:
            report["verdict"]["shadow_osint"] = {                "host": "#shadow-conflict-globe",
                "mode": shadow_phase.get("mode"),
                "host_present": shadow_phase.get("host_present"),
                "viewer_created": bool((shadow_phase.get("final") or {}).get("found")),
                "pixels_non_black_percent": (shadow_phase.get("final") or {}).get("renderLoopFrame_nonBlack8Percent"),
                "earth_tone_percent": (shadow_phase.get("final") or {}).get("renderLoopFrame_earthTonePercent"),
                "globe_renders": bool(
                    ((shadow_phase.get("final") or {}).get("renderLoopFrame_nonBlack8Percent") or 0) >= 50
                    and ((shadow_phase.get("final") or {}).get("renderLoopFrame_earthTonePercent") or 0) >= 5
                ),
                "imagery_layers": (shadow_phase.get("final") or {}).get("imageryLayerCount"),
                "terrain": (shadow_phase.get("final") or {}).get("terrainProvider"),
                "render_errors": (shadow_phase.get("render_errors") or [])[:5],
            }
        shadow_first_phase = report["phases"].get("shadow_osint_shadow_first") or {}
        if shadow_first_phase:
            report["verdict"]["shadow_osint_shadow_first"] = {
                "host": "#shadow-conflict-globe",
                "mode": shadow_first_phase.get("mode"),
                "viewer_created": bool((shadow_first_phase.get("final") or {}).get("found")),
                "pixels_non_black_percent": (shadow_first_phase.get("final") or {}).get("renderLoopFrame_nonBlack8Percent"),
                "earth_tone_percent": (shadow_first_phase.get("final") or {}).get("renderLoopFrame_earthTonePercent"),
                "imagery_layers": (shadow_first_phase.get("final") or {}).get("imageryLayerCount"),
                "terrain": (shadow_first_phase.get("final") or {}).get("terrainProvider"),
            }
        log(f"verdict: {json.dumps(report['verdict'])[:1200]}")
    except SystemExit as error:
        report["fatal"] = str(error)
        exit_code = 1
        log(f"FATAL: {error}")
    except Exception as error:  # noqa: BLE001 - evidence is written even on harness failure
        report["fatal"] = f"{type(error).__name__}: {error}"
        report["traceback"] = traceback.format_exc()[-5000:]
        exit_code = 1
        log(f"FATAL: {error}")
    finally:
        if proxy is not None:
            try:
                if isinstance(proxy, FrontendOverrideProxy):
                    report.setdefault("frontend_override", {})["hits"] = proxy.hits
                proxy.stop()
                if "csp_proxy" in report:
                    report["csp_proxy"]["stopped"] = True
            except Exception as error:  # noqa: BLE001
                report.setdefault("csp_proxy", {})["stop_error"] = f"{type(error).__name__}: {error}"
        if devtools is not None:
            try:
                devtools.call("Browser.close", timeout=5)
            except Exception:  # noqa: BLE001 - browser may already be closing
                pass
            try:
                devtools.close()
            except Exception:  # noqa: BLE001
                pass
        if process is not None:
            stop_process(process)  # handle only, never a process name (AGENTS.md rule 1)
            report["chrome"]["exit_code"] = process.poll()
        if server is not None:
            stop_result = server.stop()
            report["server"]["stop"] = stop_result
            try:
                (run_dir / f"{run_label}.server.log").write_text(server.read_logs(), encoding="utf-8", errors="replace")
            except Exception:  # noqa: BLE001
                pass
            pid = stop_result.get("pid")
            if pid:
                probe = e2e.subprocess.run(
                    ["tasklist", "/FI", f"PID eq {pid}", "/FO", "CSV", "/NH"],
                    capture_output=True,
                    text=True,
                    timeout=20,
                    check=False,
                )
                report["cleanup_pid_still_running"] = "AETHEL" in (probe.stdout or "").upper()
        if args.keep_temp:
            report["cleanup"] = {"temp_kept_at": str(temp_root), "temp_removed": False}
        else:
            shutil.rmtree(temp_root, ignore_errors=True)
            report["cleanup"] = {"temp_removed": not temp_root.exists()}
        report["assets_dir"] = str(assets_dir)
        try:
            evidence_path.write_text(json.dumps(report, indent=2, ensure_ascii=False), encoding="utf-8")
            log(f"wrote {evidence_path}")
        except Exception as error:  # noqa: BLE001
            log(f"could not write evidence: {error}")
    return exit_code


if __name__ == "__main__":
    sys.exit(main())
