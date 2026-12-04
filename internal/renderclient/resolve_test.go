package renderclient

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// executableName es el nombre que el sistema acepta como ejecutable para un
// binario llamado base: el sufijo lo pone la plataforma, no la prueba.
func executableName(base string) string {
	if runtime.GOOS == "windows" {
		return base + ".exe"
	}
	return base
}

// writeRendererFile deja en dir un archivo llamado name; executable decide si
// lleva los permisos con los que el sistema lo aceptaría, y el contenido no es un
// renderizador de verdad: solo importa que la resolución lo elija.
func writeRendererFile(t *testing.T, dir, name string, executable bool) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mode := os.FileMode(0o644)
	if executable {
		mode = 0o755
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeNonExecutable deja en dir un archivo que la plataforma no ejecuta: en
// Unix sin bits de ejecución y en Windows con un sufijo que no se lanza.
func writeNonExecutable(t *testing.T, dir, base string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return writeRendererFile(t, dir, base+".txt", false)
	}
	return writeRendererFile(t, dir, base, false)
}

// resolveDirs es el reparto de un caso: donde vive el binario que apunta la
// variable de entorno, donde vive el ejecutable de Mailrail con su hermano y el
// árbol de trabajo con el binario release compilado.
type resolveDirs struct {
	env      string
	bin      string
	work     string
	self     string
	sibling  func(name string) string
	checkout func(name string) string
	envPath  func(name string) string
}

func newResolveDirs(t *testing.T) resolveDirs {
	t.Helper()
	root := t.TempDir()
	dirs := resolveDirs{
		env:  filepath.Join(root, "env"),
		bin:  filepath.Join(root, "bin"),
		work: filepath.Join(root, "work"),
	}
	for _, dir := range []string{dirs.env, dirs.bin, dirs.work} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dirs.self = filepath.Join(dirs.bin, executableName("mailrail"))
	dirs.envPath = func(name string) string { return filepath.Join(dirs.env, name) }
	dirs.sibling = func(name string) string { return filepath.Join(dirs.bin, name) }
	dirs.checkout = func(name string) string {
		return filepath.Join(dirs.work, "mailrail-renderer-poc", "target", "release", name)
	}
	return dirs
}

// TestResolveRendererFollowsTheDocumentedOrder fija el orden de búsqueda del
// binario del renderizador: $MAILRAIL_RENDERER, el hermano del ejecutable de
// Mailrail y el binario release compilado en el árbol de trabajo, y solo la
// primera ruta que exista y sea ejecutable gana. Todo vive en directorios
// temporales: la prueba nunca mira la instalación real.
func TestResolveRendererFollowsTheDocumentedOrder(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T, dirs resolveDirs) (env, executable, workDir string)
		wantPath func(dirs resolveDirs) string
		wantRule string
		wantOK   bool
	}{
		{
			name: "la variable de entorno gana al hermano y al arbol de trabajo",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				writeRendererFile(t, dirs.env, executableName("from-env"), true)
				writeRendererFile(t, dirs.bin, executableName("mailrail-renderer"), true)
				writeRendererFile(t, filepath.Dir(dirs.checkout("x")), executableName("render-poc"), true)
				return dirs.envPath(executableName("from-env")), dirs.self, dirs.work
			},
			wantPath: func(dirs resolveDirs) string { return dirs.envPath(executableName("from-env")) },
			wantRule: RendererRuleEnv,
			wantOK:   true,
		},
		{
			name: "un archivo que no es ejecutable se rechaza y sigue la busqueda",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				rejected := writeNonExecutable(t, dirs.env, "renderer")
				writeRendererFile(t, dirs.bin, executableName("mailrail-renderer"), true)
				return rejected, dirs.self, dirs.work
			},
			wantPath: func(dirs resolveDirs) string { return dirs.sibling(executableName("mailrail-renderer")) },
			wantRule: RendererRuleSibling,
			wantOK:   true,
		},
		{
			name: "una ruta de la variable que no existe cae al hermano",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				writeRendererFile(t, dirs.bin, executableName("mailrail-renderer"), true)
				return dirs.envPath(executableName("missing-renderer")), dirs.self, dirs.work
			},
			wantPath: func(dirs resolveDirs) string { return dirs.sibling(executableName("mailrail-renderer")) },
			wantRule: RendererRuleSibling,
			wantOK:   true,
		},
		{
			name: "el hermano del ejecutable de Mailrail se encuentra solo",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				writeRendererFile(t, dirs.bin, executableName("mailrail-renderer"), true)
				return "", dirs.self, dirs.work
			},
			wantPath: func(dirs resolveDirs) string { return dirs.sibling(executableName("mailrail-renderer")) },
			wantRule: RendererRuleSibling,
			wantOK:   true,
		},
		{
			name: "el binario release del arbol de trabajo es el ultimo recurso",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				writeRendererFile(t, filepath.Dir(dirs.checkout("x")), executableName("render-poc"), true)
				return "", dirs.self, dirs.work
			},
			wantPath: func(dirs resolveDirs) string { return dirs.checkout(executableName("render-poc")) },
			wantRule: RendererRuleCheckout,
			wantOK:   true,
		},
		{
			name: "sin ninguna ruta ejecutable no hay binario",
			setup: func(t *testing.T, dirs resolveDirs) (string, string, string) {
				return dirs.envPath(executableName("missing-renderer")), dirs.self, dirs.work
			},
			wantOK: false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dirs := newResolveDirs(t)
			env, executable, workDir := test.setup(t, dirs)
			got, ok := ResolveRenderer(env, executable, workDir)
			if ok != test.wantOK {
				t.Fatalf("ResolveRenderer found %v, want %v (%+v)", ok, test.wantOK, got)
			}
			if !ok {
				if got.Rule != "" || got.Path != "" {
					t.Fatalf("a failed resolution still reports a binary: %+v", got)
				}
				return
			}
			if want := test.wantPath(dirs); got.Path != want {
				t.Errorf("the resolved binary is %q, want %q", got.Path, want)
			}
			if got.Rule != test.wantRule {
				t.Errorf("the matched rule is %q, want %q", got.Rule, test.wantRule)
			}
		})
	}
}

// TestRendererCandidatesSkipTheRulesWithoutABase comprueba que el orden no
// rellena rutas por suposición: sin ejecutable propio o sin directorio de
// trabajo esas dos reglas no aparecen.
func TestRendererCandidatesSkipTheRulesWithoutABase(t *testing.T) {
	candidates := RendererCandidates("", "", "")
	if len(candidates) != 0 {
		t.Fatalf("candidates appear without any base: %+v", candidates)
	}
	onlyEnv := RendererCandidates("/renderer", "", "")
	if len(onlyEnv) != 1 || onlyEnv[0].Rule != RendererRuleEnv {
		t.Fatalf("the environment rule is not the only one: %+v", onlyEnv)
	}
}
