package main

import (
	"net/http"
)

// localAPIContentSecurityPolicy is the single definition of the policy every local API,
// embedded asset and SSR response carries in both desktop and server mode.
//
// `script-src 'self' 'wasm-unsafe-eval'` is deliberate and minimal:
//
//   - 'self' only: no inline script, no CDN, no data:/blob: script source. JS eval and
//     `new Function` stay disabled (`unsafe-eval` is NOT present) — a page-injected string
//     still cannot execute as script.
//   - 'wasm-unsafe-eval' only lifts the Content-Security-Policy gate on
//     WebAssembly.compile/instantiate. Cesium 1.122 (vendor/cesium/Cesium.js) ships and
//     initialises WebAssembly task processors (draco_decoder.wasm / basis_transcoder.wasm
//     under vendor/cesium/ThirdParty). Measured in authenticated server mode with the
//     shipped binary: 3 securitypolicyviolation events with blockedURI=wasm-eval at 3D
//     widget init, which surfaced as uncaught CompileError rejections. 'wasm-unsafe-eval'
//     is the narrowest directive that permits exactly those modules and nothing else; the
//     QA evidence for before/after is docs/evidence/qa/server-e2e/.
//
// // `style-src-attr 'unsafe-inline'` is a narrow, script-irrelevant exception: the shipped UI
// // sets many inline style *attributes* (index.html/sphere/cesium modules). With plain
// // `style-src 'self'` Chrome blocked 24-26 of them per load without any script risk being
// // involved. Inline <style> elements stay blocked by `style-src-elem 'self'`.
const localAPIContentSecurityPolicy = "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; style-src-elem 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; manifest-src 'self'; worker-src 'self';"

func setLocalAPIHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains; preload")
	w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
	w.Header().Set("Content-Security-Policy", localAPIContentSecurityPolicy)
	w.Header().Del("Access-Control-Allow-Origin")
}

type secureResponseWriter struct {
	http.ResponseWriter
}

func (w secureResponseWriter) WriteHeader(statusCode int) {
	setLocalAPIHeaders(w.ResponseWriter)
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w secureResponseWriter) Write(data []byte) (int, error) {
	setLocalAPIHeaders(w.ResponseWriter)
	return w.ResponseWriter.Write(data)
}

func (w secureResponseWriter) Flush() {
	setLocalAPIHeaders(w.ResponseWriter)
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}
