package parser

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	"training-analysis/internal/model"
)

type Client struct {
	command string
	mu      sync.Mutex
	seq     atomic.Uint64
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	scanner *bufio.Scanner
}

type protocolMessage struct {
	Type             string              `json:"type"`
	Version          string              `json:"version,omitempty"`
	ID               string              `json:"id,omitempty"`
	Rules            int                 `json:"rules,omitempty"`
	SessionScope     string              `json:"sessionScope,omitempty"`
	MultilineEnabled bool                `json:"multilineEnabled,omitempty"`
	ParserState      model.ParserState   `json:"parserState,omitempty"`
	Records          []model.LogRecord   `json:"records,omitempty"`
	Observations     []model.Observation `json:"observations,omitempty"`
	NextState        model.ParserState   `json:"nextState,omitempty"`
	Error            string              `json:"error,omitempty"`
}

type scanResult struct {
	data []byte
	err  error
}

func New(command string) *Client { return &Client{command: command} }

func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.startLocked(ctx)
}

func (c *Client) startLocked(ctx context.Context) error {
	if c.cmd != nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	parts := strings.Fields(c.command)
	if len(parts) == 0 {
		return fmt.Errorf("empty parser command")
	}
	cmd := exec.Command(parts[0], parts[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start parser: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	if !scanner.Scan() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("parser did not send ready: %v", scanner.Err())
	}
	var ready protocolMessage
	if err := json.Unmarshal(scanner.Bytes(), &ready); err != nil || ready.Type != "ready" || ready.Version != model.ProtocolVersion || ready.Rules != 8 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return fmt.Errorf("invalid parser handshake: %q", scanner.Text())
	}
	c.cmd, c.stdin, c.scanner = cmd, stdin, scanner
	go func() {
		s := bufio.NewScanner(stderr)
		for s.Scan() {
			log.Printf("python-parser: %s", s.Text())
		}
	}()
	return nil
}

func (c *Client) Analyze(ctx context.Context, sessionScope string, state model.ParserState, records []model.LogRecord) (model.ParserResult, error) {
	return c.AnalyzeWithMode(ctx, sessionScope, state, records, true)
}

func (c *Client) AnalyzeWithMode(ctx context.Context, sessionScope string, state model.ParserState, records []model.LogRecord, multilineEnabled bool) (model.ParserResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if sessionScope == "" {
		return model.ParserResult{}, fmt.Errorf("empty parser session scope")
	}
	if c.cmd == nil {
		if err := c.startLocked(ctx); err != nil {
			return model.ParserResult{}, err
		}
	}
	id := fmt.Sprintf("%d", c.seq.Add(1))
	request, err := json.Marshal(protocolMessage{Type: "batch", ID: id, SessionScope: sessionScope, MultilineEnabled: multilineEnabled, ParserState: state, Records: records})
	if err != nil {
		return model.ParserResult{}, err
	}
	if _, err := c.stdin.Write(append(request, '\n')); err != nil {
		c.killLocked()
		return model.ParserResult{}, fmt.Errorf("write parser batch: %w", err)
	}
	result := make(chan scanResult, 1)
	go func() {
		if !c.scanner.Scan() {
			result <- scanResult{err: c.scanner.Err()}
			return
		}
		result <- scanResult{data: append([]byte(nil), c.scanner.Bytes()...)}
	}()
	var scanned scanResult
	select {
	case <-ctx.Done():
		c.killLocked()
		return model.ParserResult{}, fmt.Errorf("parser request canceled: %w", ctx.Err())
	case scanned = <-result:
	}
	if scanned.err != nil || len(scanned.data) == 0 {
		c.killLocked()
		return model.ParserResult{}, fmt.Errorf("read parser result: %v", scanned.err)
	}
	var response protocolMessage
	if err := json.Unmarshal(scanned.data, &response); err != nil {
		c.killLocked()
		return model.ParserResult{}, fmt.Errorf("decode parser response: %w", err)
	}
	if response.ID != id {
		c.killLocked()
		return model.ParserResult{}, fmt.Errorf("parser response id %q, want %q", response.ID, id)
	}
	if response.Type == "error" {
		return model.ParserResult{}, fmt.Errorf("parser rejected batch: %s", response.Error)
	}
	if response.Type != "result" {
		return model.ParserResult{}, fmt.Errorf("unexpected parser response type %q", response.Type)
	}
	if response.NextState == nil {
		response.NextState = model.ParserState{}
	}
	return model.ParserResult{Observations: response.Observations, NextState: response.NextState}, nil
}

func (c *Client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	var err error
	if c.cmd != nil {
		err = c.cmd.Wait()
	}
	c.clearLocked()
	return err
}

func (c *Client) killLocked() {
	if c.stdin != nil {
		_ = c.stdin.Close()
	}
	if c.cmd != nil {
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		_ = c.cmd.Wait()
	}
	c.clearLocked()
}

func (c *Client) clearLocked() { c.cmd, c.stdin, c.scanner = nil, nil, nil }
