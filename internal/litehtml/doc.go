// Package litehtml renders an HTML document to a PNG image in process, through
// litehtml 0.10, cairo and pango.
//
// The integration is a cgo wrapper around litehtml's own cairo container, so
// documents arrive as bytes and the result leaves as PNG bytes: no temporary
// HTML file, no window and no network. Images stay blocked; the renderer never
// resolves a resource on its own.
//
// The native renderer needs cairo, pango, gdk-pixbuf and GTK3 headers, so it is
// built only on Linux with cgo. Every other platform gets a stub where
// Available reports false, Render returns an error and the tests skip.
// internal/litehtml/README.md documents the build and test commands.
package litehtml
