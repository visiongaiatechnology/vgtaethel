// STATUS: DIAMANT VGT SUPREME
// Same-origin geospatial imagery tile proxy for Cesium 3D.
// Keeps the browser strict same-origin ('self' under CSP) while delivering
// crisp high-resolution satellite/vector basemaps (Esri World Imagery, CARTO,
// optional Cesium Ion) and cleanly falling back to embedded Natural Earth II
// when offline.
package handlers

import (
	"container/list"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tileCacheMaxEntries = 320
	tileCacheTTL        = 6 * time.Hour
	tileMaxBytes        = 2 << 20 // 2 MiB max per tile
)

type cachedTile struct {
	key         string
	body        []byte
	contentType string
	fetchedAt   time.Time
}

var (
	tileHTTPClient = &http.Client{Timeout: 5 * time.Second}
	tileCacheMu    sync.Mutex
	tileCacheOrder = list.New()
	tileCacheMap   = map[string]*list.Element{}

	tileIonMu       sync.Mutex
	tileIonEndpoint struct {
		urlTemplate string
		accessToken string
		expiresAt   time.Time
	}
)

var allowedTileUpstreams = map[string]func(z, x, y int) string{
	"arcgis_satellite": func(z, x, y int) string {
		return fmt.Sprintf("https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/%d/%d/%d", z, y, x)
	},
	"carto_dark": func(z, x, y int) string {
		return fmt.Sprintf("https://a.basemaps.cartocdn.com/rastertiles/dark_all/%d/%d/%d.png", z, x, y)
	},
	"carto_voyager": func(z, x, y int) string {
		return fmt.Sprintf("https://a.basemaps.cartocdn.com/rastertiles/voyager/%d/%d/%d@2x.png", z, x, y)
	},
	"google_3d": func(z, x, y int) string {
		return fmt.Sprintf("https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/%d/%d/%d", z, y, x)
	},
}

