// Package templates holds the file server listing templates: static pages
// that Caddy serves from the file server root and that read the directory
// listing as JSON from Caddy's browse.
package templates

import "embed"

// FS holds the template pages, their scripts and the vendored libraries
// below assets/.
//
//go:embed assets
var FS embed.FS

// VersionPlaceholder is replaced in the HTML pages by the asset version, so
// browsers fetch new scripts after an update.
const VersionPlaceholder = "__CPM_VERSION__"
