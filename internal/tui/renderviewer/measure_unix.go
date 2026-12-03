//go:build unix

package renderviewer

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// residentBytes lee las páginas residentes de /proc/<pid>/statm y las convierte
// a bytes. Es la métrica de memoria que documenta la comparación; no incluye la
// memoria compartida del emulador de terminal.
func residentBytes(pid int) (uint64, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/statm", pid))
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0, fmt.Errorf("/proc/%d/statm is malformed", pid)
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("/proc/%d/statm: %w", pid, err)
	}
	return pages * uint64(os.Getpagesize()), nil
}
