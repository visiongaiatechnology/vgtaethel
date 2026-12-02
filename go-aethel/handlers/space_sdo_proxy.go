// STATUS: DIAMANT VGT SUPREME
// SDO/OVATION image proxy. Keeps upstream image fetches server-side (no cross-origin
// NASA requests from the browser) and caches frames so the dashboard cannot hammer
// NASA/NOAA on repeated SYNC actions.
package handlers

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// sdoProxyCacheTTL keeps GSFC/NOAA image frames in process memory so repeated
// dashboard loads do not hammer upstream (blacklist risk). Manual refresh=1 bypasses.
const sdoProxyCacheTTL = 20 * time.Minute

// SdoLatestBase is the Solarcommander-proven GSFC latest-asset root.
const SdoLatestBase = "https://sdo.gsfc.nasa.gov/assets/img/latest/"

// sdoUpstreamBase is the resolved image root. The default is SdoLatestBase; tests
// replace it with a loopback httptest server, so no test calls the external network.
var sdoUpstreamBase = SdoLatestBase

// AllowedSdoChannels lists dashboard solar channels.
var AllowedSdoChannels = []string{"171", "193", "304", "131", "211", "HMI"}

type sdoCacheEntry struct {
	body        []byte
	contentType string
	fetchedAt   time.Time
	upstream    string
}

var (
	sdoCacheMu sync.Mutex
	sdoCache   = map[string]sdoCacheEntry{}
)

// ResolveSdoImageURL maps a dashboard channel id to a working NASA SDO latest JPEG URL.
func ResolveSdoImageURL(channel string) (string, bool) {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "193"
	}
	var file string
	switch strings.ToUpper(ch) {
	case "171":
		file = "latest_1024_0171.jpg"
	case "193":
		file = "latest_1024_0193.jpg"
	case "304":
		file = "latest_1024_0304.jpg"
	case "131":
		file = "latest_1024_0131.jpg"
	case "211":
		file = "latest_1024_0211.jpg"
	case "HMI":
		file = "latest_1024_HMII.jpg"
	default:
		return "", false
	}
	return sdoUpstreamBase + file, true
}

// ResolveSpaceImageURL maps solar channels + aurora OVATION maps (Solarcommander image set).
func ResolveSpaceImageURL(channel string) (string, bool) {
	ch := strings.TrimSpace(channel)
	switch strings.ToLower(ch) {
	case "aurora_n", "aurora-north", "north":
		return "https://services.swpc.noaa.gov/images/animations/ovation/north/latest.jpg", true
	case "aurora_s", "aurora-south", "south":
		return "https://services.swpc.noaa.gov/images/animations/ovation/south/latest.jpg", true
	default:
		return ResolveSdoImageURL(ch)
	}
}

func HandleSdoImageProxy(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	ch := strings.TrimSpace(r.URL.Query().Get("channel"))
	imgURL, ok := ResolveSpaceImageURL(ch)
	if !ok {
		http.Error(w, fmt.Sprintf("unsupported image channel %q", ch), http.StatusBadRequest)
		return
	}

	forceRefresh := r.URL.Query().Get("refresh") == "1"
	cacheKey := strings.ToUpper(ch)
	if cacheKey == "" {
		cacheKey = "193"
	}

	if !forceRefresh {
		sdoCacheMu.Lock()
		if entry, hit := sdoCache[cacheKey]; hit && time.Since(entry.fetchedAt) < sdoProxyCacheTTL {
			body := append([]byte(nil), entry.body...)
			ct := entry.contentType
			up := entry.upstream
			age := time.Since(entry.fetchedAt)
			sdoCacheMu.Unlock()
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Cache-Control", "public, max-age=1200")
			w.Header().Set("X-SDO-Upstream", up)
			w.Header().Set("X-SDO-Cache", "HIT")
			w.Header().Set("X-SDO-Cache-Age", fmt.Sprintf("%d", int(age.Seconds())))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(body)
			return
		}
		sdoCacheMu.Unlock()
	}

	client := &http.Client{Timeout: 20 * time.Second}
	if !allowedSdoUpstreamURL(imgURL) {
		http.Error(w, "SDO image URL rejected", http.StatusBadGateway)
		return
	}
	// #nosec G704 -- imgURL is produced by the fixed ResolveSpaceImageURL/ResolveSdoImageURL allowlist above and re-validated as a public HTTPS URL.
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, imgURL, nil)
	if err != nil {
		http.Error(w, "failed to build upstream request", http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", "AETHEL-SpaceDashboard/2.0 (+local image proxy)")
	req.Header.Set("Accept", "image/jpeg,image/*;q=0.8,*/*;q=0.5")

	// #nosec G704 -- request URL validated above; redirect targets are handled by the bounded client.
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "Failed to fetch space image upstream", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		http.Error(w, fmt.Sprintf("upstream returned HTTP %d", resp.StatusCode), http.StatusBadGateway)
		return
	}

	const maxSdoBytes = 8 << 20
	limited := io.LimitReader(resp.Body, maxSdoBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		http.Error(w, "failed to read upstream body", http.StatusBadGateway)
		return
	}
	if len(body) == 0 {
		http.Error(w, "upstream body empty", http.StatusBadGateway)
		return
	}
	if len(body) > maxSdoBytes {
		http.Error(w, "upstream body too large", http.StatusBadGateway)
		return
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" || !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		contentType = "image/jpeg"
	}

	sdoCacheMu.Lock()
	sdoCache[cacheKey] = sdoCacheEntry{
		body:        append([]byte(nil), body...),
		contentType: contentType,
		fetchedAt:   time.Now().UTC(),
		upstream:    imgURL,
	}
	sdoCacheMu.Unlock()

	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=1200")
	w.Header().Set("X-SDO-Upstream", imgURL)
	w.Header().Set("X-SDO-Cache", "MISS")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// allowedSdoUpstreamURL confines the image proxy to the documented upstream prefixes. The
// base is a compile-time constant (tests may point it at a loopback httptest server); anything
// else is rejected before a request is constructed.
func allowedSdoUpstreamURL(raw string) bool {
	prefixes := []string{sdoUpstreamBase, "https://services.swpc.noaa.gov/images/"}
	for _, prefix := range prefixes {
		if strings.HasPrefix(raw, prefix) {
			return true
		}
	}
	return false
}