func resolveCesiumIonTileURL(z, x, y int) (urlStr, bearer string, ok bool) {
	token := strings.TrimSpace(os.Getenv("CESIUM_ION_TOKEN"))
	if token == "" {
		return "", "", false
	}
	tileIonMu.Lock()
	if tileIonEndpoint.urlTemplate != "" && time.Now().Before(tileIonEndpoint.expiresAt) {
		tpl := tileIonEndpoint.urlTemplate
		at := tileIonEndpoint.accessToken
		tileIonMu.Unlock()
		return buildIonTile(tpl, z, x, y), at, true
	}
	tileIonMu.Unlock()

	req, err := http.NewRequest(http.MethodGet, "https://api.cesium.com/v1/assets/2/endpoint", nil)
	if err != nil {
		return "", "", false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := tileHTTPClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return "", "", false
	}
	defer func() { _ = resp.Body.Close() }()
	var payload struct {
		URL         string `json:"url"`
		AccessToken string `json:"accessToken"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil || payload.URL == "" {
		return "", "", false
	}
	tpl := strings.TrimRight(payload.URL, "/") + "/{z}/{x}/{y}.jpg"
	tileIonMu.Lock()
	tileIonEndpoint.urlTemplate = tpl
	tileIonEndpoint.accessToken = payload.AccessToken
	tileIonEndpoint.expiresAt = time.Now().Add(30 * time.Minute)
	tileIonMu.Unlock()
	return buildIonTile(tpl, z, x, y), payload.AccessToken, true
}

func allowedTileUpstreamURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	switch host {
	case "server.arcgisonline.com", "a.basemaps.cartocdn.com":
		return true
	}
	return host == "cesium.com" || strings.HasSuffix(host, ".cesium.com")
}

func buildIonTile(tpl string, z, x, y int) string {
	r := strings.NewReplacer("{z}", strconv.Itoa(z), "{x}", strconv.Itoa(x), "{y}", strconv.Itoa(y))
	return r.Replace(tpl)
}

func lookupCachedTile(key string) (cachedTile, bool) {
	tileCacheMu.Lock()
	defer tileCacheMu.Unlock()
	elem, ok := tileCacheMap[key]
	if !ok {
		return cachedTile{}, false
	}
	entry := elem.Value.(cachedTile)
	if time.Since(entry.fetchedAt) > tileCacheTTL {
		tileCacheOrder.Remove(elem)
		delete(tileCacheMap, key)
		return cachedTile{}, false
	}
	tileCacheOrder.MoveToFront(elem)
	return entry, true
}

func storeCachedTile(entry cachedTile) {
	tileCacheMu.Lock()
	defer tileCacheMu.Unlock()
	if elem, ok := tileCacheMap[entry.key]; ok {
		elem.Value = entry
		tileCacheOrder.MoveToFront(elem)
		return
	}
	elem := tileCacheOrder.PushFront(entry)
	tileCacheMap[entry.key] = elem
	for tileCacheOrder.Len() > tileCacheMaxEntries {
		tail := tileCacheOrder.Back()
		if tail == nil {
			break
		}
		old := tail.Value.(cachedTile)
		tileCacheOrder.Remove(tail)
		delete(tileCacheMap, old.key)
	}
}

func parseTilePath(path string) (provider string, z, x, y int, ok bool) {
	trimmed := strings.TrimPrefix(path, "/v1/geoint/tiles/")
	parts := strings.Split(strings.Trim(trimmed, "/"), "/")
	if len(parts) != 4 {
		return "", 0, 0, 0, false
	}
	provider = strings.ToLower(strings.TrimSpace(parts[0]))
	var err error
	z, err = strconv.Atoi(parts[1])
	if err != nil || z < 0 || z > 18 {
		return "", 0, 0, 0, false
	}
	maxCoord := 1 << z
	x, err = strconv.Atoi(parts[2])
	if err != nil || x < 0 || x >= maxCoord {
		return "", 0, 0, 0, false
	}
	yPart := strings.Split(parts[3], ".")[0]
	y, err = strconv.Atoi(yPart)
	if err != nil || y < 0 || y >= maxCoord {
		return "", 0, 0, 0, false
	}
	return provider, z, x, y, true
}

// HandleGeoIntTileProxy serves allowlisted high-resolution basemap tiles over
// same-origin HTTP, caching tiles in memory and returning 204 when offline so
// the frontend seamlessly shows the bundled Natural Earth II base layer.
func HandleGeoIntTileProxy(w http.ResponseWriter, r *http.Request) {
	if !requireGeoIntGET(w, r) {
		return
	}
	provider, z, x, y, ok := parseTilePath(r.URL.Path)
	if !ok {
		http.Error(w, `{"error":"invalid tile path"}`, http.StatusBadRequest)
		return
	}
	var upstreamURL, bearer string
	if provider == "cesium_ion" {
		if ionURL, tok, ionOK := resolveCesiumIonTileURL(z, x, y); ionOK {
			upstreamURL, bearer = ionURL, tok
		} else {
			provider = "arcgis_satellite"
		}
	}
	if upstreamURL == "" {
		builder, allowed := allowedTileUpstreams[provider]
		if !allowed {
			http.Error(w, `{"error":"unknown imagery provider"}`, http.StatusBadRequest)
			return
		}
		upstreamURL = builder(z, x, y)
	}

	cacheKey := fmt.Sprintf("%s/%d/%d/%d", provider, z, x, y)
	if entry, hit := lookupCachedTile(cacheKey); hit {
		w.Header().Set("Content-Type", entry.contentType)
		w.Header().Set("Cache-Control", "public, max-age=21600")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(entry.body)
		return
	}

	if !allowedTileUpstreamURL(upstreamURL) {
		http.Error(w, `{"error":"upstream imagery URL rejected"}`, http.StatusBadGateway)
		return
	}
	// #nosec G704 -- upstreamURL comes from allowlisted tile builders or Cesium Ion endpoint and is validated via allowedTileUpstreamURL above.
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, upstreamURL, nil)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	req.Header.Set("User-Agent", "VGT-Aethel/5.0")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	// #nosec G704 -- destination host and HTTPS scheme validated by allowedTileUpstreamURL above.
	resp, err := tileHTTPClient.Do(req)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if !strings.HasPrefix(ct, "image/") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, tileMaxBytes))
	if err != nil || len(body) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	storeCachedTile(cachedTile{key: cacheKey, body: body, contentType: ct, fetchedAt: time.Now()})
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=21600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
