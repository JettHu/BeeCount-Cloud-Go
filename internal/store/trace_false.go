//go:build !loadtrace

package store

// Only the disposable load build emits per-transaction timings.
const traceWrite = false
