import { IGeoRenderer, RENDERER_MODES, SENSOR_SHADERS } from './renderer_interface.js';
import { GeoCameraController } from './geo_camera_controller.js';
import { GeoEntityRenderer } from './geo_entity_renderer.js';
import { GeoLayerManager } from './geo_layer_manager.js';
import { MAP_PROVIDERS, sharedSceneState } from './geo_scene_state.js';
import { loadGlobalWatchPreferences } from '../global_watch_preferences.js';
import { normalizeGeoQualityProfile } from './quality_profiles.js';
import { RenderGovernor } from './render_governor.js';
import { GeoPerformanceController } from './performance_controller.js';
import { loadLocalWorldAtlas } from '../osint/texture_atlas.js';
import { percentFromInteger } from '../osint/confidence.js';
import { webglUnavailableReason } from './globe_fallback.js';
import { useSameOriginCesiumWorkers } from './local_worker_transport.js';
import { watchViewActivity, registerVisibilityPausable, isViewActive } from '../perf_lifecycle.js';
import { rendererSelectionAndShaderMethods } from './enhanced_cesium_selection_shaders.js';

/**
 * EnhancedCesiumRenderer:
 * High-fidelity 3D Geospatial Engine (God's Eye View Architecture).
 * Enables seamless transition from Planetary orbit down to building-scale 3D inspection (< 1km).
 */
export class EnhancedCesiumRenderer extends IGeoRenderer {
  constructor(container, options = {}) {
    super(container, options);
    this.mode = RENDERER_MODES.CESIUM_3D;
    this.viewer = null;
    this.stageDiv = null;
    this.hudEl = null;
    this.entities = [];
    this.relations = [];
    this.sceneState = options.sceneState || sharedSceneState;

    this.cameraController = new GeoCameraController(null, this.sceneState);
    this.entityRenderer = new GeoEntityRenderer(null, this.sceneState);
    this.layerManager = new GeoLayerManager(null, this.sceneState);

    this.activeShader = SENSOR_SHADERS.NORMAL;
    this.postProcessStage = null;
    this.telemetryInterval = null;
    this.screenHandler = null;
    this.renderGovernor = null;
    this.performanceController = null;
    this.lifecycleCleanup = [];
    this.budgetLevel = 0;
    this.lastInitializationError = '';
    this.onFatalRenderIssue = typeof options.onFatalRenderIssue === 'function' ? options.onFatalRenderIssue : null;
    this.workerTransport = null;
    this.qualityProfile = this.resolveQualityProfile();
  }

