// Package skills holds the agent skills that `nano-brain install` writes.
package skills

import "embed"

//go:embed nano-brain
var FS embed.FS
