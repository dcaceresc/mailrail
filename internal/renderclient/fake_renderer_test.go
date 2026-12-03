package renderclient

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// El renderizador falso es el doble de pruebas del paquete: habla los mismos
// frames que el proceso de Rust, así que el framing, el demultiplexado, los
// límites y el reinicio se ejercitan sin Blitz. Corre como este binario de
// pruebas reejecutado, y TestMain lo intercepta antes de cualquier prueba.
//
// La configuración viaja en la línea de órdenes y no en el entorno, porque el
// cliente limpia el entorno del hijo y el doble tiene que arrancar igual:
//
//	<exe> mailrail-fake-renderer <mode> <logPath> [path]
//
// mode es qué respuesta dar (ver fakeAnswer); logPath recibe una línea por
// solicitud; path es el archivo que la prueba de aislamiento le pide leer.
func TestMain(m *testing.M) {
	if config, ok := parseFakeConfig(os.Args); ok {
		os.Exit(fakeRenderer(config))
	}
	if config, ok := parseProbeConfig(os.Args); ok {
		os.Exit(fakeClientProbe(config))
	}
	os.Exit(m.Run())
}

// fakeConfig es cómo se reejecuta este binario como renderizador falso.
type fakeConfig struct {
	mode    string
	logPath string
	path    string
}

const fakeRendererMarker = "mailrail-fake-renderer"

func fakeArgs(config fakeConfig) []string {
	return []string{fakeRendererMarker, config.mode, config.logPath, config.path}
}

func parseFakeConfig(args []string) (fakeConfig, bool) {
	return parseMarkedArgs(args, fakeRendererMarker)
}

// parseMarkedArgs busca el marcador que distingue un proceso reejecutado de la
// ejecución normal de las pruebas y toma los tres argumentos que le siguen.
func parseMarkedArgs(args []string, marker string) (fakeConfig, bool) {
	for index, arg := range args {
		if arg != marker {
			continue
		}
		config := fakeConfig{}
		rest := args[index+1:]
		if len(rest) > 0 {
			config.mode = rest[0]
		}
		if len(rest) > 1 {
			config.logPath = rest[1]
		}
		if len(rest) > 2 {
			config.path = rest[2]
		}
		return config, true
	}
	return fakeConfig{}, false
}

type fakeWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (f *fakeWriter) send(frame frame) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data, err := encodeFrame(frame, DefaultMaxFrameBytes)
	if err != nil {
		return
	}
	f.w.Write(data)
}

func (f *fakeWriter) sendJSON(id uint64, payload []byte) {
	f.send(frame{kind: frameResponseJSON, requestID: id, payload: payload})
}

