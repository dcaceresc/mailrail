//go:build linux && cgo

package litehtml

/*
#cgo pkg-config: cairo pangocairo pango gdk-pixbuf-2.0 fontconfig pangoft2 gtk+-3.0
#cgo CFLAGS: -I${SRCDIR}/../../third_party/litehtml/src/gumbo/include -I${SRCDIR}/../../third_party/litehtml/src/gumbo/include/gumbo
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/../../third_party/litehtml/include -I${SRCDIR}/../../third_party/litehtml/include/litehtml -I${SRCDIR}/../../third_party/litehtml/containers/cairo -I${SRCDIR}/../../third_party/litehtml/src/gumbo/include -I${SRCDIR}/../../third_party/litehtml/src/gumbo/include/gumbo
#include <stdlib.h>
#include "mailrail_litehtml.h"
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"unsafe"
)

// Available reports whether the native renderer was linked into this binary.
// It is true on Linux builds with cgo, where the C++ sources are compiled with
// the package, and false on the stub used everywhere else.
func Available() bool {
	return C.mailrail_litehtml_available() == 1
}

// Version reports the bundled litehtml version, such as "0.10".
func Version() string {
	return C.GoString(C.mailrail_litehtml_version())
}

// Render draws html in a width x height viewport and returns a PNG image.
//
// html is UTF-8 and may not contain a NUL byte, because it crosses the C ABI as
// a NUL terminated string. Both dimensions must be positive. Images and
// external resources are not fetched: whatever the document references stays
// undrawn, so the call needs no network and writes no temporary file.
func Render(html []byte, width, height int) ([]byte, error) {
	return render(html, width, height, "")
}

// RenderWithCSS behaves like Render and applies css after the document's own
// styles, as litehtml's user stylesheet.
func RenderWithCSS(html []byte, width, height int, css string) ([]byte, error) {
	return render(html, width, height, css)
}

func render(html []byte, width, height int, css string) ([]byte, error) {
	if len(html) == 0 {
		return nil, errors.New("litehtml: the document is empty")
	}
	if index := bytes.IndexByte(html, 0); index >= 0 {
		return nil, fmt.Errorf("litehtml: the document contains a NUL byte at offset %d", index)
	}
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("litehtml: the viewport %dx%d must be positive", width, height)
	}

	document := C.CString(string(html))
	defer C.free(unsafe.Pointer(document))

	extra := (*C.char)(nil)
	if css != "" {
		extra = C.CString(css)
		defer C.free(unsafe.Pointer(extra))
	}

	var png *C.uchar
	var size C.size_t
	if reason := C.mailrail_litehtml_render(document, extra, C.int(width), C.int(height), &png, &size); reason != nil {
		return nil, fmt.Errorf("litehtml: %s", C.GoString(reason))
	}
	if png == nil || size == 0 {
		return nil, errors.New("litehtml: the renderer returned no image")
	}
	defer C.mailrail_litehtml_free_png(png)
	if size > math.MaxInt32 {
		return nil, fmt.Errorf("litehtml: the renderer returned %d bytes, which does not fit in one buffer", uint64(size))
	}

	return C.GoBytes(unsafe.Pointer(png), C.int(size)), nil
}
