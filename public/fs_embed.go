//go:build fs_embed

package public

import "embed"

//go:embed .vite/manifest.json assets/*.js assets/*.css assets/*.svg assets/*.png assets/*.woff2
var Files embed.FS
