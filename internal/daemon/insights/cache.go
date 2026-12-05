// Package insights — v6.0 Ember rollup cache.
//
// The dashboard rollup card and TUI fleet overlay both call
// `LoadGlobalInsights` on every refresh; serialising every call into a
// fan-out across every project's task YAMLs is wasteful when nothing has
// changed. The cache absorbs that cost by persisting one entry per
// (window_start, window_end) tuple under
// `~/.watchfire/insights-cache/_global.json`.
//
// Invalidation cascade: any per-project metrics change drops both the
// per-project cache (introduced in 0057) and the fleet `_global.json`
// cache. The cascade keeps "what counts" in one place — the watcher
// hooks just call `InvalidateProjectCache(projectID)`.
package insights

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
)

// CacheDirName is the on-disk directory under ~/.watchfire/.
const CacheDirName = "insights-cache"

// GlobalCacheFile is the file name for the fleet-wide rollup cache.
const GlobalCacheFile = "_global.json"

// cacheMu serialises read-modify-write on the JSON file. The cache is
// process-local — the daemon is a singleton so we don't need cross-process
// locking; this just serialises concurrent gRPC handlers.
var cacheMu sync.Mutex

// globalCacheSchema versions the *semantics* of a cached entry, not just
// its field set. Adding a field is backward-compatible (it reads as zero),
// but changing what an existing field contains is not — and a stale entry
// would otherwise be served indefinitely to an upgraded daemon, since the
// cascade only invalidates when a task completes.
//
// 2 (v9.2): `TopProjects` is no longer truncated to MaxTopProjects. A v1
// entry holds at most 5 projects, so the dashboard would find no churn for
// anything outside the old top 5 until the next task landed.
//
// 3 (v11): rollups carry sessions and tokens, and `TopProjects` also lists
// projects that ran sessions without completing a task. Per-project cache
// files are stamped with the same number.
const globalCacheSchema = 3

// globalCacheFileShape is the on-disk JSON shape. A `map[key]entry`
// schema lets us cache multiple windows side-by-side (the GUI sometimes
// flips between 30d and 90d in quick succession).
type globalCacheFileShape struct {
	// Schema is absent (and so reads as 0) in files written before v9.2 —
	// which is exactly the mismatch that must invalidate them.
	Schema  int                        `json:"schema"`
	Entries map[string]*GlobalInsights `json:"entries"`
}

func cacheKey(start, end time.Time) string {
	// Window bounds round-tripped through time.RFC3339Nano so the on-disk
	// key is human-readable and stable across daemon restarts. A zero
	// time.Time encodes as "0001-01-01T00:00:00Z", which is fine.
	return start.UTC().Format(time.RFC3339Nano) + "|" + end.UTC().Format(time.RFC3339Nano)
}

func globalCachePath() (string, error) {
	dir, err := config.GlobalDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, CacheDirName, GlobalCacheFile), nil
}

func ensureCacheDir() (string, error) {
	dir, err := config.GlobalDir()
	if err != nil {
		return "", err
	}
	cacheDir := filepath.Join(dir, CacheDirName)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	return cacheDir, nil
}

// readGlobalCache returns the cached rollup for (start, end) if present.
func readGlobalCache(start, end time.Time) (*GlobalInsights, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	path, err := globalCachePath()
	if err != nil {
		return nil, false
	}
	bytes, err := os.ReadFile(path) //nolint:gosec // path is daemon-controlled
	if err != nil {
		return nil, false
	}
	var shape globalCacheFileShape
	if err := json.Unmarshal(bytes, &shape); err != nil {
		return nil, false
	}
	if shape.Schema != globalCacheSchema {
		// Written by a different daemon version — treat every entry as a
		// miss so the caller recomputes. writeGlobalCache replaces the file.
		return nil, false
	}
	entry, ok := shape.Entries[cacheKey(start, end)]
	if !ok || entry == nil {
		return nil, false
	}
	return entry, true
}

