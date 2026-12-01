package render

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

// maxEngineResponse bounds what an engine may write. Geometry for a full screen
// is small; anything larger is a defect or an attack, not a rendered message.
const maxEngineResponse = 64 * 1024

// Request is the single line sent to an engine. The engine must answer with one
// line holding a Result and then exit.
type Request struct {
	Document Document `json:"document"`
	Viewport Viewport `json:"viewport"`
}

// Client runs an engine as a short-lived subprocess and exchanges one request
// per render. A process per render costs a fork, and buys crash isolation plus a
// guaranteed memory release: a resident browser engine held hundreds of
// megabytes after writing its output.
type Client struct {
	Command string
	Args    []string
	Timeout time.Duration
	// RequestLogPath, when set, receives the last request. It exists for tests.
	RequestLogPath string
	process        *exec.Cmd
}

// Running reports whether an engine process is still alive.
func (c *Client) Running() bool {
	return c.process != nil && c.process.Process != nil && c.process.ProcessState == nil
}

// Close ends any engine process left behind.
func (c *Client) Close() error {
	if !c.Running() {
		c.process = nil
		return nil
	}
	err := c.process.Process.Kill()
	c.process.Wait()
	c.process = nil
	return err
}

// Render sends one request and validates the answer against the viewport.
func (c *Client) Render(ctx context.Context, document Document, viewport Viewport) (Result, error) {
	if c.Command == "" {
		return Result{}, errors.New("render: no engine command configured")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	request, err := json.Marshal(Request{Document: document, Viewport: viewport})
	if err != nil {
		return Result{}, fmt.Errorf("render: encode request: %w", err)
	}
	if c.RequestLogPath != "" {
		if err := writeRequest(c.RequestLogPath, request); err != nil {
			return Result{}, err
		}
	}
	cmd := exec.CommandContext(ctx, c.Command, c.Args...)
	isolate(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, fmt.Errorf("render: engine stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("render: engine stdout: %w", err)
	}
	c.process = cmd
	defer func() {
		// Un motor que sigue escribiendo mientras ya no leemos quedaría bloqueado
		// en su tubería: terminar el árbol antes de esperar evita el bloqueo.
		terminate(cmd)
		cmd.Wait()
		c.process = nil
	}()
	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("render: start engine: %w", err)
	}
	go func() {
		stdin.Write(append(request, '\n'))
		stdin.Close()
	}()
	reader := bufio.NewReader(io.LimitReader(stdout, maxEngineResponse+1))
	type answer struct {
		line []byte
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		line, readErr := reader.ReadBytes('\n')
		answers <- answer{line, readErr}
	}()
	var line []byte
	var readErr error
	select {
	case <-ctx.Done():
		terminate(cmd)
		return Result{}, ctx.Err()
	case received := <-answers:
		line, readErr = received.line, received.err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Result{}, ctxErr
	}
	if len(line) > maxEngineResponse {
		return Result{}, errors.New("render: engine answer too large")
	}
	if readErr != nil && len(line) == 0 {
		return Result{}, fmt.Errorf("render: engine wrote no answer: %w", readErr)
	}
	var result Result
	if err := json.Unmarshal(line, &result); err != nil {
		return Result{}, fmt.Errorf("render: engine answer is not a result: %w", err)
	}
	if err := result.Validate(viewport); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (c *Client) lastRequest() (Request, error) {
	var request Request
	raw, err := readFile(c.RequestLogPath)
	if err != nil {
		return request, err
	}
	err = json.Unmarshal(raw, &request)
	return request, err
}

func writeRequest(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("render: log request: %w", err)
	}
	return nil
}

func readFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}
