// Command litehtmlpng renders one HTML file to a PNG image with the cgo
// litehtml renderer, so the result can be inspected with an image tool.
//
// The document goes through litehtml's own cairo container: images are blocked
// and nothing is fetched. The command prints the absolute path of the PNG it
// wrote, and that is the only thing it writes to stdout.
//
//	go run ./internal/litehtml/cmd/litehtmlpng -width 525 -height 958 -o /tmp/prueba.png testdata/renderer/prueba.html
//	identify /tmp/prueba.png
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"mailrail/internal/litehtml"
)

func main() {
	width := flag.Int("width", 800, "viewport width in pixels")
	height := flag.Int("height", 600, "viewport height in pixels")
	output := flag.String("o", "", "output PNG path; a temporary file is used when empty")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: litehtmlpng [flags] <document.html>\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() != 1 {
		flag.Usage()
		os.Exit(2)
	}
	if !litehtml.Available() {
		fmt.Fprintln(os.Stderr, "litehtmlpng: the litehtml renderer is not available in this build")
		os.Exit(1)
	}

	html, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fail("read document: %v", err)
	}

	png, err := litehtml.Render(html, *width, *height)
	if err != nil {
		fail("render document: %v", err)
	}

	path := *output
	if path == "" {
		dir, err := os.MkdirTemp("", "mailrail-litehtml-")
		if err != nil {
			fail("create output directory: %v", err)
		}
		path = filepath.Join(dir, "render.png")
	}
	if err := os.WriteFile(path, png, 0o600); err != nil {
		fail("write image: %v", err)
	}

	absolute, err := filepath.Abs(path)
	if err != nil {
		fail("resolve output path: %v", err)
	}
	fmt.Println(absolute)
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "litehtmlpng: "+format+"\n", args...)
	os.Exit(1)
}
