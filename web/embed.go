// Package web embeds the built UI (run `npm run build` in web/ first so static/css/app.css
// and static/vendor exist). The Go server serves it with embed.FS, or from WEB_ROOT on disk.
package web

import "embed"

//go:embed index.html login.html settings.html static
var FS embed.FS