// writeGlobalCache merges `out` into the cache file under its window key.
func writeGlobalCache(out *GlobalInsights) {
	if out == nil {
		return
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if _, err := ensureCacheDir(); err != nil {
		return
	}
	path, err := globalCachePath()
	if err != nil {
		return
	}
	shape := globalCacheFileShape{Schema: globalCacheSchema, Entries: map[string]*GlobalInsights{}}
	if bytes, err := os.ReadFile(path); err == nil { //nolint:gosec // path is daemon-controlled
		var existing globalCacheFileShape
		// Merge only a same-schema file. A corrupt or older-schema file is
		// dropped wholesale rather than merged into — carrying its entries
		// forward under the new schema stamp would relabel stale data as fresh.
		if json.Unmarshal(bytes, &existing) == nil && existing.Schema == globalCacheSchema {
			if existing.Entries != nil {
				shape.Entries = existing.Entries
			}
		}
	}
	shape.Entries[cacheKey(out.WindowStart, out.WindowEnd)] = out
	encoded, err := json.MarshalIndent(shape, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, encoded, 0o644) //nolint:gosec // process-private cache
}

// InvalidateGlobalCache drops the fleet-wide rollup cache file. Safe to
// call when the file doesn't exist.
func InvalidateGlobalCache() {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	path, err := globalCachePath()
	if err != nil {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		// Best-effort: a permission error here just means the next read
		// returns stale data, which the next write will overwrite anyway.
		return
	}
}

// InvalidateProjectCache drops both the per-project rollup cache and the
// fleet `_global.json` cache. The cascade is the contract: any caller
// that knows a project's metrics changed should just call this and let
// it fan out.
func InvalidateProjectCache(projectID string) {
	dropProjectCacheFile(projectID)
	InvalidateGlobalCache()
}

// projectCacheFileShape is the on-disk JSON shape for a per-project cache
// file. Same `map[key]entry` structure as the global cache so the GUI can
// flip windows without paying for repeated fan-outs.
type projectCacheFileShape struct {
	// Schema follows globalCacheSchema; a file from another version is a miss.
	Schema  int                         `json:"schema"`
	Entries map[string]*ProjectInsights `json:"entries"`
}

func projectCachePath(projectID string) (string, error) {
	dir, err := config.GlobalDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, CacheDirName, projectID+".json"), nil
}

func readProjectCache(projectID string, start, end time.Time) (*ProjectInsights, bool) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	path, err := projectCachePath(projectID)
	if err != nil {
		return nil, false
	}
	bytes, err := os.ReadFile(path) //nolint:gosec // path is daemon-controlled
	if err != nil {
		return nil, false
	}
	var shape projectCacheFileShape
	if err := json.Unmarshal(bytes, &shape); err != nil {
		return nil, false
	}
	if shape.Schema != globalCacheSchema {
		return nil, false
	}
	entry, ok := shape.Entries[cacheKey(start, end)]
	if !ok || entry == nil {
		return nil, false
	}
	return entry, true
}

func writeProjectCache(out *ProjectInsights) {
	if out == nil || out.ProjectID == "" {
		return
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if _, err := ensureCacheDir(); err != nil {
		return
	}
	path, err := projectCachePath(out.ProjectID)
	if err != nil {
		return
	}
	shape := projectCacheFileShape{}
	if bytes, err := os.ReadFile(path); err == nil { //nolint:gosec // path is daemon-controlled
		_ = json.Unmarshal(bytes, &shape)
	}
	if shape.Entries == nil || shape.Schema != globalCacheSchema {
		shape.Entries = map[string]*ProjectInsights{}
	}
	shape.Schema = globalCacheSchema
	shape.Entries[cacheKey(out.WindowStart, out.WindowEnd)] = out
	encoded, err := json.MarshalIndent(shape, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, encoded, 0o644) //nolint:gosec // process-private cache
}

func dropProjectCacheFile(projectID string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if projectID == "" {
		return
	}
	path, err := projectCachePath(projectID)
	if err != nil {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return
	}
}
