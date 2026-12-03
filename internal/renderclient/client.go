package renderclient

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	// ErrUnavailable indica que ningún proceso renderizador puede servir la
	// solicitud: falta el binario, no arrancó o terminó. El llamador cae al texto
	// plano.
	ErrUnavailable = errors.New("renderclient: the renderer is not available")
	// ErrTimeout indica que una solicitud no se respondió a tiempo. La respuesta
	// tardía se descarta por id.
	ErrTimeout = errors.New("renderclient: the renderer did not answer in time")
)

const (
	// DefaultRequestTimeout acota una solicitud cuando el llamador no fija tiempo.
	DefaultRequestTimeout = 30 * time.Second
	// DefaultIdleTimeout es la salida por inactividad del propio renderizador,
	// pasada en la línea de órdenes para que un proceso olvidado no viva siempre.
	DefaultIdleTimeout = 5 * time.Minute
	// stderrLimit guarda los últimos diagnósticos para un mensaje de error.
	stderrLimit = 8 << 10
	// shutdownGrace es lo que se espera a que un renderizador que respondió
	// `shutdown` salga por su cuenta antes de matarlo. Matar a un proceso que ya
	// está saliendo convierte una salida limpia en «exit status 1».
	shutdownGrace = 2 * time.Second
)

// APIError es un error con el que respondió el renderizador. Code es el del
// protocolo, como "document_not_found" o "invalid_params".
type APIError struct {
	Code      string
	Message   string
	Retryable bool
}

func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	return "renderclient: " + e.Code + ": " + e.Message
}

// Client habla con un proceso renderizador persistente. Arranca el proceso bajo
// demanda, lo reinicia tras una caída y repite initialize antes de reintentar la
// solicitud. Los ids de documento no sobreviven al reinicio, así que un llamador
// que vea su solicitud reintentada debe volver a cargar el documento.
//
// Un Client atiende a un llamador cada vez; el renderizador serializa la pintura
// de todos modos. Las llamadas se protegen con un mutex para que una llamada
// concurrente perdida no entrelace frames.
type Client struct {
	// Binary es el ejecutable del renderizador. Obligatorio.
	Binary string
	// Root es el único directorio del que el renderizador puede leer documentos.
	// Vacío deja como raíz el directorio de trabajo del renderizador.
	Root string
	// ExtraArgs se colocan antes de "ipc" en la línea de órdenes.
	ExtraArgs []string
	// IdleTimeout pide al renderizador salir tras ese silencio. Cero mantiene el
	// valor por defecto; un valor negativo desactiva la salida por inactividad.
	IdleTimeout time.Duration
	// RequestTimeout acota una solicitud. Cero mantiene el valor por defecto.
	RequestTimeout time.Duration
	// MaxFrameBytes acota el payload de un frame en ambas direcciones. Cero
	// mantiene el valor por defecto.
	MaxFrameBytes int
	// MemoryLimitBytes acota la memoria comprometida del proceso renderizador. Cero
	// mantiene DefaultMemoryLimitBytes; un valor negativo deja el trabajo sin techo
	// de memoria y conserva el kill-on-close. Solo lo aplica un sistema con Job
	// Objects; en el resto Isolation lo declara en Unavailable.
	MemoryLimitBytes int64
	// SandboxRoot pide al renderizador el confinamiento de Landlock y seccomp:
	// el hijo aplica el ruleset de archivos y el filtro de red antes de leer el
	// documento y el kernel deniega todo lo demás. Opt-in: vacío deja el
	// comportamiento de siempre. El cliente pasa la bandera solo cuando el
	// renderizador la declara en initialize (features.sandbox.supported) y
	// exige que confirme active y network_active en la sesión arrancada con
	// ella; si el renderizador no puede confinar archivos o red, el cliente no
	// sirve renders sin confinamiento: devuelve un ErrUnavailable con el motivo
	// y el llamador cae a su fallback documentado. Sandbox() informa lo que el
	// sistema confirmó.
	SandboxRoot string
	// ClientName se informa al renderizador en initialize.
	ClientName string

	// spawn sustituye la línea de órdenes del renderizador; lo usan las pruebas.
	spawn func(context.Context) (*exec.Cmd, error)

	mu        sync.Mutex
	conn      *connection
	sequence  uint64
	nextID    uint64
	viewports map[uint64]Viewport
	// lastSandbox guarda lo que la última sesión declaró en initialize, para
	// que Sandbox() pueda informar aunque la sesión ya esté cerrada.
	lastSandbox *sandboxFeature
}

// call es una solicitud esperando su respuesta.
type call struct {
	binary [][]byte
	json   []byte
	err    error
	done   chan struct{}
}

// callResult es una solicitud respondida.
type callResult struct {
	result json.RawMessage
	binary [][]byte
}

// connection es un proceso renderizador vivo.
type connection struct {
	cmd       *exec.Cmd
	stdin     writeCloser
	stderr    *tailBuffer
	isolation *processIsolation
	writeMu   sync.Mutex
	sequence  uint64

	mu      sync.Mutex
	calls   map[uint64]*call
	deadErr error
	// readLimit y writeLimit acotan el payload de un frame. El de lectura es
	// protección propia del cliente; el de escritura baja si el servidor declara
	// uno menor en initialize.
	readLimit  int
	writeLimit int
	// sandbox es lo que esta sesión declaró en initialize (features.sandbox).
	sandbox *sandboxFeature
}

