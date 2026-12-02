package snip

import (
	"github.com/edouard-claude/snip/internal/cli"
)

// Run executes snip the same way cmd/snip does.
// args is argv-shaped (args[0] is the program name); the return value is an exit code.
func Run(args []string) int {
	return cli.Run(args, EmbeddedFilters)
}
