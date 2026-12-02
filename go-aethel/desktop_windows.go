//go:build windows

// STATUS: DIAMANT VGT SUPREME
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// pruneStaleWebView2GPUCache clears compiled Chromium GPU/shader caches when EdgeWebView2
// updates to a new version (or when AETHEL_RESET_GPU_CACHE=1). Stale Dawn/ANGLE shader blobs
// across WebView2 upgrades trigger repeated GPU process crashes (--gpu-recent-crash-count=3)
// that drop hardware WebGL2 and leave Cesium white.
func pruneStaleWebView2GPUCache() {
	appData, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(appData) == "" {
		return
	}
	ebWebViewDir := filepath.Join(appData, "AETHEL.exe", "EBWebView")
	forceReset := strings.EqualFold(strings.TrimSpace(os.Getenv("AETHEL_RESET_GPU_CACHE")), "1")
	pruneWebView2GPUCacheDir(ebWebViewDir, forceReset)
}

func pruneWebView2GPUCacheDir(ebWebViewDir string, forceReset bool) {
	if info, statErr := os.Stat(ebWebViewDir); statErr != nil || !info.IsDir() {
		return
	}
	versionBytes, verErr := os.ReadFile(filepath.Join(ebWebViewDir, "Last Version"))
	currentVersion := strings.TrimSpace(string(versionBytes))
	if !forceReset && (verErr != nil || currentVersion == "") {
		return
	}
	markerPath := filepath.Join(ebWebViewDir, ".aethel_gpu_cache_ver")
	if !forceReset {
		if markerBytes, mErr := os.ReadFile(markerPath); mErr == nil && strings.TrimSpace(string(markerBytes)) == currentVersion {
			return
		}
	}
	// Respect any active WebView2 lockfile so another running instance is never disturbed.
	lockPath := filepath.Join(ebWebViewDir, "lockfile")
	if _, lErr := os.Stat(lockPath); lErr == nil {
		if rErr := os.Rename(lockPath, lockPath); rErr != nil {
			return
		}
	}
	cacheDirs := []string{
		filepath.Join(ebWebViewDir, "ShaderCache"),
		filepath.Join(ebWebViewDir, "GraphiteDawnCache"),
		filepath.Join(ebWebViewDir, "GrShaderCache"),
		filepath.Join(ebWebViewDir, "GPUPersistentCache"),
		filepath.Join(ebWebViewDir, "Default", "GPUCache"),
		filepath.Join(ebWebViewDir, "Default", "DawnGraphiteCache"),
		filepath.Join(ebWebViewDir, "Default", "DawnWebGPUCache"),
	}
	cleanOk := true
	for _, dir := range cacheDirs {
		if rmErr := os.RemoveAll(dir); rmErr != nil && !os.IsNotExist(rmErr) {
			cleanOk = false
			fmt.Fprintf(os.Stderr, "[WEBVIEW2_GPU_HYGIENE] failed to clear %s: %v\n", dir, rmErr)
		}
	}
	if cleanOk && currentVersion != "" && filepath.Base(markerPath) == ".aethel_gpu_cache_ver" {
		// #nosec G703 -- markerPath is anchored to os.UserConfigDir()/AETHEL.exe/EBWebView with a fixed filename.
		if wErr := os.WriteFile(filepath.Clean(markerPath), []byte(currentVersion+"\n"), 0o600); wErr != nil {
			fmt.Fprintf(os.Stderr, "[WEBVIEW2_GPU_HYGIENE] failed to write version marker %s: %v\n", markerPath, wErr)
		}
	}
}

func runDesktopWindow(app *App, sub fs.FS) error {
	pruneStaleWebView2GPUCache()
	// Ensure WebView2 uses ANGLE D3D11 for WebGL2 on Windows instead of falling back to blocked
	// or broken DirectComposition / D3D11on12 paths that render a blank white canvas.
	// Set AETHEL_WEBGL_MODE=software to force WARP/SwiftShader if a host GPU driver still misbehaves.
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") == "" {
		args := "--ignore-gpu-blocklist --enable-webgl --use-gl=angle --use-angle=d3d11 --disable-direct-composition-video-overlays"
		if strings.EqualFold(strings.TrimSpace(os.Getenv("AETHEL_WEBGL_MODE")), "software") {
			args = "--enable-webgl --use-gl=angle --use-angle=swiftshader-webgl --enable-unsafe-swiftshader"
		}
		_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", args)
	}
	return wails.Run(&options.App{
		Title:             "VGT AETHEL",
		Width:             1440,
		Height:            900,
		MinWidth:          1024,
		MinHeight:         700,
		DisableResize:     false,
		Frameless:         true,
		StartHidden:       false,
		HideWindowOnClose: false,
		BackgroundColour:  &options.RGBA{R: 8, G: 8, B: 18, A: 255},
		AssetServer: &assetserver.Options{
			Assets:  sub,
			Handler: APIHandler,
		},
		OnStartup:     app.startup,
		OnDomReady:    app.domReady,
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		Bind: []interface{}{
			app,
		},
		Windows: &windows.Options{
			WebviewIsTransparent: false,
			WindowIsTranslucent:  false,
			DisableWindowIcon:    false,
			Theme:                windows.Dark,
			// Hardware WebGL is required for Cesium 3D: Cesium 1.122 requests a
			// WebGL2 context and cannot initialise on the software path. Keep the
			// GPU path explicitly enabled instead of relying on the default, so a
			// future Wails default change cannot silently degrade the 3D globe to
			// "The browser supports WebGL, but initialization failed."
			WebviewGpuIsDisabled: false,
		},
	})
}

func platformHideWindow(ctx context.Context) {
	if ctx != nil {
		runtime.Hide(ctx)
	}
}

func platformShowWindow(ctx context.Context) {
	if ctx != nil {
		runtime.Show(ctx)
	}
}

func platformOpenDirectoryDialog(ctx context.Context, title string) (string, error) {
	if ctx == nil {
		return "", nil
	}
	return runtime.OpenDirectoryDialog(ctx, runtime.OpenDialogOptions{
		Title: title,
	})
}

func platformWindowMinimise(ctx context.Context) {
	if ctx != nil {
		runtime.WindowMinimise(ctx)
	}
}

func platformWindowToggleMaximise(ctx context.Context) {
	if ctx != nil {
		runtime.WindowToggleMaximise(ctx)
	}
}

func platformWindowClose(ctx context.Context) {
	if ctx != nil {
		runtime.Quit(ctx)
	}
}

func platformWindowIsMaximised(ctx context.Context) bool {
	if ctx != nil {
		return runtime.WindowIsMaximised(ctx)
	}
	return false
}
