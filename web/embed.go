// Package assets embeds the HTML templates, static files and translations.
package assets

import "embed"

//go:embed templates static locales
var FS embed.FS
