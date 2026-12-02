package renderclient

import "os"

// DefaultMemoryLimitBytes es el techo de memoria comprometida que el cliente pide
// para cada proceso renderizador. Son 512 MiB, el mismo número que el PoC de
// Rust: el consumo medido de un documento real está más de cincuenta veces por
// debajo y un documento hostil no puede superarlo
// (docs/renderer/security-validation.md §5.1).
const DefaultMemoryLimitBytes int64 = 512 << 20

// Isolation describe lo que el cliente aplica a cada proceso renderizador y lo
// que el sistema operativo confirma al preguntárselo. No es un sandbox: no hay
// confinamiento de archivos ni de red (docs/renderer/security-validation.md
// §5.2), así que un Isolation correcto no convierte al renderizador en inofensivo.
type Isolation struct {
	// Environment son las variables exactas que recibe el hijo, en orden. El resto
	// del entorno del cliente no se hereda y no hay forma de añadir otra.
	Environment []string
	// MemoryLimitBytes es el techo de memoria comprometida por proceso consultado
	// al sistema operativo. Cero significa que no hay techo.
	MemoryLimitBytes int64
	// KillOnClose indica que cerrar el trabajo del cliente mata al hijo, también
	// cuando el cliente muere sin cerrar la sesión.
	KillOnClose bool
	// Processes es el número de procesos vivos dentro del trabajo, consultado al
	// sistema: uno confirma que el hijo está de verdad asignado. Cero en una
	// plataforma sin Job Objects o cuando no hay ningún hijo.
	Processes uint32
	// JobObject indica que el hijo vive en un Job Object de Windows.
	JobObject bool
	// Unavailable explica por qué esta plataforma no aplica el techo de memoria ni
	// el kill-on-close. Vacío cuando sí los aplica.
	Unavailable string
}

// rendererEnvironment devuelve el entorno mínimo del hijo: solo las variables que
// el renderizador necesita, copiadas del del cliente. No hay ninguna forma de
// añadir otras, porque el renderizador no recibe credenciales
// (docs/renderer/security-validation.md §3, fila de credenciales).
func (c *Client) rendererEnvironment() []string {
	environment := make([]string, 0, len(rendererEnvironmentKeys))
	for _, key := range rendererEnvironmentKeys {
		value, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		environment = append(environment, key+"="+value)
	}
	return environment
}

func (c *Client) memoryLimit() int64 {
	if c.MemoryLimitBytes == 0 {
		return DefaultMemoryLimitBytes
	}
	return c.MemoryLimitBytes
}

// newIsolation crea el aislamiento del proceso: el trabajo en Windows y la
// declaración de indisponibilidad en el resto. Es una variable para que las
// pruebas capturen el aislamiento que ensure() crea y observen su liberación.
var newIsolation = newProcessIsolation

// releaseIsolation libera el aislamiento en los caminos de ensure(). Es una
// variable para que las pruebas cuenten las liberaciones: ningún camino temprano
// de ensure() puede dejar el trabajo abierto.
var releaseIsolation = (*processIsolation).release

// Isolation informa de lo que el cliente aplica al proceso renderizador en marcha,
// consultado al sistema operativo y no devuelto de la petición. Sin proceso en
// marcha informa la política del entorno y prueba la plataforma con un trabajo
// temporal, para no afirmar más de lo que el sistema acepta.
//
// Un techo de cero con Unavailable vacío en Windows significa que se pidió un
// límite negativo: el trabajo conserva el kill-on-close y no acota la memoria.
func (c *Client) Isolation() Isolation {
	c.mu.Lock()
	defer c.mu.Unlock()
	report := Isolation{Environment: c.rendererEnvironment()}
	if c.conn != nil && c.conn.isolation != nil {
		return c.conn.isolation.describe(report)
	}
	probe := newProcessIsolation(c.memoryLimit())
	defer probe.release()
	return probe.describe(report)
}
