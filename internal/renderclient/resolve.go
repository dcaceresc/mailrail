package renderclient

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// RendererEnv es la variable de entorno que fija el binario del renderizador y
// la primera regla del orden documentado.
const RendererEnv = "MAILRAIL_RENDERER"

const (
	// RendererRuleEnv indica que el binario vino de $MAILRAIL_RENDERER.
	RendererRuleEnv = "$" + RendererEnv
	// RendererRuleSibling indica que el binario vive junto al ejecutable de
	// Mailrail instalado.
	RendererRuleSibling = "sibling of the mailrail executable"
	// RendererRuleCheckout indica que el binario es el release compilado dentro
	// de este árbol de trabajo.
	RendererRuleCheckout = "release build in this checkout"
)

const (
	// rendererSiblingName es el nombre del ejecutable del renderizador que se
	// busca junto al de Mailrail, sin el sufijo de la plataforma.
	rendererSiblingName = "mailrail-renderer"
	// RendererCheckoutBinary es la ruta relativa del binario release del
	// renderizador dentro de un árbol de trabajo, tal como la produce la orden
	// documentada `cargo build --release --manifest-path
	// mailrail-renderer-poc/Cargo.toml`.
	RendererCheckoutBinary = "mailrail-renderer-poc/target/release/render-poc"
)

// RendererBinary es el binario del renderizador que se va a ejecutar y la regla
// del orden documentado que lo eligió, para poder decir por qué camino se llegó
// a él en vez de adivinarlo.
type RendererBinary struct {
	Path string
	Rule string
}

// RendererCandidate es un punto del orden documentado: la ruta que se prueba y
// la regla que la propone.
type RendererCandidate struct {
	Path string
	Rule string
}

// RendererCandidates enumera el orden documentado del binario del renderizador:
// $MAILRAIL_RENDERER, el hermano del ejecutable de Mailrail y, en un árbol de
// trabajo, el binario release compilado. executable y workDir vacíos solo
// eliminan su regla: nunca se rellena una ruta por suposición.
func RendererCandidates(env, executable, workDir string) []RendererCandidate {
	var candidates []RendererCandidate
	if env != "" {
		candidates = append(candidates, RendererCandidate{Path: env, Rule: RendererRuleEnv})
	}
	if executable != "" {
		candidates = append(candidates, RendererCandidate{
			Path: filepath.Join(filepath.Dir(executable), rendererExecutableName(rendererSiblingName)),
			Rule: RendererRuleSibling,
		})
	}
	if workDir != "" {
		candidates = append(candidates, RendererCandidate{
			Path: filepath.Join(workDir, filepath.FromSlash(rendererExecutableName(RendererCheckoutBinary))),
			Rule: RendererRuleCheckout,
		})
	}
	return candidates
}

// ResolveRenderer recorre el orden documentado y devuelve la primera ruta que
// exista y sea ejecutable, junto con la regla que la eligió. Sin ninguna, el
// segundo valor es false: el llamador decide qué decir en vez de arrancar un
// proceso que no está.
func ResolveRenderer(env, executable, workDir string) (RendererBinary, bool) {
	for _, candidate := range RendererCandidates(env, executable, workDir) {
		if resolved, ok := executablePath(candidate.Path); ok {
			return RendererBinary{Path: resolved, Rule: candidate.Rule}, true
		}
	}
	return RendererBinary{}, false
}

// executablePath resuelve una ruta candidata a un ejecutable lanzable: un
// nombre sin separador se busca en PATH, como hace el cliente al arrancar el
// proceso, y la ruta resultante tiene que ser un archivo que el sistema ejecute.
// LookPath no basta: en Windows acepta cualquier archivo existente cuando la ruta
// lleva separadores, así que un .txt pasaría por renderizador.
func executablePath(path string) (string, bool) {
	resolved, err := exec.LookPath(path)
	if err != nil {
		return "", false
	}
	if !executableFile(resolved) {
		return "", false
	}
	return resolved, true
}

// rendererExecutableName añade el sufijo de ejecutable de la plataforma: en
// Windows el renderizador se llama mailrail-renderer.exe, en el resto
// mailrail-renderer.
func rendererExecutableName(path string) string {
	if runtime.GOOS == "windows" {
		return path + ".exe"
	}
	return path
}

// SelfExecutable es el ejecutable de Mailrail en marcha; la cadena vacía lo deja
// fuera del orden documentado, como cuando el sistema no lo informa.
func SelfExecutable() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	return path
}

// WorkingDirectory es el directorio de trabajo del proceso, la base de la regla
// del árbol de trabajo. La cadena vacía la deja fuera del orden documentado.
func WorkingDirectory() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}