  async init() {
    await loadLocalWorldAtlas(() => this.renderGovernor?.request('world-atlas'));
    // 1. Prepare the exclusive Cesium viewport.
    this.stageDiv = document.getElementById('cesium-3d-stage');
    if (!this.stageDiv) {
      this.stageDiv = document.createElement('div');
      this.stageDiv.id = 'cesium-3d-stage';
      this.stageDiv.className = 'cesium-stage-container';
      this.stageDiv.style.cssText = 'position:absolute; inset:0; width:100%; height:100%; background:#020409; border-radius:6px; overflow:hidden; z-index:2;';
      this.container.appendChild(this.stageDiv);
    } else {
      this.stageDiv.style.display = 'block';
      this.stageDiv.innerHTML = '';
    }

    // 2. Mount Telemetry HUD (styled via global-watch.css so it never hides behind side panels)
    this.hudEl = document.createElement('div');
    this.hudEl.className = 'cesium-tactical-hud font-mono';
    this.hudEl.innerHTML = `
      <div class="cesium-tactical-hud-bar">
        <span class="cesium-tactical-hud-title">◈ AETHEL ENHANCED 3D // GEOINT</span>
        <span id="cesium-hud-telemetry" class="cesium-tactical-hud-telemetry">ALT: 4,500 km · SCALE: CONTINENT</span>
        <span id="cesium-hud-provider" class="cesium-tactical-hud-provider">PROVIDER: LOCAL NATURALEARTHII (OFFLINE)</span>
        <span id="cesium-hud-shader" class="cesium-tactical-hud-shader">SENSOR: NORMAL</span>
      </div>
    `;
    this.stageDiv.appendChild(this.hudEl);

    // 3. Ensure Cesium JS is available
    await this.ensureCesium();

    const C = window.Cesium;
    if (!C) {
      this.lastInitializationError = 'Cesium-Runtime nicht geladen (vendor/cesium/Cesium.js fehlt oder ist blockiert).';
      console.error('[CESIUM] Cesium library unavailable');
      window.runtime?.LogError?.(`[CESIUM] ${this.lastInitializationError}`);
      return false;
    }

    // Cesium 1.122 requires a WebGL2 context. Probe it before constructing the
    // widget so the real blocker is reported instead of Cesium's generic
    // "The browser supports WebGL, but initialization failed." error panel.
    const webglProblem = webglUnavailableReason();
    if (webglProblem) {
      this.lastInitializationError = webglProblem;
      console.error('[CESIUM] 3D unavailable:', webglProblem);
      window.runtime?.LogError?.(`[CESIUM] ${webglProblem}`);
      return false;
    }

    // The shipped CSP carries `worker-src 'self'`, which blocks Cesium's inline
    // blob: worker bundle. Without its task processors the globe surface never
    // leaves the tile load queue (black canvas). Switch to the shipped same-origin
    // worker modules before the widget is constructed.
    this.workerTransport = useSameOriginCesiumWorkers(C);

    try {
      this.viewer = new C.Viewer(this.stageDiv, {
        animation: false,
        baseLayerPicker: false,
        fullscreenButton: false,
        geocoder: false,
        homeButton: false,
        infoBox: false,
        sceneModePicker: false,
        selectionIndicator: false,
        timeline: false,
        navigationHelpButton: false,
        scene3DOnly: true,
        baseLayer: false,
        requestRenderMode: true,
        maximumRenderTimeChange: Number.POSITIVE_INFINITY,
        contextOptions: {
          requestWebgl1: false,
          webgl: {
            // alpha:true + antialias:false prevents WebView2/AMD ANGLE D3D11 from promoting
            // the canvas to an opaque MSAA DXGI swapchain that resolves to solid #FFFFFF.
            alpha: true,
            premultipliedAlpha: true,
            depth: true,
            stencil: false,
            antialias: false,
            preserveDrawingBuffer: false,
            failIfMajorPerformanceCaveat: false,
          },
        },
      });

      // Suppress blocking modal error panel and log gracefully instead
      if (this.viewer.cesiumWidget) {
        this.viewer.cesiumWidget.showErrorPanel = (title, message, error) => {
          console.warn('[CESIUM_NON_FATAL_WARNING]', title, message, error);
        };
      }

      const scene = this.viewer.scene;
      this.renderGovernor = new RenderGovernor(scene);
      this.applyQualityProfile(this.qualityProfile);
      scene.backgroundColor = C.Color.fromCssColorString('#030812');
      if (scene.skyBox) scene.skyBox.show = true;
      scene.globe.show = true;
      scene.globe.enableLighting = false;
      scene.globe.baseColor = C.Color.fromCssColorString('#0a1a35');
      scene.globe.depthTestAgainstTerrain = false;
      // Keep HDR off: HDR RGBA16F + WebView2 ANGLE D3D11 alpha/MSAA resolves to solid white on Windows GPUs.
      scene.highDynamicRange = false;
      if (scene.globe) scene.globe.atmosphereBrightnessShift = 0.08;
      if (scene.renderError?.addEventListener) {
        this.lifecycleCleanup.push(scene.renderError.addEventListener((_scene, err) => {
          console.error('[CESIUM_RENDER_ERROR]', err);
          this.lastInitializationError = `Cesium RenderError: ${err?.message || String(err)}`;
        }));
      }
      if (scene.canvas) {
        let contextLostTimer = null;
        let contextLossCount = 0;
        const clearLostTimer = () => {
          if (contextLostTimer) {
            clearTimeout(contextLostTimer);
            contextLostTimer = null;
          }
        };
        const onContextLost = (ev) => {
          ev.preventDefault();
          contextLossCount += 1;
          this.lastInitializationError = 'WebGL2-Kontext während des Renderings verloren.';
          console.warn('[CESIUM] WebGL2 context lost (#%d)', contextLossCount);
          clearLostTimer();
          const triggerFallback = () => {
            contextLostTimer = null;
            const currentGl = scene.context?._gl || scene.canvas?.getContext?.('webgl2');
            if (!currentGl || currentGl.isContextLost() || contextLossCount >= 2) {
              this.onFatalRenderIssue?.(
                'WebGL2-GPU-Kontext abgestürzt (White-Canvas/Sad-Face verhindert) — 2D-Fallback aktiv.',
              );
            }
          };
          // If GPU crashes twice or fails to restore within 1400ms, replace dead canvas cleanly.
          contextLostTimer = setTimeout(triggerFallback, contextLossCount >= 2 ? 120 : 1400);
        };
        const onContextRestored = () => {
          clearLostTimer();
          this.lastInitializationError = '';
          console.info('[CESIUM] WebGL2 context restored');
          try {
            this.viewer?.resize?.();
            scene.requestRender?.();
          } catch (_) {}
        };
        scene.canvas.addEventListener('webglcontextlost', onContextLost);
        scene.canvas.addEventListener('webglcontextrestored', onContextRestored);
        this.lifecycleCleanup.push(() => {
          clearLostTimer();
          scene.canvas?.removeEventListener('webglcontextlost', onContextLost);
          scene.canvas?.removeEventListener('webglcontextrestored', onContextRestored);
        });
      }

      // Connect sub-managers
      this.cameraController.setViewer(this.viewer);
      this.entityRenderer.setViewer(this.viewer);
      this.layerManager.setViewer(this.viewer);

      // Restore the persisted provider; the layer manager performs a safe ArcGIS fallback.
      await this.layerManager.setMapProvider(this.sceneState.mapProvider || MAP_PROVIDERS.ARCGIS_SATELLITE);

      // Initial camera positioning: Europe / Germany overview, centered, facing Earth
      const cam = this.sceneState.camera;
      const initialLat = cam.lat || 50.9375;
      const initialLon = cam.lon || 6.9603;
      const initialAlt = Math.min(6000000, Math.max(1000000, cam.altitude || 4000000));
      const initialPitch = -85;

      this.viewer.camera.setView({
        destination: C.Cartesian3.fromDegrees(initialLon, initialLat, initialAlt),
        orientation: {
          heading: C.Math.toRadians(cam.heading || 0),
          pitch: C.Math.toRadians(initialPitch),
          roll: 0.0,
        },
      });

      // Handle Entity Click
      this.screenHandler = new C.ScreenSpaceEventHandler(scene.canvas);
      this.screenHandler.setInputAction((movement) => {
        const picked = scene.pick(movement.position);
        if (C.defined(picked) && picked.id && picked.id._aethelEntity) {
          const ent = picked.id._aethelEntity;
          const selected = this.entitySelection(ent);
          this.sceneState.setSelectedEntity(selected);
          this.onSelectEntity(selected);
          this.focusPickedEntity(ent);
        } else if (C.defined(picked) && picked.id && picked.id._aethelRelation) {
          const relation = picked.id._aethelRelation;
          const selected = this.relationSelection(relation);
          this.sceneState.setSelectedEntity(selected);
          this.onSelectEntity(selected);
          this.cameraController.flyTo(selected.lat, selected.lon, 700000, -60, 0, 1.2);
        }
      }, C.ScreenSpaceEventType.LEFT_CLICK);

      let releaseCameraHold = null;
      this.lifecycleCleanup.push(this.viewer.camera.moveStart.addEventListener(() => {
        if (!releaseCameraHold && this.renderGovernor) releaseCameraHold = this.renderGovernor.hold('camera');
      }));
      this.lifecycleCleanup.push(this.viewer.camera.moveEnd.addEventListener(() => {
        if (releaseCameraHold) releaseCameraHold();
        releaseCameraHold = null;
        const cartographic = this.viewer.camera.positionCartographic;
        this.sceneState.updateCamera(
          C.Math.toDegrees(cartographic.latitude), C.Math.toDegrees(cartographic.longitude), cartographic.height,
          C.Math.toDegrees(this.viewer.camera.heading), C.Math.toDegrees(this.viewer.camera.pitch), C.Math.toDegrees(this.viewer.camera.roll),
        );
        this.entityRenderer.applyCameraLOD(cartographic.height);
        this.renderGovernor?.request('camera-end');
      }));
      this.viewer.camera.percentageChanged = 0.015;
      this.lifecycleCleanup.push(this.viewer.camera.changed.addEventListener(() => {
        const height = this.viewer?.camera?.positionCartographic?.height;
        if (Number.isFinite(height)) this.entityRenderer.applyCameraLOD(height);
      }));
      const onVisibilityChange = () => {
        if (!document.hidden) this.renderGovernor?.request('document-visible');
      };
      document.addEventListener('visibilitychange', onVisibilityChange);
      this.lifecycleCleanup.push(() => document.removeEventListener('visibilitychange', onVisibilityChange));
      const onPreferences = (event) => this.applyPreferences(event.detail || loadGlobalWatchPreferences());
      window.addEventListener('aethel:global-watch-preferences', onPreferences);
      this.lifecycleCleanup.push(() => window.removeEventListener('aethel:global-watch-preferences', onPreferences));
      this.lifecycleCleanup.push(this.sceneState.subscribe((event, state) => {
        if (event === 'provider') {
          const provider = document.getElementById('cesium-hud-provider');
          if (provider) provider.textContent = `PROVIDER: ${state.mapProvider} · ${state.providerStatus}`;
        }
        if (event === 'layers' || event === 'filters' || event === 'time-window' || event === 'selection' || event === 'tracking') {
          if (this.viewer && this.viewer.scene && this.viewer.scene.globe) {
            this.viewer.scene.globe.enableLighting = false;
          }
          this.entityRenderer.sync(this.entities, state.layers, this.relations);
        }
        this.renderGovernor?.request(`scene-state:${event}`);
      }));

      // Pause the Cesium render loop while the Global Watch view is inactive or
      // the window is hidden: a display:none WebGL loop spends the whole shell's
      // frame budget for invisible pixels.
      const renderView = document.getElementById('view-global-watch') || this.container;
      const stopRenderLoop = () => {
        if (this.viewer) this.viewer.useDefaultRenderLoop = false;
      };
      const startRenderLoop = () => {
        if (!this.viewer) return;
        this.viewer.useDefaultRenderLoop = true;
        this.viewer.resize?.();
        this.renderGovernor?.request?.('view-active');
        this.viewer.scene?.requestRender?.();
      };
      this.lifecycleCleanup.push(
        watchViewActivity(renderView, { onActive: startRenderLoop, onInactive: stopRenderLoop }),
        registerVisibilityPausable({ pause: stopRenderLoop, resume: startRenderLoop }),
      );
      if (!isViewActive(renderView)) stopRenderLoop();

      this.performanceController = new GeoPerformanceController(this.viewer, (level) => {
        this.budgetLevel = level;
        this.sceneState.setQuality(this.qualityProfile.name, level, this.qualityProfile.dynamicQuality);
        this.applyQualityProfile(this.qualityProfile, level);
      });
      this.performanceController.start(this.qualityProfile);
      this.applyPreferences(loadGlobalWatchPreferences());
      this.entityRenderer.applyCameraLOD(initialAlt);

      // Start Telemetry HUD Loop & WebView2 white-canvas guard
      this.startTelemetryLoop();
      this.startWhiteCanvasWatchdog(scene);
      this.entityRenderer.sync(this.entities, this.sceneState.layers, this.relations);
      this.renderGovernor.request('initialized');
      return true;
    } catch (err) {
      console.error('[CESIUM] Initialization failed:', err);
      this.lastInitializationError = err instanceof Error ? `${err.name}: ${err.message}` : String(err || 'Unknown initialization error');
      window.runtime?.LogError?.(`[CESIUM] ${this.lastInitializationError}`);
      this.destroy();
      return false;
    }
  }

