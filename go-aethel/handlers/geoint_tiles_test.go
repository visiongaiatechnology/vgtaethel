package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseTilePath(t *testing.T) {
	p, z, x, y, ok := parseTilePath("/v1/geoint/tiles/arcgis_satellite/3/4/2")
	if !ok || p != "arcgis_satellite" || z != 3 || x != 4 || y != 2 {
		t.Fatalf("unexpected parseTilePath result: %q z=%d x=%d y=%d ok=%v", p, z, x, y, ok)
	}
	for _, bad := range []string{
		"/v1/geoint/tiles/arcgis_satellite/19/0/0",
		"/v1/geoint/tiles/arcgis_satellite/2/99/0",
		"/v1/geoint/tiles/arcgis_satellite/2/0/-1",
		"/v1/geoint/tiles/arcgis_satellite/abc",
	} {
		if _, _, _, _, ok := parseTilePath(bad); ok {
			t.Errorf("expected parseTilePath(%q) to reject invalid coordinates", bad)
		}
	}
}

func TestHandleGeoIntTileProxyValidation(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/v1/geoint/tiles/evil_host/1/0/0", nil)
	rec := httptest.NewRecorder()
	HandleGeoIntTileProxy(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for disallowed provider, got %d", rec.Code)
	}

	reqBadMethod := httptest.NewRequest(http.MethodPost, "/v1/geoint/tiles/arcgis_satellite/1/0/0", nil)
	recMethod := httptest.NewRecorder()
	HandleGeoIntTileProxy(recMethod, reqBadMethod)
	if recMethod.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST, got %d", recMethod.Code)
	}
}
