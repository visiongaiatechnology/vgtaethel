// STATUS: DIAMANT VGT SUPREME
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go-aethel/security"
)

const (
	maxMCPFrameBytes  = 4 * 1024 * 1024
	maxMCPOutputBytes = 64 * 1024
	mcpCallTimeout    = 30 * time.Second
)

// ToolDescriptor mirrors an MCP tools/list entry.
type ToolDescriptor struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	InputSchema map[string]interface{} `json:"inputSchema,omitempty"`
}

type rpcRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      *int64      `json:"id,omitempty"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Client manages a single stdio JSON-RPC 2.0 MCP server process.
type Client struct {
	cfg     ServerConfig
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex

	pendingMu sync.Mutex
	pending   map[int64]chan rpcResponse
	nextID    atomic.Int64

	doneCh chan struct{}
	closed atomic.Bool
}

// StartClient launches an operator-configured MCP binary over stdio and performs initialize.
func StartClient(ctx context.Context, cfg ServerConfig) (*Client, error) {
	clean, err := ValidateServerConfig(cfg)
	if err != nil {
		return nil, err
	}
	exe, err := ResolveExecutable(clean.Command)
	if err != nil {
		return nil, err
	}

	cmd := exec.Command(exe, clean.Args...)
	if clean.WorkDir != "" {
		cmd.Dir = clean.WorkDir
	}
	if len(clean.Env) > 0 {
		env := append([]string(nil), os.Environ()...)
		for k, v := range clean.Env {
			if strings.TrimSpace(k) != "" && !strings.ContainsRune(k, '=') {
				env = append(env, k+"="+v)
			}
		}
		cmd.Env = env
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start MCP server %q: %w", clean.ID, err)
	}

	client := &Client{
		cfg:     clean,
		cmd:     cmd,
		stdin:   stdin,
		pending: make(map[int64]chan rpcResponse),
		doneCh:  make(chan struct{}),
	}
	go security.ProtectBackgroundWorker("mcp.client.read_loop", func() {
		client.readLoop(stdout)
	})

	initCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = client.call(initCtx, "initialize", map[string]interface{}{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]interface{}{},
		"clientInfo": map[string]string{
			"name":    "VGT-Aethel",
			"version": "5.0.0-beta.1",
		},
	})
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("MCP initialize failed for %q: %w", clean.ID, err)
	}
	_ = client.notify("notifications/initialized", map[string]interface{}{})
	return client, nil
}

func (c *Client) readLoop(stdout io.Reader) {
	defer close(c.doneCh)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), maxMCPFrameBytes)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg rpcResponse
		if err := json.Unmarshal([]byte(line), &msg); err != nil || msg.ID == nil {
			continue
		}
		c.pendingMu.Lock()
		ch, ok := c.pending[*msg.ID]
		if ok {
			delete(c.pending, *msg.ID)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- msg
			close(ch)
		}
	}
	c.failAllPending()
}

func (c *Client) failAllPending() {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	for id, ch := range c.pending {
		delete(c.pending, id)
		close(ch)
	}
}

func (c *Client) notify(method string, params interface{}) error {
	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", Method: method, Params: params})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed.Load() {
		return errors.New("MCP client closed")
	}
	_, err = c.stdin.Write(append(payload, '\n'))
	return err
}

func (c *Client) call(ctx context.Context, method string, params interface{}) (json.RawMessage, error) {
	if c.closed.Load() {
		return nil, errors.New("MCP client closed")
	}
	id := c.nextID.Add(1)
	ch := make(chan rpcResponse, 1)

	c.pendingMu.Lock()
	c.pending[id] = ch
	c.pendingMu.Unlock()

	payload, err := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: &id, Method: method, Params: params})
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, err
	}

	c.writeMu.Lock()
	if c.closed.Load() {
		c.writeMu.Unlock()
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, errors.New("MCP client closed")
	}
	_, writeErr := c.stdin.Write(append(payload, '\n'))
	c.writeMu.Unlock()
	if writeErr != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, writeErr
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return nil, errors.New("MCP server closed stream before replying")
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("MCP error (%d): %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		c.pendingMu.Unlock()
		return nil, ctx.Err()
	}
}

// ListTools queries tools/list from the active MCP server.
func (c *Client) ListTools(ctx context.Context) ([]ToolDescriptor, error) {
	raw, err := c.call(ctx, "tools/list", map[string]interface{}{})
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []ToolDescriptor `json:"tools"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, err
	}
	return res.Tools, nil
}

// CallTool executes tools/call with bounded timeout & bounded output size.
func (c *Client) CallTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, mcpCallTimeout)
		defer cancel()
	}
	parsedArgs := map[string]interface{}{}
	if len(args) > 0 {
		_ = json.Unmarshal(args, &parsedArgs)
	}
	raw, err := c.call(ctx, "tools/call", map[string]interface{}{
		"name":      name,
		"arguments": parsedArgs,
	})
	if err != nil {
		return "", err
	}
	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return string(raw), nil
	}
	var parts []string
	for _, block := range result.Content {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	joined := strings.Join(parts, "\n")
	if len(joined) > maxMCPOutputBytes {
		joined = joined[:maxMCPOutputBytes] + "\n...[MCP output truncated at 64 KiB]"
	}
	if result.IsError {
		if joined == "" {
			joined = "MCP tool returned error status"
		}
		return "", errors.New(joined)
	}
	return joined, nil
}

// Close shuts down the stdio pipe and stops the managed MCP child process.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.stdin.Close()
	waitCh := make(chan error, 1)
	go security.ProtectBackgroundTask("mcp.client.wait", func() {
		waitCh <- c.cmd.Wait()
	})
	select {
	case <-waitCh:
	case <-time.After(800 * time.Millisecond):
		if c.cmd.Process != nil {
			_ = c.cmd.Process.Kill()
		}
		<-waitCh
	}
	c.failAllPending()
	return nil
}
