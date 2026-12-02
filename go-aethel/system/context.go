package system

// The release service is held by the application composition (AppState.release); this package
// deliberately has no package-global state. An earlier InitState/state pair was write-only:
// staticcheck reported the variable as unused, so it was removed instead of kept as dead code.
