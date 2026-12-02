// STATUS: DIAMANT VGT SUPREME
// Space weather source adapters — transport, configuration and availability.
//
// Every fetch is bounded (3 s context, 8 MiB body) and every source reports an
// explicit state. The RU/CN adapters point at verified public HTTPS products by
// default (see space_sources_ru_cn.go); an operator may override the URL through
// AETHEL_SPACE_RU_URL / AETHEL_SPACE_CN_URL, and an override that does not pass
// the strict URL gate keeps the adapter not_configured instead of being fetched.
package handlers

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// spaceSourceTimeout bounds every individual upstream request.
	spaceSourceTimeout = 3 * time.Second
	// spaceSourceSoftTimeout keeps the HTTP client from outliving the context.
	spaceSourceSoftTimeout = 5 * time.Second
	// spaceMaxSourceBytes bounds one upstream body before parsing.
	spaceMaxSourceBytes = 8 << 20
	// spaceStaleAfter is the age after which cached telemetry is marked stale.
	spaceStaleAfter = 20 * time.Minute
	// spaceCacheRetention is how long a successful measurement stays reusable
	// (as explicitly stale data) when the upstream is down.
	spaceCacheRetention = 24 * time.Hour
)

// spaceSourceSpec describes one configured upstream.
type spaceSourceSpec struct {
	ID       string
	Label    string
	Provider string
	Role     string // primary | fallback | adapter
	URL      string // fixed upstream, or the documented default of an adapter
	EnvKey   string // optional operator override key for adapter sources
	// MaxDataAge marks a successful payload as stale when its own product
	// timestamp is older than this window. Zero disables the check.
	MaxDataAge time.Duration
}

