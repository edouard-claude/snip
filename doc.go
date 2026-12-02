// Package snip filters CLI output through declarative YAML pipelines.
//
// Embed in another program: call [Run] with an argv-shaped []string (like [os.Args]);
// use the returned int with [os.Exit], same as the standalone binary.
//
// To filter output you captured yourself instead — no exec, no printing, no
// tracking — use [github.com/edouard-claude/snip/pkg/filter] with
// [github.com/edouard-claude/snip/pkg/engine], and hand them [EmbeddedFilters]
// as the built-in set. Both packages are experimental until v1.
//
// The snip command is in cmd/snip.
package snip
