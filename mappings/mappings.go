// Package mappings embeds the metric-name mapping packs shipped with opsmk,
// so a released binary works without a checkout of this repository. The
// format is described in README.md; packs are loaded with
// internal/mapping.Load(mappings.FS, ".").
package mappings

import "embed"

// FS holds every shipped pack, by vendor folder.
//
//go:embed */*.yaml
var FS embed.FS
