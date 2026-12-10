// Package mcp 實作最小可用的 Model Context Protocol（MCP）stdio server：
// 換行分隔的 JSON-RPC 2.0，stdout 僅輸出協定訊息，日誌一律走 stderr。
// 支援 initialize / notifications/initialized / ping / tools/list / tools/call。
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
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
	// 長時間的工具有 Handler 時仍可執行，但無法被取消；需要取消請改用 ContextHandler。
	Handler func(args map[string]any) (any, error)
	// ContextHandler 設定時優先於 Handler。ctx 會在 client 送出
	// notifications/cancelled 或連線結束時被取消，長時工作應據此中止。
	ContextHandler func(ctx context.Context, args map[string]any) (any, error)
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

// inflightCall 是一次進行中的 tools/call；以指標身分識別，
// 避免相同 id 重送時，舊呼叫的收尾誤刪新呼叫的取消函式。
type inflightCall struct {
	cancel context.CancelFunc
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Serve 在 r 上讀取請求、於 w 寫出回應，直到 EOF。
// 帶 id 的 tools/call 會以獨立 goroutine 並行執行，因此長時間的呼叫不會阻塞
// ping、tools/list 或其他呼叫；client 可用 notifications/cancelled 取消進行中的
// 呼叫（支援 ContextHandler 的工具會收到 ctx 取消），連線結束時也會全部取消。
func (s *Server) Serve(r io.Reader, w io.Writer) error {
	reader := bufio.NewReaderSize(r, 1<<20)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	var wmu sync.Mutex
	write := func(v any) error {
		wmu.Lock()
		defer wmu.Unlock()
		return enc.Encode(v)
	}

	var (
		cmu      sync.Mutex
		inflight = map[string]*inflightCall{} // key：原始 request id（JSON 字面值）
		wg       sync.WaitGroup
	)
	cancelAll := func() {
		cmu.Lock()
		calls := make([]*inflightCall, 0, len(inflight))
		for _, c := range inflight {
			calls = append(calls, c)
		}
		cmu.Unlock()
		for _, c := range calls {
			c.cancel()
		}
	}
	// 結束時取消所有進行中的呼叫並等它們收尾，避免 goroutine 洩漏。
	defer func() {
		cancelAll()
		wg.Wait()
	}()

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
				if werr := write(map[string]any{
					"jsonrpc": "2.0",
					"id":      nil,
					"error":   map[string]any{"code": -32700, "message": "Parse error"},
				}); werr != nil {
					return werr
				}
			case jerr != nil:
				// 合法 JSON 但不是物件（例如 batch 陣列）→ -32600。
				if werr := write(map[string]any{
					"jsonrpc": "2.0",
					"id":      nil,
					"error":   map[string]any{"code": -32600, "message": "Invalid Request: batch 未支援"},
				}); werr != nil {
					return werr
				}
			default:
				switch {
				case req.Method == "notifications/cancelled":
					// client 取消進行中的 tools/call；找不到（已完成）就忽略。
					var p struct {
						RequestID json.RawMessage `json:"requestId"`
					}
					_ = json.Unmarshal(req.Params, &p)
					key := string(p.RequestID)
					cmu.Lock()
					entry, ok := inflight[key]
					cmu.Unlock()
					if ok {
						s.logf("取消請求 %s", key)
						entry.cancel()
					}
				case req.Method == "tools/call" && len(req.ID) > 0 && string(req.ID) != "null":
					key := string(req.ID)
					ctx, cancel := context.WithCancel(context.Background())
					entry := &inflightCall{cancel: cancel}
					cmu.Lock()
					if old, ok := inflight[key]; ok {
						old.cancel() // 相同 id 重送：取消前一個
					}
					inflight[key] = entry
					cmu.Unlock()
					wg.Add(1)
					go func(req request, key string, ctx context.Context, entry *inflightCall) {
						defer wg.Done()
						defer func() {
							cmu.Lock()
							if inflight[key] == entry { // 被同 id 新呼叫取代時不要誤刪
								delete(inflight, key)
							}
							cmu.Unlock()
							entry.cancel()
						}()
						var resp *response
						func() {
							defer func() {
								if r := recover(); r != nil {
									s.logf("工具處理函式 panic：%v", r)
									resp = &response{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{
										"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("工具內部錯誤：%v", r)}},
										"isError": true,
									}}
								}
							}()
							resp = s.handle(ctx, &req)
						}()
						if resp != nil {
							if werr := write(resp); werr != nil {
								s.logf("寫出回應失敗：%v", werr)
							}
						}
					}(req, key, ctx, entry)
				default:
					if resp := s.handle(context.Background(), &req); resp != nil {
						if werr := write(resp); werr != nil {
							return werr
						}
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
func (s *Server) handle(ctx context.Context, req *request) *response {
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
			var out any
			var herr error
			switch {
			case t.ContextHandler != nil:
				out, herr = t.ContextHandler(ctx, params.Arguments)
			case t.Handler != nil:
				out, herr = t.Handler(params.Arguments)
			default:
				herr = fmt.Errorf("工具 %s 未實作處理函式", t.Name)
			}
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
