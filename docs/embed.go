// Package docs embeds the markdown documentation shown under Help.
package docs

import "embed"

//go:embed *.md images
var FS embed.FS