  resolveQualityProfile(preferences = loadGlobalWatchPreferences()) {
    const custom = preferences.renderQuality === 'custom';
    return normalizeGeoQualityProfile(preferences.renderQuality, {
      targetFPS: custom ? preferences.targetFPS : undefined,
      maxVisibleEntities: custom ? preferences.max3DEntities : undefined,
      atmosphere: custom ? preferences.enableAtmosphere : undefined,
      postProcessing: custom ? preferences.postProcessing : undefined,
      dynamicQuality: preferences.dynamicQuality,
      maximumScreenSpaceError: custom ? preferences.maximumScreenSpaceError : undefined,
      entityDrawDistance: custom ? preferences.entityDrawDistance : undefined,
      labelDistance: custom ? preferences.labelDrawDistance : undefined,
      modelDrawDistance: custom ? preferences.modelDrawDistance : undefined,
      trailPoints: custom ? preferences.trailLength : undefined,
      trailDensity: custom ? preferences.trailDensity : undefined,
      terrainQuality: custom ? preferences.terrainQuality : undefined,
      tilesQuality: custom ? preferences.tilesQuality : undefined,
      dynamicScreenSpaceError: custom ? preferences.dynamicScreenSpaceError : undefined,
      antiAliasing: custom ? preferences.antiAliasing : undefined,
      fog: custom ? preferences.fog : undefined,
      shadows: custom ? preferences.shadows : undefined,
      lighting: custom ? preferences.lighting : undefined,
      highResolutionTextures: custom ? preferences.highResolutionTextures : undefined,
      sensorEffects: custom ? preferences.sensorEffects : undefined,
      hudDensity: custom ? preferences.hudDensity : undefined,
      automaticLOD: preferences.automaticLOD,
      clustering: custom ? preferences.geoClustering : undefined,
      postProcessingLevel: custom ? preferences.postProcessingLevel : undefined,
    });
  }

