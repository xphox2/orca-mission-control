// Package web embeds the static dashboard.
package web

import "embed"

// Files is the static site: index.html, style.css, app.js and views/*.js.
//
//go:embed index.html style.css app.js views
var Files embed.FS
