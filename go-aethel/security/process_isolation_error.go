package security

// STATUS: DIAMANT VGT SUPREME

import "errors"

// ErrAmbientTokenAlreadyRestricted reports that process isolation could not construct a
// launch token and could not fall back safely either: the ambient process token is
// already restricted, so Windows refuses to derive a new restricted token from it
// (CreateRestrictedToken fails with ERROR_INVALID_PARAMETER), and duplicating that
// already-restricted token for the child also failed.
//
// The broker still fails closed in this case; this error only lets callers and tests
// distinguish the environment limitation from a generic launch failure.
var ErrAmbientTokenAlreadyRestricted = errors.New("process isolation: ambient process token is already restricted and no safe fallback launch token could be constructed")