type writeCloser interface {
	Write([]byte) (int, error)
	Close() error
}

// tailBuffer guarda los últimos bytes escritos, para que un renderizador no
// disponible pueda explicar por qué murió sin memoria sin límite.
type tailBuffer struct {
	mu    sync.Mutex
	data  []byte
	limit int
}

func (t *tailBuffer) Write(chunk []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.limit == 0 {
		t.limit = stderrLimit
	}
	t.data = append(t.data, chunk...)
	if len(t.data) > t.limit {
		t.data = t.data[len(t.data)-t.limit:]
	}
	return len(chunk), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.data))
}

// Available indica si hay un ejecutable de renderizador configurado y presente.
func (c *Client) Available() error {
	_, err := c.binaryPath()
	return err
}

func (c *Client) binaryPath() (string, error) {
	if strings.TrimSpace(c.Binary) == "" {
		return "", fmt.Errorf("%w: no renderer binary configured", ErrUnavailable)
	}
	if !strings.ContainsRune(c.Binary, os.PathSeparator) && !strings.Contains(c.Binary, "/") {
		path, err := exec.LookPath(c.Binary)
		if err != nil {
			return "", fmt.Errorf("%w: %s is not executable: %v", ErrUnavailable, c.Binary, err)
		}
		return path, nil
	}
	info, err := os.Stat(c.Binary)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a file", ErrUnavailable, c.Binary)
	}
	return c.Binary, nil
}

func (c *Client) idleTimeout() time.Duration {
	if c.IdleTimeout == 0 {
		return DefaultIdleTimeout
	}
	return c.IdleTimeout
}

func (c *Client) requestTimeout() time.Duration {
	if c.RequestTimeout <= 0 {
		return DefaultRequestTimeout
	}
	return c.RequestTimeout
}

func (c *Client) maxFrameBytes() int {
	if c.MaxFrameBytes <= 0 {
		return DefaultMaxFrameBytes
	}
	return c.MaxFrameBytes
}

func (c *Client) name() string {
	if c.ClientName == "" {
		return "mailrail-render-client"
	}
	return c.ClientName
}

// PID es el id del proceso renderizador, o cero si no hay ninguno en marcha.
func (c *Client) PID() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || c.conn.cmd == nil || c.conn.cmd.Process == nil {
		return 0
	}
	return c.conn.cmd.Process.Pid
}

// Close termina el proceso renderizador. Se puede llamar más de una vez y la
// siguiente solicitud arranca un proceso nuevo.
func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.drop()
}

func (c *Client) drop() error {
	return c.dropWithin(context.Background(), 0)
}

// dropWithin cierra la conexión. Con grace > 0 deja primero que el hijo salga
// solo, porque matarlo en la ventana entre su respuesta y su salida haría que el
// llamador viera un fallo donde no hubo ninguno. El contexto es el del llamador:
// la espera del plazo es un máximo, y una cancelación no debe esperar el plazo
// completo.
func (c *Client) dropWithin(ctx context.Context, grace time.Duration) error {
	conn := c.conn
	c.conn = nil
	if conn == nil {
		return nil
	}
	return conn.stopWithin(ctx, grace)
}

func (conn *connection) stop() error {
	return conn.stopWithin(context.Background(), 0)
}

// stopWithin cierra la sesión, mata el proceso y lo recolecta, para que un
// reinicio no deje un zombi. Con grace > 0 le da ese plazo para salir por su
// cuenta antes de matarlo.
func (conn *connection) stopWithin(ctx context.Context, grace time.Duration) error {
	conn.mu.Lock()
	conn.deadErr = fmt.Errorf("%w: the client closed the session", ErrUnavailable)
	calls := conn.calls
	conn.calls = map[uint64]*call{}
	conn.mu.Unlock()
	for _, pending := range calls {
		pending.err = conn.deadErr
		close(pending.done)
	}
	conn.stdin.Close()
	if conn.cmd == nil || conn.cmd.Process == nil {
		conn.isolation.release()
		return nil
	}
	if grace > 0 {
		exited := make(chan error, 1)
		go func() { exited <- conn.cmd.Wait() }()
		select {
		case err := <-exited:
			// El proceso ya salió, pero un descendiente suyo puede seguir vivo
			// en el grupo: terminar no cambia el resultado de Wait ni convierte
			// la salida limpia en error, porque Wait ya la recolectó. En Windows
			// Kill sobre un proceso terminado no hace nada y el trabajo, que se
			// cierra justo después, cubre a los descendientes.
			terminate(conn.cmd)
			conn.isolation.release()
			return err
		case <-time.After(grace):
		case <-ctx.Done():
			// El llamador dejó de esperar: los 2 s son un máximo, no un mínimo.
			// Matar y recolectar igualmente, para no dejar un zombi, y devolver
			// la cancelación.
			terminate(conn.cmd)
			<-exited
			conn.isolation.release()
			return ctx.Err()
		}
		terminate(conn.cmd)
		err := <-exited
		conn.isolation.release()
		return err
	}
	terminate(conn.cmd)
	err := conn.cmd.Wait()
	// Cerrar el trabajo después de recolectar el proceso: con kill-on-close el
	// handle es lo que mata a un hijo que no escuchó terminate.
	conn.isolation.release()
	return err
}

