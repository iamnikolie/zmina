// Package ui holds the files `zmina ui` serves: the board page (index.html and app/, built from web/ by make ui-build,
// React and TypeScript), the other pages (plain files, no build step) and their line art (drawn for zmina: generated,
// traced and recoloured to currentColor).
package ui

import "embed"

// Files is the page and its assets under static/.
//
//go:embed static
var Files embed.FS