  applyPreferences(preferences) {
    this.qualityProfile = this.resolveQualityProfile(preferences);
    this.performanceController?.updateProfile(this.qualityProfile);
    this.applyQualityProfile(this.qualityProfile, 0);
    this.entityRenderer.setOptions({
      quality: this.qualityProfile,
      trails: preferences.enableTrails !== false,
      relations: preferences.enableConflictTensions !== false,
      visibility: {
        riskOverlayMinAltitude: preferences.riskOverlayMinAltitude,
        satelliteMinAltitude: preferences.satelliteMinAltitude,
        aircraftMaxAltitude: preferences.aircraftMaxAltitude,
        vesselMaxAltitude: preferences.vesselMaxAltitude,
        cameraMaxAltitude: preferences.cameraMaxAltitude,
        hazardMaxAltitude: preferences.hazardMaxAltitude,
        cityMaxAltitude: preferences.cityMaxAltitude,
        relationMinAltitude: preferences.relationMinAltitude,
        relationMaxAltitude: preferences.relationMaxAltitude,
      },
    });
    this.layerManager.applyQualityProfile(this.qualityProfile, preferences.maximumNetworkRequests);
    this.entityRenderer.sync(this.entities, this.sceneState.layers, this.relations);
    const diagnostics = document.getElementById('cesium-hud-telemetry');
    if (diagnostics) diagnostics.style.display = preferences.diagnosticsHUD === true ? '' : 'none';
    if (this.hudEl) this.hudEl.dataset.density = this.qualityProfile.hudDensity;
    this.applyShader(this.activeShader);
    this.renderGovernor?.request('quality-preferences');
  }

