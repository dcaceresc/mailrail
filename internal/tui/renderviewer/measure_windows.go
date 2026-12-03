//go:build windows

package renderviewer

import (
	"syscall"
	"unsafe"
)

// processMemoryCounters es PROCESS_MEMORY_COUNTERS de psapi.h. Solo se usa
// WorkingSetSize; el resto mantiene el diseño de la estructura que espera la API.
type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

var procGetProcessMemoryInfo = syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo")

// residentBytes devuelve el conjunto de trabajo de un proceso con
// GetProcessMemoryInfo. En Windows no hay /proc, así que esta es la consulta que
// la comparación documenta.
func residentBytes(pid int) (uint64, error) {
	handle, err := syscall.OpenProcess(syscall.PROCESS_QUERY_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, err
	}
	defer syscall.CloseHandle(handle)
	var counters processMemoryCounters
	counters.CB = uint32(unsafe.Sizeof(counters))
	ok, _, callErr := procGetProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.CB))
	if ok == 0 {
		return 0, callErr
	}
	return uint64(counters.WorkingSetSize), nil
}
