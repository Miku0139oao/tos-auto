// Package mcp 實作最小可用的 Model Context Protocol（MCP）stdio server：
// 換行分隔的 JSON-RPC 2.0，stdout 僅輸出協定訊息，日誌一律走 stderr。
// 支援 initialize / notifications/initialized / ping / tools/list / tools/call。
package mcp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// ProtocolVersion 是本 server 回報的最新 legacy 協定版本。
// 若 client 要求的版本在 supportedVersions 內，會回覆 client 的版本（依規格）；
// 否則回報此版本。modern（2026-07-28+）協定不在支援範圍，server/discover 會回 -32601，
// 官方 client 會自動 fallback 至 legacy。
const ProtocolVersion = "2025-11-25"

var supportedVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
	"2025-11-25": true,
}

// Tool 是一個可被呼叫的 MCP 工具。
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	// Handler 回傳可序列化為 JSON 的值；錯誤會以 isError=true 的 content 回報。
	Handler func(args map[string]any) (any, error)
}

// Server 是 MCP stdio server。
type Server struct {
	Name         string
	Version      string
	Instructions string
	Tools        []Tool
	Logf         func(format string, args ...any) // stderr 日誌（nil 表示靜默）
}

func (s *Server) logf(format string, args ...any) {
	if s.Logf != nil {
		s.Logf(format, args...)
	}
}

// request 是 JSON-RPC 2.0 請求/通知。
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Serve 在 r 上讀取請求、於 w 寫出回應，直到 EOF。
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	reader := bufio.NewReaderSize(r, 1<<20)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	s.logf("MCP server %s %s 已啟動（stdio）", s.Name, s.Version)
	for {
		line, err := reader.ReadString('\n')
		if len(strings.TrimSpace(line)) > 0 {
			raw := []byte(line)
			var req request
			switch jerr := json.Unmarshal(raw, &req); {
			case !json.Valid(raw):
				// 無法解析的 JSON → -32700（id 一律回 null）。
				s.logf("無法解析的訊息：%v", jerr)
				if err := enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      nil,
					"error":   map[string]any{"code": -32700, "message": "Parse error"},
				}); err != nil {
					return err
				}
			case jerr != nil:
				// 合法 JSON 但不是物件（例如 batch 陣列）→ -32600。
				if err := enc.Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      nil,
					"error":   map[string]any{"code": -32600, "message": "Invalid Request: batch 未支援"},
				}); err != nil {
					return err
				}
			default:
				resp := s.handle(&req)
				if resp != nil {
					if err := enc.Encode(resp); err != nil {
						return err
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// handle 處理單一請求；回傳 nil 表示無需回應（通知）。
func (s *Server) handle(req *request) *response {
	if req.JSONRPC != "2.0" || strings.TrimSpace(req.Method) == "" {
		id := req.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		return &response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32600, Message: "Invalid Request"}}
	}
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"
	reply := func(result any) *response {
		if isNotification {
			return nil
		}
		return &response{JSONRPC: "2.0", ID: req.ID, Result: result}
	}
	replyErr := func(code int, msg string) *response {
		if isNotification {
			return nil
		}
		return &response{JSONRPC: "2.0", ID: req.ID, Error: &rpcError{Code: code, Message: msg}}
	}

	s.logf("← %s", req.Method)
	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := ProtocolVersion
		if supportedVersions[params.ProtocolVersion] {
			version = params.ProtocolVersion
		}
		result := map[string]any{
			"protocolVersion": version,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    s.Name,
				"version": s.Version,
			},
		}
		if s.Instructions != "" {
			result["instructions"] = s.Instructions
		}
		return reply(result)

	case "notifications/initialized", "notifications/cancelled":
		return nil // 通知無需回應

	case "ping":
		return reply(map[string]any{})

	case "tools/list":
		tools := make([]map[string]any, 0, len(s.Tools))
		for _, t := range s.Tools {
			entry := map[string]any{
				"name":        t.Name,
				"description": t.Description,
				"inputSchema": t.InputSchema,
			}
			tools = append(tools, entry)
		}
		return reply(map[string]any{"tools": tools})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return replyErr(-32602, "無效的參數："+err.Error())
		}
		for _, t := range s.Tools {
			if t.Name != params.Name {
				continue
			}
			out, herr := t.Handler(params.Arguments)
			if herr != nil {
				return reply(map[string]any{
					"content": []map[string]any{{"type": "text", "text": "錯誤：" + herr.Error()}},
					"isError": true,
				})
			}
			text, merr := json.Marshal(out)
			if merr != nil {
				return reply(map[string]any{
					"content": []map[string]any{{"type": "text", "text": "結果序列化失敗：" + merr.Error()}},
					"isError": true,
				})
			}
			return reply(map[string]any{
				"content": []map[string]any{{"type": "text", "text": string(text)}},
				"isError": false,
			})
		}
		return replyErr(-32602, fmt.Sprintf("未知工具：%s", params.Name))

	default:
		return replyErr(-32601, "不支援的方法："+req.Method)
	}
}