  applyQualityProfile(profile, budgetLevel = 0) {
    if (!this.viewer || !profile) return;
    const scene = this.viewer.scene;
    const scalePenalty = budgetLevel * 0.12;
    this.viewer.targetFrameRate = Math.max(15, profile.targetFPS - budgetLevel * 8);
    this.viewer.resolutionScale = Math.max(0.5, profile.resolutionScale - scalePenalty);
    scene.globe.maximumScreenSpaceError = profile.maximumScreenSpaceError + budgetLevel * 1.5;
    scene.globe.enableLighting = false;
    scene.globe.showGroundAtmosphere = profile.atmosphere && budgetLevel < 2;
    scene.fog.enabled = profile.fog && profile.atmosphere && budgetLevel < 3;
    scene.shadowMap.enabled = profile.shadows && budgetLevel === 0;
    if (Number.isFinite(scene.msaaSamples)) scene.msaaSamples = 1;
    scene.highDynamicRange = false;
    scene.globe.tileCacheSize = profile.highResolutionTextures && budgetLevel === 0 ? 300 : 100;
    this.entityRenderer.setOptions({ quality: profile, budgetLevel });
    this.renderGovernor?.request('quality-budget');
  }

  resize() {
    if (this.viewer && this.viewer.resize) {
      this.viewer.resize();
    }
  }