func (c *Client) ensure(ctx context.Context) error {
	if c.conn != nil && c.conn.alive() {
		return nil
	}
	// Un fallo al recolectar el proceso anterior no es fatal: el siguiente lo
	// sustituye.
	_ = c.drop()
	if c.SandboxRoot == "" {
		return c.start(ctx, false)
	}
	// Fase 1: sondeo sin la bandera. La única forma de saber si el renderizador
	// la acepta es la que él mismo declara en initialize.
	if err := c.start(ctx, false); err != nil {
		return err
	}
	feature := c.conn.sandbox
	_ = c.drop()
	if feature == nil || !feature.Supported {
		return fmt.Errorf("%w: the renderer cannot apply the requested sandbox: it does not advertise the landlock mechanism", ErrUnavailable)
	}
	// Fase 2: la bandera viaja, y la sesión arrancada con ella tiene que
	// confirmar que el kernel aplicó el confinamiento, archivos y red. Un hijo
	// que acepte la bandera y no confirme una de las dos mitades no es una
	// sesión servible: el llamador cae a su fallback, nunca a un render sin
	// confinamiento.
	if err := c.start(ctx, true); err != nil {
		return err
	}
	confirmed := c.conn.sandbox
	// El renderizador confirma la raíz canónica: el cliente la compara canónica
	// también, para que una ruta con un enlace simbólico no falsifique ni un
	// éxito ni un fallo.
	requested := c.SandboxRoot
	if resolved, err := filepath.EvalSymlinks(c.SandboxRoot); err == nil {
		requested = resolved
	}
	if confirmed == nil || !confirmed.Active || confirmed.Root != requested {
		_ = c.drop()
		return fmt.Errorf("%w: the renderer did not confirm the sandbox for %q", ErrUnavailable, c.SandboxRoot)
	}
	if !confirmed.NetworkActive {
		_ = c.drop()
		return fmt.Errorf("%w: the renderer did not confirm the network part of the sandbox (seccomp) for %q", ErrUnavailable, c.SandboxRoot)
	}
	return nil
}

// start arranca el hijo, lo aísla y completa initialize. sandboxed añade
// --sandbox-root a la línea de órdenes. Deja la conexión en c.conn.
func (c *Client) start(ctx context.Context, sandboxed bool) error {
	cmd, err := c.command(ctx, sandboxed)
	if err != nil {
		return err
	}
	// El trabajo se crea antes de que el proceso exista; se le asigna justo
	// después de Start.
	isolation := newIsolation(c.memoryLimit())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		releaseIsolation(isolation)
		return fmt.Errorf("%w: renderer stdin: %v", ErrUnavailable, err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		releaseIsolation(isolation)
		return fmt.Errorf("%w: renderer stdout: %v", ErrUnavailable, err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		stdin.Close()
		stdout.Close()
		releaseIsolation(isolation)
		return fmt.Errorf("%w: renderer stderr: %v", ErrUnavailable, err)
	}
	if err := cmd.Start(); err != nil {
		releaseIsolation(isolation)
		return fmt.Errorf("%w: start %s: %v", ErrUnavailable, cmd.Path, err)
	}
	if err := isolation.attach(cmd.Process); err != nil {
		// Un hijo fuera del trabajo no está acotado: se descarta la sesión en vez
		// de seguir con una garantía que no se cumple.
		terminate(cmd)
		_ = cmd.Wait()
		releaseIsolation(isolation)
		return fmt.Errorf("%w: isolate %s: %v", ErrUnavailable, cmd.Path, err)
	}
	stderr := &tailBuffer{}
	conn := &connection{
		cmd:        cmd,
		stdin:      stdin,
		stderr:     stderr,
		isolation:  isolation,
		calls:      map[uint64]*call{},
		readLimit:  c.maxFrameBytes(),
		writeLimit: c.maxFrameBytes(),
	}
	go conn.read(bufio.NewReaderSize(stdout, 64<<10))
	go func() {
		buffer := make([]byte, 4096)
		for {
			read, readErr := stderrPipe.Read(buffer)
			if read > 0 {
				stderr.Write(buffer[:read])
			}
			if readErr != nil {
				return
			}
		}
	}()
	c.conn = conn
	if err := c.initialize(ctx, conn); err != nil {
		conn.stop()
		c.conn = nil
		return err
	}
	c.mu.Lock()
	c.lastSandbox = conn.sandbox
	c.mu.Unlock()
	return nil
}

// command construye la línea de órdenes del renderizador. Las pruebas sustituyen
// c.spawn; el parámetro sandboxed decide si --sandbox-root viaja.
func (c *Client) command(ctx context.Context, sandboxed bool) (*exec.Cmd, error) {
	if c.spawn != nil {
		return c.spawn(ctx)
	}
	return c.buildCommand(ctx, sandboxed)
}

// buildCommand es la línea de órdenes real, sin el gancho de pruebas, para que
// una prueba que envuelve a command pueda extenderla sin recursión.
func (c *Client) buildCommand(ctx context.Context, sandboxed bool) (*exec.Cmd, error) {
	binary, err := c.binaryPath()
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, len(c.ExtraArgs)+8)
	args = append(args, c.ExtraArgs...)
	args = append(args,
		"ipc", "--stdio",
		"--idle-timeout-ms", strconv.FormatInt(c.idleTimeout().Milliseconds(), 10),
		"--max-frame-bytes", strconv.Itoa(c.maxFrameBytes()),
	)
	if c.Root != "" {
		args = append(args, "--root", c.Root)
	}
	if sandboxed {
		args = append(args, "--sandbox-root", c.SandboxRoot)
	}
	cmd := exec.Command(binary, args...)
	// El hijo no hereda el entorno del cliente: recibe solo lo que necesita.
	cmd.Env = c.rendererEnvironment()
	isolate(cmd)
	return cmd, nil
}

