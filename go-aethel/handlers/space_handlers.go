// STATUS: DIAMANT VGT SUPREME
// Space weather HTTP surface: honest snapshots plus the SDO/OVATION image proxy.
package handlers

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// spaceSnapshotBuildMu serialises snapshot assembly so a burst of SYNC clicks
// performs one upstream round instead of one per click.
var spaceSnapshotBuildMu sync.Mutex

// HandleSpaceWeather returns a source-attributed space weather snapshot.
//
// It always answers 200 with a JSON document, even when every upstream is down:
// `sources` then reports the failure per source and every measurement is `null`.
// Query parameters:
//
//	refresh=1      bypass the in-process freshness window
//	retry=failed   refetch only sources whose last attempt failed
func HandleSpaceWeather(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}
	force := r.URL.Query().Get("refresh") == "1"
	retryFailed := r.URL.Query().Get("retry") == "failed"
	now := time.Now().UTC()

	spaceSnapshotBuildMu.Lock()
	defer spaceSnapshotBuildMu.Unlock()

	if !force && !retryFailed {
		if cached, fresh := cachedSnapshotFresh(now); fresh {
			cached.Cache = SpaceCacheHit
			writeSpaceWeather(w, cached)
			return
		}
	}
	if retryFailed && !snapshotHasCachedResult() {
		retryFailed = false
	}

	snapshot := spaceSnapshotBuilder(r.Context(), spaceBuildOptions{RetryFailed: retryFailed, Now: now})
	if retryFailed {
		snapshot.Cache = SpaceCacheRetry
	} else {
		snapshot.Cache = SpaceCacheMiss
	}
	storeSnapshot(snapshot, now)
	writeSpaceWeather(w, snapshot)
}

func writeSpaceWeather(w http.ResponseWriter, snapshot SpaceWeatherResponse) {
	payload, err := json.Marshal(snapshot)
	if err != nil {
		http.Error(w, `{"error":"encode failed"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Weather-Cache", snapshot.Cache)
	w.Header().Set("X-Snapshot-State", snapshot.SnapshotState)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}