// spaceSourceCatalog is the single definition of every known upstream.
// Adding a source here is the only place the UI and handler learn about it.
var spaceSourceCatalog = []spaceSourceSpec{
	{ID: "noaa_kp", Label: "NOAA SWPC Kp (1-Minuten)", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/planetary_k_index_1m.json"},
	{ID: "gfz_kp", Label: "GFZ Potsdam Kp-Nowcast", Provider: "GFZ Helmholtz (DE)", Role: "fallback", URL: "https://www-app3.gfz-potsdam.de/kp_index/Kp_ap_nowcast.txt"},
	{ID: "noaa_plasma", Label: "NOAA SWPC Solarwind-Plasma", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/rtsw/rtsw_wind_1m.json"},
	{ID: "noaa_mag", Label: "NOAA SWPC Magnetometer (IMF)", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/rtsw/rtsw_mag_1m.json"},
	{ID: "noaa_xray", Label: "GOES Röntgenfluss & Flares", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/goes/primary/xrays-3-day.json"},
	{ID: "noaa_proton", Label: "GOES Protonen ≥10 MeV", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/goes/primary/integral-protons-6-hour.json"},
	{ID: "noaa_ssn", Label: "SWPC Sonnenfleckenzahl (SSN)", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/json/solar-cycle/observed-solar-cycle-indices.json"},
	{ID: "noaa_dst", Label: "Kyoto Dst-Index", Provider: "NOAA SWPC / Kyoto (JP)", Role: "primary", URL: "https://services.swpc.noaa.gov/products/kyoto-dst.json"},
	{ID: "noaa_ovation", Label: "OVATION Hemispheric Power", Provider: "NOAA SWPC (US)", Role: "primary", URL: "https://services.swpc.noaa.gov/text/aurora-nowcast-hemi-power.txt"},
	{ID: "ru_space_weather", Label: "RU Weltraumwetter (IKI RAS)", Provider: "IKI RAS, Moskau (RU)", Role: "adapter", URL: "https://spaceweather.ru/forecast/data/Auroral_oval_boundaries.txt", EnvKey: "AETHEL_SPACE_RU_URL", MaxDataAge: 6 * time.Hour},
	{ID: "cn_space_weather", Label: "CN Weltraumwetter (NCSW/CMA)", Provider: "NCSW/NSMC, CMA (CN)", Role: "adapter", URL: "https://img.nsmc.org.cn/PORTAL/NCSW/PRODUCT//SEVP_NSMC_SWFC_NCSW_ESWE_AGLB_LNO_P9_YYYYMMDDHHmm07200.XML", EnvKey: "AETHEL_SPACE_CN_URL", MaxDataAge: 26 * time.Hour},
}

var errSpaceBodyTooLarge = errors.New("upstream body exceeds limit")

// validateSpaceSourceURL is the strict gate for configured upstream URLs:
// HTTPS only, no credentials, no fragment. HTTP is accepted for loopback hosts
// because that is how tests and local operator mirrors are served. It does not
// resolve DNS; unreachable targets degrade to the `unreachable` source state.
func validateSpaceSourceURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("URL ist nicht gesetzt")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", errors.New("URL ist syntaktisch ungültig")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("URL enthält keinen Host")
	}
	if parsed.User != nil {
		return "", errors.New("URL darf keine Zugangsdaten enthalten")
	}
	if parsed.Fragment != "" {
		return "", errors.New("URL darf kein Fragment enthalten")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return parsed.String(), nil
	case "http":
		if !isLoopbackHost(parsed.Hostname()) {
			return "", errors.New("nur HTTPS ist erlaubt (HTTP nur für Loopback)")
		}
		return parsed.String(), nil
	default:
		return "", errors.New("nur HTTPS ist erlaubt")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newSpaceSourceClient() *http.Client {
	return &http.Client{Timeout: spaceSourceSoftTimeout}
}

// spaceHTTPGet performs one bounded GET and returns the body and status code.
func spaceHTTPGet(ctx context.Context, client *http.Client, rawURL string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "AETHEL-SpaceDashboard/2.0 (source-attributed telemetry)")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, spaceMaxSourceBytes+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(body)) > spaceMaxSourceBytes {
		return nil, resp.StatusCode, errSpaceBodyTooLarge
	}
	return body, resp.StatusCode, nil
}

// spaceClassifyError maps a transport error to an explicit source state.
// The upstream URL itself is never echoed (it may carry an operator token).
func spaceClassifyError(err error) (state, detail string) {
	switch {
	case err == nil:
		return SpaceSourceInvalid, "Antwort konnte nicht ausgewertet werden"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return SpaceSourceTimeout, "Zeitüberschreitung nach 3 s"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return SpaceSourceTimeout, "Zeitüberschreitung nach 3 s"
	}
	if errors.Is(err, errSpaceBodyTooLarge) {
		return SpaceSourceInvalid, "Antwort überschreitet das Größenlimit"
	}
	return SpaceSourceUnreachable, "Quelle nicht erreichbar"
}

// spaceSourceURL resolves the effective URL for one source. Precedence is: test
// override, then an explicit operator override for adapters, then the catalog
// default. An adapter whose explicit override fails the URL gate stays
// not_configured; an adapter with a documented default URL is configured.
func spaceSourceURL(spec spaceSourceSpec, overrides map[string]string) (string, string, bool) {
	raw := strings.TrimSpace(overrides[spec.ID])
	explicit := raw != ""
	if raw == "" && spec.EnvKey != "" {
		raw = strings.TrimSpace(os.Getenv(spec.EnvKey))
		explicit = raw != ""
	}
	if raw == "" {
		raw = strings.TrimSpace(spec.URL)
	}
	if raw == "" {
		if spec.EnvKey != "" {
			return "", spec.EnvKey + " ist nicht gesetzt", false
		}
		return "", "keine Standard-URL hinterlegt", false
	}
	validated, err := validateSpaceSourceURL(raw)
	if err != nil {
		if explicit && spec.EnvKey != "" {
			return "", spec.EnvKey + ": " + err.Error(), false
		}
		return "", "Standard-URL ungültig: " + err.Error(), false
	}
	return validated, "", true
}
