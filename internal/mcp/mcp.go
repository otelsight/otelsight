// Package mcp is a Model Context Protocol server over stdio: newline-delimited
// JSON-RPC 2.0 on a reader and a writer. It serves tools only, which is all
// otelsight offers agents: the CLI's commands, run in process.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sync"
)

// ProtocolVersion is the MCP revision this server implements; a client asking
// for another gets this one back, as the protocol prescribes.
const ProtocolVersion = "2025-06-18"

// Tool is one callable tool: its name, what it does, the JSON schema of its
// arguments, and the function that runs it.
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Call        func(ctx context.Context, args map[string]any) Result
}

// Result is a tool's text output. IsError marks a call that could not do its
// job (bad arguments, a config that does not load), not a check that failed.
type Result struct {
	Text    string
	IsError bool
}

// Server answers MCP requests with its tools.
type Server struct {
	Name, Version string
	Tools         []Tool
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// JSON-RPC error codes.
const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
)

// Serve reads requests from r until it ends and writes the responses to w,
// one JSON object per line. Notifications (no id) get no response.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	var mu sync.Mutex
	enc := json.NewEncoder(w)
	send := func(resp response) error {
		mu.Lock()
		defer mu.Unlock()
		return enc.Encode(resp)
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			if sendErr := send(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{parseError, "parse error: " + err.Error()}}); sendErr != nil {
				return sendErr
			}
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification, such as notifications/initialized
		}
		result, rerr := s.handle(ctx, req)
		if err := send(response{JSONRPC: "2.0", ID: req.ID, Result: result, Error: rerr}); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) handle(ctx context.Context, req request) (any, *rpcError) {
	if req.JSONRPC != "2.0" {
		return nil, &rpcError{invalidRequest, `jsonrpc must be "2.0"`}
	}
	switch req.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools := make([]map[string]any, 0, len(s.Tools))
		for _, t := range s.Tools {
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema})
		}
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{invalidParams, "params: " + err.Error()}
		}
		for _, t := range s.Tools {
			if t.Name == p.Name {
				res := t.Call(ctx, p.Arguments)
				return map[string]any{
					"content": []map[string]any{{"type": "text", "text": res.Text}},
					"isError": res.IsError,
				}, nil
			}
		}
		return nil, &rpcError{invalidParams, fmt.Sprintf("unknown tool %q", p.Name)}
	}
	return nil, &rpcError{methodNotFound, fmt.Sprintf("method %q not found", req.Method)}
}
