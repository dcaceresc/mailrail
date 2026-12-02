//go:build !linux || !cgo

package litehtml

import (
	"fmt"
	"runtime"
)

// errUnavailable is what Render returns where the native renderer cannot exist.
var errUnavailable = fmt.Errorf("litehtml: the renderer is not available on %s/%s; it needs Linux, cgo and the cairo, pango and GTK3 development libraries", runtime.GOOS, runtime.GOARCH)

// Available reports false: this build has no litehtml, no cairo and no pango.
func Available() bool {
	return false
}

// Version reports an empty version, because no litehtml is bundled in this
// build.
func Version() string {
	return ""
}

// Render reports that the native renderer is missing instead of producing an
// image.
func Render(html []byte, width, height int) ([]byte, error) {
	return nil, errUnavailable
}

// RenderWithCSS reports that the native renderer is missing instead of
// producing an image.
func RenderWithCSS(html []byte, width, height int, css string) ([]byte, error) {
	return nil, errUnavailable
}
