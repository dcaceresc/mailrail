//go:build windows

package main

import "os/exec"

// opener entrega una URL validada al manejador por defecto. Se usa rundll32 en vez
// de `cmd /c start` para que ningún shell analice la URL.
func opener() func(string) error {
	return func(target string) error {
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target).Start()
	}
}
