// Package filters is snip's built-in filter set: the YAML files themselves,
// embedded.
//
// Import this package, not the root snip package, for the filters alone. The
// root package links the CLI — and, through its tracker, the pure-Go SQLite
// driver — because that is what Run needs; this package depends on nothing but
// the standard library.
package filters

import "embed"

// FS holds every built-in filter as a *.yaml file at its root.
//
//go:embed *.yaml
var FS embed.FS
