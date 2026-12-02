// STATUS: DIAMANT VGT SUPREME
// Real-cause diagnosis for the Cesium 3D surface.
//
// Cesium 1.122 creates its widget with an explicit `webgl2` context request and
// throws "The browser supports WebGL, but initialization failed." when that
// request returns null (see vendor/cesium/Cesium.js CesiumWidget path). WebView2
// can expose WebGLRenderingContext while still refusing WebGL2 when the GPU/ANGLE
// path is blocked. Probing here lets the fallback banner state the actual reason
// instead of Cesium's generic message.

const WEBGL_PROBE_OPTIONS = Object.freeze({
  alpha: false,
  depth: true,
  stencil: false,
  antialias: false,
  premultipliedAlpha: true,
  preserveDrawingBuffer: false,
  failIfMajorPerformanceCaveat: false,
});

function releaseProbeContext(context) {
  try {
    context?.getExtension?.('WEBGL_lose_context')?.loseContext?.();
  } catch (_) {}
}

/**
 * Return '' when a Cesium 1.122 WebGL2 surface is expected to initialise,
 * otherwise a German diagnosis of the real blocker.
 */
export function webglUnavailableReason() {
  try {
    if (typeof window === 'undefined' || typeof document === 'undefined') {
      return 'Kein Browser-Kontext: DOM-API fehlt.';
    }
    if (!window.Cesium) {
      return 'Cesium-Runtime nicht geladen (vendor/cesium/Cesium.js fehlt oder ist blockiert).';
    }
    if (typeof WebGLRenderingContext === 'undefined') {
      return 'Der Browser stellt keine WebGL-API bereit (WebGLRenderingContext fehlt).';
    }
    const probeCanvas = document.createElement('canvas');
    let webgl2 = null;
    let failure = '';
    try {
      webgl2 = probeCanvas.getContext('webgl2', WEBGL_PROBE_OPTIONS)
        || document.createElement('canvas').getContext('webgl2');
    } catch (error) {
      failure = error instanceof Error ? error.message : String(error || '');
    }
    if (webgl2) {
      releaseProbeContext(webgl2);
      return '';
    }
    let webgl1 = null;
    try {
      const c1 = document.createElement('canvas');
      webgl1 = c1.getContext('webgl', WEBGL_PROBE_OPTIONS)
        || c1.getContext('experimental-webgl', WEBGL_PROBE_OPTIONS);
    } catch (_) {}
    releaseProbeContext(webgl1);
    if (failure) {
      return `WebGL2-Kontext-Erzeugung warf einen Fehler: ${failure}`;
    }
    if (webgl1) {
      return 'Nur WebGL1 verfügbar — Cesium 1.122 initialisiert die 3D-Ansicht ausschließlich mit WebGL2.';
    }
    return 'WebGL2-Kontext nicht verfügbar — GPU/ANGLE in WebView2 liefert kein hardwarebeschleunigtes WebGL2 (Hardware-Beschleunigung aus, GPU-Treiber gesperrt oder Remotedesktop-Sitzung).';
  } catch (error) {
    return `WebGL-Prüfung fehlgeschlagen: ${error instanceof Error ? error.message : String(error)}`;
  }
}