func fakeRenderer(config fakeConfig) int {
	mode := config.mode
	logPath := config.logPath
	if mode == "observe" {
		writeFakeObservation(config)
	}
	reader := bufio.NewReader(os.Stdin)
	writer := &fakeWriter{w: os.Stdout}
	for {
		request, err := decodeFrame(reader, DefaultMaxFrameBytes)
		if err != nil {
			if err == io.EOF {
				return 0
			}
			return 0
		}
		var body struct {
			Op     string          `json:"op"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(request.payload, &body); err != nil {
			return 2
		}
		appendLog(logPath, body.Op)
		if body.Op == "initialize" && mode == "hold" {
			// El hijo responde la sesión y deja de leer su entrada: nada lo
			// despierta cuando su cliente desaparece, así que solo el trabajo puede
			// matarlo.
			writer.sendJSON(request.requestID, fakeOK(request.requestID, fakeInitialize("all")))
			for {
				time.Sleep(time.Hour)
			}
		}
		if mode == "crash_once" && body.Op == "initialize" {
			writer.sendJSON(request.requestID, fakeOK(request.requestID, fakeInitialize("all")))
			marker := logPath + ".crash"
			if _, err := os.Stat(marker); err != nil {
				os.WriteFile(marker, []byte("1"), 0o600)
				return 1
			}
			continue
		}
		if mode == "bad_magic" && body.Op != "initialize" {
			// Un frame completo con magia incorrecta: el cliente debe rechazarlo y
			// tratar el flujo como irrecuperable.
			bad, err := encodeFrame(frame{
				kind:      frameResponseJSON,
				requestID: request.requestID,
				payload:   fakeOK(request.requestID, map[string]any{}),
			}, DefaultMaxFrameBytes)
			if err != nil {
				return 2
			}
			bad[4] = 'X'
			writer.mu.Lock()
			writer.w.Write(bad)
			writer.mu.Unlock()
			continue
		}
		if mode == "slow" && body.Op == "render" {
			id := request.requestID
			go func() {
				time.Sleep(200 * time.Millisecond)
				fakeRender(writer, mode, id, body.Params)
			}()
			continue
		}
		if mode == "mismatch_id" {
			writer.sendJSON(request.requestID, fakeOK(request.requestID+1000, map[string]any{"links": []any{}}))
			continue
		}
		if mode == "refuse" && body.Op == "get_layout" {
			writer.sendJSON(request.requestID, fakeError(request.requestID, "document_not_found", "the document was released"))
			continue
		}
		if mode == "missing_op" && body.Op == "initialize" {
			writer.sendJSON(request.requestID, fakeOK(request.requestID, fakeInitialize("partial")))
			continue
		}
		if (mode == "sandbox" || mode == "nosandbox" || mode == "nonetwork") && body.Op == "initialize" {
			// La prueba lee este registro: si la línea aparece, la bandera viajó
			// de verdad en la línea de órdenes de este proceso, no en un campo
			// que nadie envía.
			if root, sandboxed := parseFakeSandboxRoot(os.Args); sandboxed {
				appendLog(logPath, "sandbox-root="+root)
			}
			writer.sendJSON(request.requestID, fakeOK(request.requestID, fakeInitialize(mode)))
			continue
		}
		if body.Op == "shutdown" {
			writer.sendJSON(request.requestID, fakeOK(request.requestID, map[string]any{"shutdown": true}))
			if mode == "slow_exit" {
				// Una salida que tarda lo suficiente para que matarla se note: el
				// cliente tiene que esperarla.
				time.Sleep(100 * time.Millisecond)
			}
			if mode == "hang_after_shutdown" {
				// Responde `shutdown` y no sale: sin cancelación el cliente consume
				// el plazo de gracia completo y mata; con una cancelación el cliente
				// no debe esperar ese plazo.
				for {
					time.Sleep(time.Hour)
				}
			}
			return 0
		}
		fakeAnswer(writer, mode, body.Op, request.requestID, body.Params)
	}
}

func fakeAnswer(writer *fakeWriter, mode, op string, id uint64, params json.RawMessage) {
	viewport := fakeViewport(params)
	switch op {
	case "initialize":
		writer.sendJSON(id, fakeOK(id, fakeInitialize("all")))
	case "load_document":
		fakeGreedy(mode)
		writer.sendJSON(id, fakeOK(id, map[string]any{
			"document_id":      7,
			"fixture":          "fixtures/fake.html",
			"fixture_kind":     "html",
			"plain_text":       false,
			"summary":          fakeSummary(viewport),
			"documents_loaded": 1,
		}))
	case "render":
		fakeRender(writer, mode, id, params)
	case "get_layout":
		writer.sendJSON(id, fakeOK(id, map[string]any{"document_id": 7, "outline": fakeOutline(mode, viewport)}))
	case "get_links":
		writer.sendJSON(id, fakeOK(id, map[string]any{
			"document_id": 7,
			"viewport":    viewport,
			"scroll":      map[string]any{"requested": 0.0, "applied": 0.0},
			"links":       fakeLinks(),
		}))
	case "get_images":
		fakeGetImages(writer, mode, id, params)
	case "hit_test":
		writer.sendJSON(id, fakeOK(id, map[string]any{"document_id": 7, "hit": fakeHit(params)}))
	case "resize", "scroll":
		writer.sendJSON(id, fakeOK(id, map[string]any{"document_id": 7, "summary": fakeSummary(viewport)}))
	case "release_document":
		writer.sendJSON(id, fakeOK(id, map[string]any{"document_id": 7, "documents_loaded": 0}))
	default:
		writer.sendJSON(id, fakeError(id, "unknown_operation", "the fake has no answer for this operation"))
	}
}

func fakeRender(writer *fakeWriter, mode string, id uint64, params json.RawMessage) {
	viewport := fakeViewport(params)
	png := fakePNG(viewport.Width, viewport.Height)
	digest := fakeDigest(png)
	if mode == "bad_digest" {
		digest = strings.Repeat("0", 64)
	}
	writer.send(frame{kind: frameResponseBinary, requestID: id, payload: png})
	writer.sendJSON(id, fakeOK(id, map[string]any{
		"document_id": 7,
		"image": map[string]any{
			"encoding":   "binary-frame",
			"media_type": "image/png",
			"bytes":      len(png),
			"sha256":     digest,
			"width":      viewport.Width,
			"height":     viewport.Height,
		},
		"summary": fakeSummary(viewport),
	}))
}

// fakeGetImages responde `get_images`: sin selección no envía ningún frame
// binario, y con ella manda un payload por imagen disponible. Cada modo hostil
// rompe una de las comprobaciones del cliente.
func fakeGetImages(writer *fakeWriter, mode string, id uint64, params json.RawMessage) {
	viewport := fakeViewport(params)
	images := fakeImages()
	answer := map[string]any{
		"document_id": 7,
		"viewport":    viewport,
		"images":      images,
	}
	var body struct {
		IncludeBytes string `json:"include_bytes"`
	}
	json.Unmarshal(params, &body)
	if body.IncludeBytes == "" || body.IncludeBytes == "none" {
		for _, image := range images {
			image["data"] = nil
			image["data_reason"] = "not-requested"
		}
		writer.sendJSON(id, fakeOK(id, answer))
		return
	}
	payload := fakeImagePNG(8, 4)
	width, height := 8, 4
	declared := len(payload)
	mediaType := "image/png"
	digest := fakeDigest(payload)
	frameIndex := 0
	extraFrame := false
	switch mode {
	case "image_bad_signature":
		payload[1] = 'X'
		digest = fakeDigest(payload)
	case "image_bad_declared_bytes":
		declared++
	case "image_bad_header":
		width++
	case "image_bad_media":
		mediaType = "image/webp"
	case "image_bad_digest":
		digest = strings.Repeat("0", 64)
	case "image_orphan_frame":
		extraFrame = true
	case "image_bad_frame":
		frameIndex = 5
	case "image_empty_payload":
		payload = nil
		declared = 0
		digest = fakeDigest(payload)
	}
	writer.send(frame{kind: frameResponseBinary, requestID: id, payload: payload})
	if extraFrame {
		writer.send(frame{kind: frameResponseBinary, requestID: id, payload: payload})
	}
	images[0]["data"] = map[string]any{
		"encoding":   "binary-frame",
		"frame":      frameIndex,
		"media_type": mediaType,
		"bytes":      declared,
		"sha256":     digest,
		"width":      width,
		"height":     height,
	}
	writer.sendJSON(id, fakeOK(id, answer))
}

// fakeImagePNG es un PNG real y pequeño, para que la cabecera se pueda decodificar
// igual que la de cualquier imagen del motor.
func fakeImagePNG(width, height int) []byte {
	canvas := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, color.NRGBA{R: uint8(x * 30), G: uint8(y * 60), B: 90, A: 255})
		}
	}
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		panic(err)
	}
	return buffer.Bytes()
}

// parseFakeSandboxRoot busca --sandbox-root en los argumentos del proceso,
// igual que el renderizador de verdad lo recibe de su línea de órdenes.
func parseFakeSandboxRoot(args []string) (string, bool) {
	for index, arg := range args {
		if arg == "--sandbox-root" && index+1 < len(args) {
			return args[index+1], true
		}
		if value, ok := strings.CutPrefix(arg, "--sandbox-root="); ok {
			return value, true
		}
	}
	return "", false
}

func fakeViewport(params json.RawMessage) Viewport {
	var body struct {
		Viewport Viewport `json:"viewport"`
	}
	json.Unmarshal(params, &body)
	if !body.Viewport.Valid() {
		return Viewport{Width: 200, Height: 100}
	}
	return body.Viewport
}

func fakeSummary(viewport Viewport) map[string]any {
	return map[string]any{
		"viewport": viewport,
		"scroll":   map[string]any{"requested": 0.0, "applied": 0.0},
		"document": map[string]any{"width": viewport.Width, "height": viewport.Height * 3},
		"images":   map[string]any{"total": 2, "available": 1, "blocked": 1, "markers": 0},
	}
}

func fakeInitialize(variant string) map[string]any {
	operations := []string{
		"initialize", "load_document", "render", "get_layout", "get_links",
		"get_images", "hit_test", "resize", "scroll", "load_resources",
		"release_document", "get_metrics", "shutdown",
	}
	if variant == "partial" {
		operations = []string{"initialize", "load_document", "render"}
	}
	features := map[string]any{}
	switch variant {
	case "sandbox", "nosandbox", "nonetwork":
		root, sandboxed := parseFakeSandboxRoot(os.Args)
		// El doble modela al renderizador de verdad: declara lo que su
		// kernel soporta y lo que la sesión que lo arrancó le pidió.
		// "nonetwork" modela un renderizador que confina archivos pero
		// no declara ni confirma la mitad de red (seccomp).
		features["sandbox"] = map[string]any{
			"supported": variant != "nosandbox",
			"mechanism": func() string {
				if variant == "nosandbox" {
					return "none"
				}
				return "landlock"
			}(),
			"abi":       10,
			"requested": sandboxed,
			"active":    sandboxed,
			"root":      root,
			"network_requested":   sandboxed,
			"network_active":      sandboxed && variant == "sandbox",
			"network_mechanism": func() string {
				if variant == "sandbox" {
					return "seccomp"
				}
				return "none"
			}(),
		}
	}
	return map[string]any{
		"protocol_version": 1,
		"server":           "fake-renderer",
		"pid":              os.Getpid(),
		"operations":       operations,
		"features":         features,
		"limits": map[string]any{
			"max_frame_bytes":            DefaultMaxFrameBytes,
			"max_request_bytes":          DefaultMaxFrameBytes,
			"max_response_bytes":         DefaultMaxFrameBytes,
			"default_idle_timeout_ms":    300000,
			"configured_idle_timeout_ms": 300000,
		},
		"binary":   map[string]any{"encoding": "raw frames", "not_base64": true},
		"painting": "serialised on one worker thread",
	}
}

func fakeOutline(mode string, viewport Viewport) map[string]any {
	runs := []map[string]any{
		{"text": "Hola", "x": 10.0, "y": 5.0, "width": 60.0, "height": 20.0, "font_size": 15.0, "font_weight": map[string]any{"available": true, "value": 400.0}, "italic": map[string]any{"available": true, "value": false}, "color": "#14202b", "href": nil, "in_viewport": true},
		{"text": "Enlace", "x": 10.0, "y": 40.0, "width": 60.0, "height": 18.0, "font_size": 15.0, "font_weight": map[string]any{"available": true, "value": 700.0}, "italic": map[string]any{"available": true, "value": true}, "color": "#1155cc", "href": "https://example.invalid/a", "in_viewport": true},
	}
	if mode == "bad_geometry" {
		runs[0]["text"] = "\x1b[31mrojo"
	}
	if mode == "bad_weight" {
		runs[0]["font_weight"] = map[string]any{"available": true, "value": 5000.0}
	}
	layoutViewport := viewport
	if mode == "viewport_mismatch" {
		layoutViewport = Viewport{Width: viewport.Width + 1, Height: viewport.Height}
	}
	fixture := "fixtures/fake.html"
	if mode == "big_response" {
		fixture = strings.Repeat("a", 100_000)
	}
	return map[string]any{
		"engine":         "blitz",
		"fixture":        fixture,
		"fixture_kind":   "html",
		"viewport":       layoutViewport,
		"scroll":         map[string]any{"requested": 0.0, "applied": 0.0},
		"document":       map[string]any{"width": layoutViewport.Width, "height": layoutViewport.Height * 3},
		"text_runs":      runs,
		"links":          fakeLinks(),
		"images":         fakeImages(),
		"network":        map[string]any{"requests": []any{}},
		"script":         map[string]any{"enabled": false, "parser_scripting": false},
		"blocked_images": map[string]any{"policy": "none", "markers": 0, "hidden": 0, "details": []any{}},
		"field_sources":  []any{},
	}
}

// fakeLinks incluye una caja de altura cero, que el motor informa de verdad para
// una imagen bloqueada sin altura declarada. Nunca debe convertirse en objetivo
// de foco.
func fakeLinks() []map[string]any {
	return []map[string]any{
		{"href": "https://example.invalid/a", "x": 10.0, "y": 40.0, "width": 60.0, "height": 18.0, "source": "derived-from-text-runs-and-images", "in_viewport": true},
		{"href": "https://example.invalid/b", "x": 0.0, "y": 0.0, "width": 40.0, "height": 0.0, "source": "derived-from-text-runs-and-images", "in_viewport": true},
	}
}

func fakeImages() []map[string]any {
	return []map[string]any{
		{"src": "cid:logo", "x": 100.0, "y": 10.0, "width": 50.0, "height": 50.0, "available": true, "bytes": 331, "media_type": "image/png", "blocked_reason": nil, "in_viewport": true},
		{"src": "https://cdn.example/hero.png", "x": 0.0, "y": 90.0, "width": 200.0, "height": 0.0, "available": false, "bytes": nil, "media_type": nil, "blocked_reason": "remote-blocked", "in_viewport": true},
	}
}

func fakeHit(params json.RawMessage) map[string]any {
	var body struct {
		X float64 `json:"x"`
		Y float64 `json:"y"`
	}
	json.Unmarshal(params, &body)
	inside := body.X >= 0 && body.Y >= 0 && body.X <= 200 && body.Y <= 100
	hit := map[string]any{"x": body.X, "y": body.Y, "in_viewport": inside, "link": nil, "image": nil, "text_run": nil}
	if inside && body.Y >= 40 && body.Y <= 58 && body.X >= 10 && body.X <= 70 {
		hit["link"] = fakeLinks()[0]
	}
	return hit
}

func fakeOK(id uint64, result any) []byte {
	payload, err := json.Marshal(map[string]any{"id": id, "ok": true, "result": result})
	if err != nil {
		return []byte(`{"id":0,"ok":false}`)
	}
	return payload
}

func fakeError(id uint64, code, message string) []byte {
	payload, err := json.Marshal(map[string]any{
		"id":    id,
		"ok":    false,
		"error": map[string]any{"code": code, "message": message, "retryable": false},
	})
	if err != nil {
		return []byte(`{"id":0,"ok":false}`)
	}
	return payload
}

// fakePNG es una cabecera PNG que el cliente puede comprobar: firma, IHDR con las
// dimensiones reales y un bloque IEND. Los píxeles no hacen falta para probar la
// validación.
func fakePNG(width, height int) []byte {
	out := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	out = append(out, 0, 0, 0, 13)
	out = append(out, "IHDR"...)
	out = append(out, byte(width>>24), byte(width>>16), byte(width>>8), byte(width))
	out = append(out, byte(height>>24), byte(height>>16), byte(height>>8), byte(height))
	out = append(out, 8, 2, 0, 0, 0)
	out = append(out, 0, 0, 0, 0)
	out = append(out, 0, 0, 0, 0)
	out = append(out, "IEND"...)
	out = append(out, 0, 0, 0, 0)
	return out
}

func fakeDigest(png []byte) string {
	digest := sha256.Sum256(png)
	return hex.EncodeToString(digest[:])
}

func appendLog(path, line string) {
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	file.WriteString(line + "\n")
}

// fakeObservation es lo que el hijo ve de su propio proceso, escrito antes de
// hablar el protocolo. Las pruebas de aislamiento leen este archivo en vez de
// mirar el proceso de pruebas, que es el que tiene el entorno completo.
type fakeObservation struct {
	Environment []string `json:"environment"`
	ReadPath    string   `json:"read_path,omitempty"`
	ReadContent string   `json:"read_content,omitempty"`
	ReadError   string   `json:"read_error,omitempty"`
}

func fakeObservationPath(logPath string) string { return logPath + ".observation" }

func writeFakeObservation(config fakeConfig) {
	if config.logPath == "" {
		return
	}
	observation := fakeObservation{Environment: os.Environ()}
	if config.path != "" {
		observation.ReadPath = config.path
		content, err := os.ReadFile(config.path)
		if err != nil {
			observation.ReadError = err.Error()
		} else {
			observation.ReadContent = string(content)
		}
	}
	encoded, err := json.Marshal(observation)
	if err != nil {
		return
	}
	os.WriteFile(fakeObservationPath(config.logPath), encoded, 0o600)
}

// fakeGreedy reserva y compromete 256 MiB a propósito: con un techo de trabajo
// bajo el sistema operativo mata al hijo antes de responder, y sin trabajo la
// reserva termina y la respuesta llega. Es la única prueba de que el techo se
// aplica, no solo de que se pidió.
func fakeGreedy(mode string) {
	if mode != "greedy" {
		return
	}
	block := make([]byte, 256<<20)
	for index := 0; index < len(block); index += 4096 {
		block[index] = byte(index)
	}
	greedyHeap = block
}

// greedyHeap mantiene viva la reserva hasta que el proceso muere.
var greedyHeap []byte
