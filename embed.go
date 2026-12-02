package snip

import "github.com/edouard-claude/snip/filters"

// EmbeddedFilters is snip's built-in filter set: what [Run] loads.
//
// It is [filters.FS]. A program that only wants the filters should import that
// package directly — importing this one links the CLI, and with it the SQLite
// driver — which is why the set lives there and is only re-exported here.
var EmbeddedFilters = filters.FS