func (c *connection) alive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deadErr == nil
}

func (c *connection) failure() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.deadErr
}

// read demultiplexa las respuestas por id de solicitud. Un frame binario se
// empareja con la respuesta JSON que le sigue para el mismo id.
func (c *connection) read(reader *bufio.Reader) {
	for {
		received, err := decodeFrame(reader, c.readLimit)
		if err != nil {
			c.fail(c.describeFailure(err))
			return
		}
		switch received.kind {
		case frameResponseBinary:
			c.deliverBinary(received.requestID, received.payload)
		case frameResponseJSON:
			c.deliverJSON(received.requestID, received.payload)
		case frameRequestBinary, frameRequestJSON:
			// Un servidor nunca envía solicitudes: se trata como sesión rota.
			c.fail(protocolErrorf("malformed_frame", true, "the renderer sent a %s frame", received.kind))
			return
		}
	}
}

// describeFailure convierte un flujo muerto en un error por el que el llamador
// puede ramificar, y añade las últimas palabras del renderizador: con stdout
// aislado para el protocolo, los diagnósticos de Blitz y sus dependencias llegan
// por stderr.
func (c *connection) describeFailure(err error) error {
	cause := "the renderer closed the protocol channel"
	if err != nil && !errors.Is(err, io.EOF) {
		cause = err.Error()
	}
	if tail := c.stderr.String(); tail != "" {
		return fmt.Errorf("%w: %s: %s", ErrUnavailable, cause, tail)
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, cause)
}

func (c *connection) deliverBinary(id uint64, payload []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pending, ok := c.calls[id]
	if !ok {
		// Una respuesta que nadie espera: se agotó su tiempo y debe descartarse.
		return
	}
	if len(pending.binary) >= maxBinaryFrames {
		return
	}
	pending.binary = append(pending.binary, payload)
}

func (c *connection) deliverJSON(id uint64, payload []byte) {
	c.mu.Lock()
	pending, ok := c.calls[id]
	if ok {
		delete(c.calls, id)
	}
	c.mu.Unlock()
	if !ok {
		return
	}
	pending.json = payload
	close(pending.done)
}

func (c *connection) fail(err error) {
	c.mu.Lock()
	if c.deadErr != nil {
		c.mu.Unlock()
		return
	}
	c.deadErr = err
	pending := c.calls
	c.calls = map[uint64]*call{}
	c.mu.Unlock()
	for _, waiting := range pending {
		waiting.err = err
		close(waiting.done)
	}
}

// exchange escribe una solicitud y espera su respuesta.
func (c *Client) exchange(ctx context.Context, conn *connection, op string, id uint64, params any) (callResult, error) {
	body, err := json.Marshal(struct {
		Op     string `json:"op"`
		Params any    `json:"params"`
	}{Op: op, Params: params})
	if err != nil {
		return callResult{}, fmt.Errorf("renderclient: encode %s: %w", op, err)
	}
	waiting := &call{done: make(chan struct{})}
	conn.mu.Lock()
	if conn.deadErr != nil {
		conn.mu.Unlock()
		return callResult{}, conn.deadErr
	}
	conn.calls[id] = waiting
	conn.mu.Unlock()
	if err := conn.write(frame{kind: frameRequestJSON, requestID: id, payload: body}); err != nil {
		c.forget(conn, id)
		return callResult{}, err
	}
	timeout := c.requestTimeout()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-waiting.done:
	case <-timer.C:
		c.forget(conn, id)
		return callResult{}, fmt.Errorf("%w: %s did not answer in %s", ErrTimeout, op, timeout)
	case <-ctx.Done():
		c.forget(conn, id)
		if ctx.Err() == context.DeadlineExceeded {
			return callResult{}, fmt.Errorf("%w: %v", ErrTimeout, ctx.Err())
		}
		return callResult{}, ctx.Err()
	}
	if waiting.err != nil {
		return callResult{}, waiting.err
	}
	return decodeAnswer(op, id, waiting.json, waiting.binary)
}

