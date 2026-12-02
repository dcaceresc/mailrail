//go:build unix

package renderclient

import (
	"strings"
	"testing"
)

// TestTheMissingJobObjectIsDeclaredOnThisPlatform prueba que una plataforma sin
// Job Objects no simula el aislamiento de Windows: el cliente lo escribe en
// Isolation.Unavailable, con el techo de memoria y el kill-on-close ausentes, en
// vez de callarse (docs/renderer/security-validation.md §5.3).
func TestTheMissingJobObjectIsDeclaredOnThisPlatform(t *testing.T) {
	client := &Client{Binary: "render-poc"}
	report := client.Isolation()
	if report.Unavailable == "" {
		t.Fatal("the platform has no job object but the client does not say so")
	}
	if !strings.Contains(report.Unavailable, "Job Objects") {
		t.Fatalf("Unavailable = %q, want it to name the missing Job Objects", report.Unavailable)
	}
	if report.JobObject || report.KillOnClose || report.MemoryLimitBytes != 0 {
		t.Fatalf("the client claims an isolation this platform cannot apply: %+v", report)
	}
	// El entorno sí se limpia aquí: lo único que no existe es el trabajo.
	if len(report.Environment) > len(rendererEnvironmentKeys) {
		t.Fatalf("Environment = %v, want at most the allowlist %v", report.Environment, rendererEnvironmentKeys)
	}
}
