// STATUS: DIAMANT VGT SUPREME
// Cesium task workers must stay on the same origin under the shipped CSP.
//
// The shipped Content-Security-Policy ends with `worker-src 'self'` (one definition:
// server_utils.go, localAPIContentSecurityPolicy). Cesium 1.122 embeds its task
// processor code as a base64 bundle in vendor/cesium/Cesium.js and hands it to a
// Worker created from an object URL wrapping that bundle. A `blob:` worker is NOT
// covered by `worker-src 'self'`, so every Cesium task worker was blocked while the 3D
// surface silently stayed black: the task promise never resolves, the level-0 globe
// tiles stay in the load queue, no Natural Earth II tile is ever requested, and the
// canvas only shows the dark star field. WebGL2, the local imagery provider and the
// camera were all fine in that state.
//
// Measured with real gl.readPixels in authenticated server mode (task-36):
//   before: 12.7 % non-black pixels, 0.1 % earth tones, 0 tile requests
//   after:  100 % non-black pixels, 82.3 % earth tones, 8 local tile requests
//
// The Cesium distribution already ships the *same* task processors as ES-module
// worker entry files under vendor/cesium/Workers/ (createVerticesFromHeightmap.js,
// combineGeometry.js, createGeometry.js, transcodeKTX2.js, ...), and module workers
// loaded from a same-origin URL are exactly what `worker-src 'self'` permits. When
// the engine supports ES-module workers (every WebView2/Chromium that runs Cesium
// 1.122) hiding the inline `CESIUM_WORKERS` global makes Cesium take that same-origin
// module path instead of the blocked blob path.
//
// This is a transport choice, not an imagery source: no CDN, no external host, only
// the embedded vendor/cesium/Workers/ files. One location, one spelling: the Global
// Watch renderer and the SHADOW globe both call useSameOriginCesiumWorkers() before
// constructing their Viewer.

export const CESIUM_SAME_ORIGIN_WORKERS_MARKER = 'aethel:cesium-same-origin-workers';

function supportsEsmWorkers(C) {
    try {
        if (C && C.FeatureDetection && typeof C.FeatureDetection.supportsEsmWebWorkers === 'function') {
            return C.FeatureDetection.supportsEsmWebWorkers();
        }
    } catch (_) {
        // fall through: never touch the transport we cannot verify
    }
    return false;
}

/**
 * Route Cesium's task processors through the shipped same-origin worker modules.
 *
 * The inline blob bundle is hidden (not evaluated): the global becomes a getter that
 * keeps returning `undefined`, so `typeof CESIUM_WORKERS` stays "undefined" even if a
 * lazily initialised Cesium module tries to assign it later. When ES-module workers
 * are unavailable the environment is left exactly as found.
 *
 * Never throws; returns a small evidence object for logging/tests.
 */
export function useSameOriginCesiumWorkers(C = window.Cesium) {
    const report = { marker: CESIUM_SAME_ORIGIN_WORKERS_MARKER, changed: false, reason: '' };
    try {
        if (!supportsEsmWorkers(C)) {
            report.reason = 'ES-module workers unsupported; Cesium worker transport left untouched';
            return report;
        }
        if (typeof window.CESIUM_WORKERS === 'undefined') {
            report.reason = 'CESIUM_WORKERS already absent; Cesium uses vendor/cesium/Workers/*.js';
            return report;
        }
        Object.defineProperty(window, 'CESIUM_WORKERS', {
            configurable: true,
            enumerable: false,
            get() { return undefined; },
            set() { /* swallow the inline blob bundle: the same-origin module workers are used */ },
        });
        report.changed = typeof window.CESIUM_WORKERS === 'undefined';
        report.reason = report.changed
            ? 'inline blob worker bundle hidden; Cesium uses vendor/cesium/Workers/*.js (worker-src self)'
            : 'inline worker bundle could not be hidden';
        window.runtime?.LogInfo?.(`[CESIUM_WORKERS] ${report.reason}`);
        return report;
    } catch (error) {
        report.reason = `worker transport unchanged: ${String(error)}`;
        window.runtime?.LogWarning?.(`[CESIUM_WORKERS] ${report.reason}`);
        return report;
    }
}