func decodeAnswer(op string, id uint64, payload []byte, binary [][]byte) (callResult, error) {
	var envelope struct {
		ID     uint64          `json:"id"`
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			Retryable bool   `json:"retryable"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		return callResult{}, protocolErrorf("malformed_response", true, "%s answered with invalid JSON: %v", op, err)
	}
	if envelope.ID != id {
		return callResult{}, protocolErrorf("malformed_response", true, "%s answered request %d, asked %d", op, envelope.ID, id)
	}
	if !envelope.OK {
		if envelope.Error == nil {
			return callResult{}, protocolErrorf("malformed_response", true, "%s refused the request without a reason", op)
		}
		return callResult{}, &APIError{Code: envelope.Error.Code, Message: envelope.Error.Message, Retryable: envelope.Error.Retryable}
	}
	return callResult{result: envelope.Result, binary: binary}, nil
}

func (c *Client) forget(conn *connection, id uint64) {
	conn.mu.Lock()
	delete(conn.calls, id)
	conn.mu.Unlock()
}

func (c *connection) write(f frame) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.sequence++
	f.sequence = c.sequence
	data, err := encodeFrame(f, c.writeLimit)
	if err != nil {
		return err
	}
	if _, err := c.stdin.Write(data); err != nil {
		c.fail(fmt.Errorf("%w: write to the renderer: %v", ErrUnavailable, err))
		return c.failure()
	}
	return nil
}

// initialize negocia el protocolo y valida lo que el renderizador declara.
func (c *Client) initialize(ctx context.Context, conn *connection) error {
	id := c.takeID()
	result, err := c.exchange(ctx, conn, "initialize", id, struct {
		ProtocolVersion int    `json:"protocol_version"`
		Client          string `json:"client"`
	}{ProtocolVersion: int(ProtocolVersion), Client: c.name()})
	if err != nil {
		return err
	}
	var answer struct {
		ProtocolVersion int      `json:"protocol_version"`
		Server          string   `json:"server"`
		PID             int      `json:"pid"`
		Operations      []string `json:"operations"`
		Limits          struct {
			MaxFrameBytes   int `json:"max_frame_bytes"`
			MaxRequestBytes int `json:"max_request_bytes"`
		} `json:"limits"`
		Painting string   `json:"painting"`
		Features struct {
			Sandbox *sandboxFeature `json:"sandbox"`
		} `json:"features"`
	}
	if err := json.Unmarshal(result.result, &answer); err != nil {
		return protocolErrorf("malformed_response", true, "initialize answered with invalid JSON: %v", err)
	}
	conn.sandbox = answer.Features.Sandbox
	if answer.ProtocolVersion != int(ProtocolVersion) {
		return protocolErrorf("unsupported_version", true, "initialize answered protocol %d, client speaks %d", answer.ProtocolVersion, ProtocolVersion)
	}
	offered := make(map[string]bool, len(answer.Operations))
	for _, op := range answer.Operations {
		offered[op] = true
	}
	for _, op := range requiredOperations {
		if !offered[op] {
			return protocolErrorf("unsupported_version", true, "initialize did not offer the %q operation", op)
		}
	}
	if answer.Limits.MaxFrameBytes > 0 && answer.Limits.MaxFrameBytes < conn.writeLimit {
		conn.writeLimit = answer.Limits.MaxFrameBytes
	}
	return nil
}

// requiredOperations son las operaciones que llama este cliente. Un renderizador
// con menos no puede servir a un visor, así que la sesión se rechaza en vez de
// fallar después en la primera llamada ausente.
var requiredOperations = []string{
	"initialize", "load_document", "render", "get_layout", "get_links",
	"get_images", "hit_test", "resize", "scroll", "release_document", "shutdown",
}

func (c *Client) takeID() uint64 {
	c.nextID++
	return c.nextID
}

// call ejecuta una solicitud y reinicia el renderizador una vez si murió.
func (c *Client) call(ctx context.Context, op string, params any) (callResult, error) {
	if err := c.ensure(ctx); err != nil {
		return callResult{}, err
	}
	conn := c.conn
	id := c.takeID()
	result, err := c.exchange(ctx, conn, op, id, params)
	if err == nil || !errors.Is(err, ErrUnavailable) {
		return result, err
	}
	// El proceso ya no está. Reiniciar y repetir la solicitud una vez es lo que
	// hace recuperable una caída; los ids de documento no sobreviven, así que la
	// respuesta puede ser document_not_found y el llamador debe tratarla.
	_ = c.drop()
	if err := c.ensure(ctx); err != nil {
		return callResult{}, err
	}
	return c.exchange(ctx, c.conn, op, c.takeID(), params)
}

func decodeResult(op string, result callResult, out any) error {
	if out == nil {
		return nil
	}
	if len(result.result) == 0 {
		return protocolErrorf("malformed_response", false, "%s answered without a result", op)
	}
	if err := json.Unmarshal(result.result, out); err != nil {
		return fmt.Errorf("renderclient: %s result: %w", op, err)
	}
	return nil
}

func (c *Client) rememberViewport(id uint64, viewport Viewport) {
	if c.viewports == nil {
		c.viewports = map[uint64]Viewport{}
	}
	c.viewports[id] = viewport
}

func (c *Client) viewportFor(id uint64, fallback Viewport) (Viewport, error) {
	if viewport, ok := c.viewports[id]; ok {
		return viewport, nil
	}
	if fallback.Valid() {
		return fallback, nil
	}
	return Viewport{}, fmt.Errorf("renderclient: document %d has no known viewport", id)
}

func (c *Client) forgetViewport(id uint64) {
	delete(c.viewports, id)
}

// LoadDocument pide al renderizador analizar y maquetar un fixture local. La ruta
// es relativa a la raíz configurada, o absoluta dentro de ella.
func (c *Client) LoadDocument(ctx context.Context, path string, viewport Viewport, offsetY float64) (Document, error) {
	if strings.TrimSpace(path) == "" {
		return Document{}, errors.New("renderclient: load_document needs a path")
	}
	if HasControl(path) {
		return Document{}, errors.New("renderclient: the document path carries control characters")
	}
	if !viewport.Valid() {
		return Document{}, fmt.Errorf("renderclient: load_document needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	result, err := c.call(ctx, "load_document", struct {
		Path     string   `json:"path"`
		Viewport Viewport `json:"viewport"`
		OffsetY  float64  `json:"offset_y"`
	}{Path: path, Viewport: viewport, OffsetY: offsetY})
	if err != nil {
		return Document{}, err
	}
	var answer Document
	if err := decodeResult("load_document", result, &answer); err != nil {
		return Document{}, err
	}
	if answer.ID == 0 {
		return Document{}, protocolErrorf("malformed_response", false, "load_document answered without a document id")
	}
	switch answer.Kind {
	case "html", "eml":
	default:
		return Document{}, protocolErrorf("malformed_response", false, "load_document reported fixture kind %q", answer.Kind)
	}
	if err := answer.Summary.Validate(viewport); err != nil {
		return Document{}, err
	}
	c.rememberViewport(answer.ID, viewport)
	return answer, nil
}

// Render maqueta el documento otra vez y devuelve el PNG pintado por el motor. La
// imagen viaja en su propio frame binario; tamaño, dimensiones y digest se
// verifican contra los bytes antes de que el llamador pueda dibujarla.
func (c *Client) Render(ctx context.Context, documentID uint64, viewport Viewport, offsetY float64) (Render, error) {
	if !viewport.Valid() {
		return Render{}, fmt.Errorf("renderclient: render needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	result, err := c.call(ctx, "render", struct {
		DocumentID uint64   `json:"document_id"`
		Viewport   Viewport `json:"viewport"`
		OffsetY    float64  `json:"offset_y"`
		CancelKey  string   `json:"cancel_key"`
	}{DocumentID: documentID, Viewport: viewport, OffsetY: offsetY, CancelKey: "render"})
	if err != nil {
		return Render{}, err
	}
	var answer struct {
		DocumentID uint64 `json:"document_id"`
		Image      struct {
			Encoding  string `json:"encoding"`
			MediaType string `json:"media_type"`
			Bytes     int    `json:"bytes"`
			SHA256    string `json:"sha256"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"image"`
		Summary Summary `json:"summary"`
	}
	if err := decodeResult("render", result, &answer); err != nil {
		return Render{}, err
	}
	if answer.DocumentID != documentID {
		return Render{}, protocolErrorf("malformed_response", false, "render answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if len(result.binary) != 1 {
		return Render{}, protocolErrorf("malformed_response", false, "render sent %d binary frames, expected one", len(result.binary))
	}
	png := result.binary[0]
	if answer.Image.Encoding != "binary-frame" || answer.Image.MediaType != "image/png" {
		return Render{}, protocolErrorf("malformed_response", false, "render reported encoding %q / %q", answer.Image.Encoding, answer.Image.MediaType)
	}
	if answer.Image.Bytes != len(png) {
		return Render{}, protocolErrorf("malformed_response", false, "render declared %d bytes, sent %d", answer.Image.Bytes, len(png))
	}
	if err := answer.Summary.Validate(viewport); err != nil {
		return Render{}, err
	}
	width, height, err := pngSize(png)
	if err != nil {
		return Render{}, err
	}
	if width != answer.Image.Width || height != answer.Image.Height {
		return Render{}, protocolErrorf("malformed_response", false, "render declared %dx%d, the PNG is %dx%d", answer.Image.Width, answer.Image.Height, width, height)
	}
	if width != viewport.Width || height != viewport.Height {
		return Render{}, protocolErrorf("malformed_response", false, "render painted %dx%d for a %dx%d viewport", width, height, viewport.Width, viewport.Height)
	}
	digest := sha256.Sum256(png)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), answer.Image.SHA256) {
		return Render{}, protocolErrorf("malformed_response", false, "render digest does not match the bytes it sent")
	}
	c.rememberViewport(documentID, viewport)
	return Render{PNG: png, Width: width, Height: height, Bytes: len(png), SHA256: strings.ToLower(answer.Image.SHA256), Summary: answer.Summary}, nil
}

// Render es un frame pintado.
type Render struct {
	PNG     []byte
	Bytes   int
	Width   int
	Height  int
	SHA256  string
	Summary Summary
}

// pngSize lee las dimensiones de la cabecera PNG. La respuesta de render es
// binario no confiable: primero van la firma y el IHDR, y no se decodifica nada
// más.
func pngSize(png []byte) (int, int, error) {
	signature := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	if len(png) < 24 || string(png[:8]) != string(signature) {
		return 0, 0, protocolErrorf("malformed_response", false, "render did not send a PNG")
	}
	if string(png[12:16]) != "IHDR" {
		return 0, 0, protocolErrorf("malformed_response", false, "render PNG has no IHDR chunk")
	}
	width := int(uint32(png[16])<<24 | uint32(png[17])<<16 | uint32(png[18])<<8 | uint32(png[19]))
	height := int(uint32(png[20])<<24 | uint32(png[21])<<16 | uint32(png[22])<<8 | uint32(png[23]))
	if width <= 0 || height <= 0 {
		return 0, 0, protocolErrorf("malformed_response", false, "render PNG is %dx%d", width, height)
	}
	return width, height, nil
}

// GetLayout devuelve la geometría del documento activo, remaquetada para el
// viewport y el desplazamiento indicados.
func (c *Client) GetLayout(ctx context.Context, documentID uint64, viewport Viewport, offsetY float64) (Layout, error) {
	if !viewport.Valid() {
		return Layout{}, fmt.Errorf("renderclient: get_layout needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	result, err := c.call(ctx, "get_layout", struct {
		DocumentID uint64   `json:"document_id"`
		Viewport   Viewport `json:"viewport"`
		OffsetY    float64  `json:"offset_y"`
	}{DocumentID: documentID, Viewport: viewport, OffsetY: offsetY})
	if err != nil {
		return Layout{}, err
	}
	var answer struct {
		DocumentID uint64          `json:"document_id"`
		Outline    json.RawMessage `json:"outline"`
	}
	if err := decodeResult("get_layout", result, &answer); err != nil {
		return Layout{}, err
	}
	if answer.DocumentID != documentID {
		return Layout{}, protocolErrorf("malformed_response", false, "get_layout answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if len(answer.Outline) == 0 {
		return Layout{}, protocolErrorf("malformed_response", false, "get_layout answered without an outline")
	}
	var layout Layout
	if err := json.Unmarshal(answer.Outline, &layout); err != nil {
		return Layout{}, fmt.Errorf("renderclient: get_layout outline: %w", err)
	}
	layout.DocumentID = documentID
	if err := layout.Validate(viewport); err != nil {
		return Layout{}, err
	}
	c.rememberViewport(documentID, viewport)
	return layout, nil
}

// GetLinks devuelve los rectángulos clicables del documento activo. El motor los
// deriva de las tiradas de texto y las cajas de imagen.
func (c *Client) GetLinks(ctx context.Context, documentID uint64) ([]Link, error) {
	viewport, err := c.viewportFor(documentID, Viewport{})
	if err != nil {
		return nil, err
	}
	result, err := c.call(ctx, "get_links", struct {
		DocumentID uint64 `json:"document_id"`
	}{DocumentID: documentID})
	if err != nil {
		return nil, err
	}
	var answer struct {
		DocumentID uint64   `json:"document_id"`
		Viewport   Viewport `json:"viewport"`
		Scroll     Scroll   `json:"scroll"`
		Links      []Link   `json:"links"`
	}
	if err := decodeResult("get_links", result, &answer); err != nil {
		return nil, err
	}
	if answer.DocumentID != documentID {
		return nil, protocolErrorf("malformed_response", false, "get_links answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if answer.Viewport != viewport {
		return nil, protocolErrorf("malformed_response", false, "get_links reported a %dx%d viewport, the document was laid out at %dx%d", answer.Viewport.Width, answer.Viewport.Height, viewport.Width, viewport.Height)
	}
	for index, link := range answer.Links {
		if err := validateLink(index, link, viewport); err != nil {
			return nil, err
		}
	}
	return answer.Links, nil
}

// Resize maqueta el mismo documento para otro viewport.
func (c *Client) Resize(ctx context.Context, documentID uint64, viewport Viewport, offsetY float64) (Summary, error) {
	if !viewport.Valid() {
		return Summary{}, fmt.Errorf("renderclient: resize needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	result, err := c.call(ctx, "resize", struct {
		DocumentID uint64   `json:"document_id"`
		Viewport   Viewport `json:"viewport"`
		OffsetY    float64  `json:"offset_y"`
	}{DocumentID: documentID, Viewport: viewport, OffsetY: offsetY})
	if err != nil {
		return Summary{}, err
	}
	var answer struct {
		DocumentID uint64  `json:"document_id"`
		Summary    Summary `json:"summary"`
	}
	if err := decodeResult("resize", result, &answer); err != nil {
		return Summary{}, err
	}
	if answer.DocumentID != documentID {
		return Summary{}, protocolErrorf("malformed_response", false, "resize answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if err := answer.Summary.Validate(viewport); err != nil {
		return Summary{}, err
	}
	c.rememberViewport(documentID, viewport)
	return answer.Summary, nil
}

// Scroll aplica un desplazamiento absoluto desde el origen del documento. El motor
// lo recorta y el summary informa lo que aplicó de verdad.
func (c *Client) Scroll(ctx context.Context, documentID uint64, offsetY float64, viewport Viewport) (Summary, error) {
	if !viewport.Valid() {
		return Summary{}, fmt.Errorf("renderclient: scroll needs a visible viewport, got %dx%d", viewport.Width, viewport.Height)
	}
	if !finiteNumber(offsetY) || offsetY < 0 {
		return Summary{}, fmt.Errorf("renderclient: scroll offset %v is not usable", offsetY)
	}
	result, err := c.call(ctx, "scroll", struct {
		DocumentID uint64   `json:"document_id"`
		OffsetY    float64  `json:"offset_y"`
		Viewport   Viewport `json:"viewport"`
	}{DocumentID: documentID, OffsetY: offsetY, Viewport: viewport})
	if err != nil {
		return Summary{}, err
	}
	var answer struct {
		DocumentID uint64  `json:"document_id"`
		Summary    Summary `json:"summary"`
	}
	if err := decodeResult("scroll", result, &answer); err != nil {
		return Summary{}, err
	}
	if answer.DocumentID != documentID {
		return Summary{}, protocolErrorf("malformed_response", false, "scroll answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if err := answer.Summary.Validate(viewport); err != nil {
		return Summary{}, err
	}
	c.rememberViewport(documentID, viewport)
	return answer.Summary, nil
}

// HitTest pregunta qué toca un punto del viewport. Las coordenadas son píxeles
// CSS de viewport con el scroll ya aplicado.
func (c *Client) HitTest(ctx context.Context, documentID uint64, x, y float64) (Hit, error) {
	viewport, err := c.viewportFor(documentID, Viewport{})
	if err != nil {
		return Hit{}, err
	}
	if !finiteNumber(x) || !finiteNumber(y) {
		return Hit{}, fmt.Errorf("renderclient: hit test point %v,%v is not usable", x, y)
	}
	result, err := c.call(ctx, "hit_test", struct {
		DocumentID uint64  `json:"document_id"`
		X          float64 `json:"x"`
		Y          float64 `json:"y"`
	}{DocumentID: documentID, X: x, Y: y})
	if err != nil {
		return Hit{}, err
	}
	var answer struct {
		DocumentID uint64 `json:"document_id"`
		Hit        Hit    `json:"hit"`
	}
	if err := decodeResult("hit_test", result, &answer); err != nil {
		return Hit{}, err
	}
	if answer.DocumentID != documentID {
		return Hit{}, protocolErrorf("malformed_response", false, "hit_test answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if !answer.Hit.InViewport {
		// Fuera del viewport no hay objetivo: nunca se inventa uno.
		answer.Hit.Link, answer.Hit.Image, answer.Hit.TextRun = nil, nil, nil
	}
	if err := answer.Hit.Validate(viewport); err != nil {
		return Hit{}, err
	}
	return answer.Hit, nil
}

// ReleaseDocument libera el documento y sus recursos en el renderizador.
func (c *Client) ReleaseDocument(ctx context.Context, documentID uint64) error {
	result, err := c.call(ctx, "release_document", struct {
		DocumentID uint64 `json:"document_id"`
	}{DocumentID: documentID})
	if err != nil {
		return err
	}
	var answer struct {
		DocumentID      uint64 `json:"document_id"`
		DocumentsLoaded int    `json:"documents_loaded"`
	}
	if err := decodeResult("release_document", result, &answer); err != nil {
		return err
	}
	if answer.DocumentID != documentID {
		return protocolErrorf("malformed_response", false, "release_document answered document %d, asked %d", answer.DocumentID, documentID)
	}
	if answer.DocumentsLoaded < 0 {
		return protocolErrorf("malformed_response", false, "release_document reported %d loaded documents", answer.DocumentsLoaded)
	}
	c.forgetViewport(documentID)
	return nil
}

// Shutdown pide al renderizador salir y termina la sesión.
func (c *Client) Shutdown(ctx context.Context) error {
	c.mu.Lock()
	running := c.conn != nil
	c.mu.Unlock()
	if !running {
		return nil
	}
	result, err := c.call(ctx, "shutdown", struct{}{})
	if err == nil {
		var answer struct {
			Shutdown bool `json:"shutdown"`
		}
		err = decodeResult("shutdown", result, &answer)
	}
	c.mu.Lock()
	dropErr := c.dropWithin(ctx, shutdownGrace)
	c.mu.Unlock()
	if err != nil {
		return err
	}
	if dropErr != nil && !errors.Is(dropErr, os.ErrProcessDone) {
		return fmt.Errorf("renderclient: waiting for the renderer to exit: %w", dropErr)
	}
	return nil
}

// RootFor es el directorio que el renderizador debe tratar como única raíz legible
// para una ruta de fixture: el propio directorio del archivo, en absoluto.
func RootFor(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("renderclient: resolve %s: %w", path, err)
	}
	return filepath.Dir(absolute), nil
}
