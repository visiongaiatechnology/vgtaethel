// Loaded as a classic script, synchronously, immediately before vendor/cesium/Cesium.js.
//
// Server mode ships `script-src 'self'` and no `unsafe-inline`, so setting this value in
// an inline <script> was a CSP violation: the browser refused the assignment and Cesium
// then fell back to a base URL it could not derive. The value belongs in a local asset
// that the policy already permits, and it must execute before Cesium reads it.
window.CESIUM_BASE_URL = 'vendor/cesium/';
