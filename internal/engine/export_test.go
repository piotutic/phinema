package engine

// ErrNotCached lets the external tests (package engine_test, kept apart
// because testutil imports engine) recognise a read past the cached data.
var ErrNotCached = errNotCached