  /** Detect solid white WebGL2 swapchain output inside postRender before buffer swap. */
  startWhiteCanvasWatchdog(scene) {
    if (!scene?.postRender?.addEventListener || !this.onFatalRenderIssue) return;
    const gl = scene.context?._gl || scene.canvas?.getContext?.('webgl2');
    if (!gl || typeof gl.readPixels !== 'function') return;
    const sample = new Uint8Array(4);
    let lastProbeAt = 0;
    let whiteStreak = 0;
    let frames = 0;
    let triggered = false;
    const pts = [[0.5, 0.5], [0.22, 0.28], [0.78, 0.28], [0.22, 0.72], [0.78, 0.72]];
    const detach = scene.postRender.addEventListener(() => {
      if (triggered) return;
      frames++;
      const now = performance.now();
      const cadence = frames < 8 ? 500 : 3500;
      if (frames < 3 || now - lastProbeAt < cadence) return;
      lastProbeAt = now;
      if (gl.isContextLost?.()) {
        triggered = true;
        queueMicrotask(() => this.onFatalRenderIssue?.('WebGL2-Kontext verloren — wechsle automatisch auf 2D-Projektion.'));
        return;
      }
      const w = gl.drawingBufferWidth || scene.canvas?.width || 0;
      const h = gl.drawingBufferHeight || scene.canvas?.height || 0;
      if (w < 32 || h < 32) return;
      let allWhite = true;
      for (const [fx, fy] of pts) {
        gl.readPixels(Math.floor(w * fx), Math.floor(h * fy), 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, sample);
        if (sample[0] < 246 || sample[1] < 246 || sample[2] < 246) {
          allWhite = false;
          break;
        }
      }
      whiteStreak = allWhite ? whiteStreak + 1 : 0;
      if (whiteStreak >= 3) {
        triggered = true;
        const msg = 'WebView2/GPU liefert ein weißes WebGL2-Bild — wechsle automatisch auf 2D-Projektion.';
        console.warn('[CESIUM] Solid white framebuffer detected, activating 2D fallback.');
        queueMicrotask(() => this.onFatalRenderIssue?.(msg));
      }
    });
    this.lifecycleCleanup.push(detach);
  }

  destroy() {
    if (this.telemetryInterval) {
      clearTimeout(this.telemetryInterval);
      this.telemetryInterval = null;
    }
    this.performanceController?.stop();
    this.performanceController = null;
    if (this.screenHandler && !this.screenHandler.isDestroyed()) this.screenHandler.destroy();
    this.screenHandler = null;
    for (const cleanup of this.lifecycleCleanup.splice(0)) {
      try { if (typeof cleanup === 'function') cleanup(); } catch (_) {}
    }
    this.entityRenderer.clear();
    this.cameraController.destroy();
    this.layerManager.destroy();
    this.renderGovernor?.destroy();
    this.renderGovernor = null;
    if (this.viewer) {
      try {
        this.viewer.destroy();
      } catch (_) {}
      this.viewer = null;
    }
    if (this.stageDiv) {
      this.stageDiv.style.display = 'none';
    }
  }
}

for (const [name, method] of Object.entries(rendererSelectionAndShaderMethods)) {
  Object.defineProperty(EnhancedCesiumRenderer.prototype, name, { value: method, writable: true, configurable: true });
}
