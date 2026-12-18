// Package mcp 實作最小可用的 Model Context Protocol（MCP）stdio server：
// 換行分隔的 JSON-RPC 2.0，stdout 僅輸出協定訊息，日誌一律走 stderr。
// 支援 initialize / notifications/initialized / ping / tools/list / tools/call。
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// ProtocolVersion 是本 server 回報的最新 legacy 協定版本。
// 版本協商只在 echoVersions 內原值回覆（2025-06-18、2025-11-25），其餘一律回
// ProtocolVersion：2024-11-05 沒有 Streamable HTTP 傳輸；2025-03-26 允許 JSON-RPC
// batch，與本 server「batch 一律拒絕」的 stateless 政策衝突（design-spec §6）。
// modern（2026-07-28+）協定不在支援範圍，server/discover 會回 -32601，
// 官方 client 會自動 fallback 至 legacy。
const ProtocolVersion = "2025-11-25"

var echoVersions = map[string]bool{
	"2025-06-18": true,
	"2025-11-25": true,
}

// Tool 是一個可被呼叫的 MCP 工具。
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	// AdminOnly 標記僅管理員可見/可呼叫（serve 模式以 FilterVisible 過濾）。
	AdminOnly bool
	// ServerDisabled 標記伺服器環境不提供（如圖卡渲染），tools/list 不出現、
	// 直接呼叫回 -32602 Unknown tool。
	ServerDisabled bool
	// V1Disabled 標記本版暫不開放的工具，語義同 ServerDisabled。
	// 保留備用：健檢三工具已於 v1 開放（2026-12-11 使用者確認推翻 Q19），目前無工具使用。
	V1Disabled bool
	// ReadOnly 標記工具只讀、不改變任何狀態；tools/list 會帶
	// annotations.readOnlyHint=true。chat.tos-ai.app 的 go-agent guest
	// allow-list 只接受帶此標記的上游工具（未標視為寫入、fail closed）。
	ReadOnly bool
	// Timeout 是單次呼叫的執行上限（0＝不另設限，由 HTTP 層整體逾時涵蓋）。
	Timeout time.Duration
	// Handler 回傳可序列化為 JSON 的值；錯誤會以 isError=true 的 content 回報。
	// 長時間的工具有 Handler 時仍可執行，但無法被取消；需要取消請改用 ContextHandler。
	Handler func(args map[string]any) (any, error)
	// ContextHandler 設定時優先於 Handler。ctx 會在 client 送出
	// notifications/cancelled 或連線結束時被取消，長時工作應據此中止。
	ContextHandler func(ctx context.Context, args map[string]any) (any, error)
}

// FilterVisible 依請求者角色過濾工具：ServerDisabled/V1Disabled 一律隱藏；
// AdminOnly 僅對 admin 顯示。serve 模式在每個請求以 per-request API 組裝工具集後呼叫。
func FilterVisible(tools []Tool, admin bool) []Tool {
	out := make([]Tool, 0, len(tools))
	for _, t := range tools {
		if t.ServerDisabled || t.V1Disabled {
			continue
		}
		if t.AdminOnly && !admin {
			continue
		}
		out = append(out, t)
	}
	return out
}

// MaxToolImageBytes 是單張隨工具結果回傳圖片的上限（5 MiB）。
// 超過上限的圖片會被略過，避免把過大的 payload 塞進單一 JSON-RPC 回應。
const MaxToolImageBytes = 5 << 20

// ImageContent 是一張隨工具結果回傳的 MCP image content。
// Data 由 server 以 base64 編碼後放進 content 的 data 欄位。
type ImageContent struct {
	MIMEType string
	Data     []byte
}

// MediaResult 是「資料＋圖片」的複合工具結果：Result 依一般規則序列化為
// text content，Images 逐一轉成 MCP image content 接在其後。
// Handler 回傳 MediaResult（或 *MediaResult）即觸發此行為；其他回傳值不變。
type MediaResult struct {
	Result any
	Images []ImageContent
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
		if echoVersions[params.ProtocolVersion] {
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
			if t.ReadOnly {
				entry["annotations"] = map[string]any{"readOnlyHint": true}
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
			callCtx := ctx
			if t.Timeout > 0 {
				var cancel context.CancelFunc
				callCtx, cancel = context.WithTimeout(ctx, t.Timeout)
				defer cancel()
			}
			var out any
			var herr error
			switch {
			case t.ContextHandler != nil:
				out, herr = t.ContextHandler(callCtx, params.Arguments)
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
			// MediaResult 拆成「結果本體＋圖片」；圖片轉成 MCP image content
			// （base64），client 可據此直接顯示圖卡。
			var images []ImageContent
			switch mr := out.(type) {
			case MediaResult:
				images, out = mr.Images, mr.Result
			case *MediaResult:
				if mr != nil {
					images, out = mr.Images, mr.Result
				}
			}
			text, _, _, merr := MarshalToolResult(out, MaxToolTextBytes)
			if merr != nil {
				return reply(map[string]any{
					"content": []map[string]any{{"type": "text", "text": "結果序列化失敗：" + merr.Error()}},
					"isError": true,
				})
			}
			content := make([]map[string]any, 0, 1+len(images))
			content = append(content, map[string]any{"type": "text", "text": text})
			for _, img := range images {
				if img.MIMEType == "" || len(img.Data) == 0 || len(img.Data) > MaxToolImageBytes {
					continue
				}
				content = append(content, map[string]any{
					"type":     "image",
					"data":     base64.StdEncoding.EncodeToString(img.Data),
					"mimeType": img.MIMEType,
				})
			}
			return reply(map[string]any{
				"content": content,
				"isError": false,
			})
		}
		return replyErr(-32602, fmt.Sprintf("Unknown tool: %s", params.Name))

	default:
		return replyErr(-32601, "不支援的方法："+req.Method)
	}
}

// HandleMessage 處理單一 JSON-RPC 訊息（HTTP stateless 模式使用；不涉及連線狀態）。
// 回傳已序列化的回應；replied=false 表示通知或無回應，HTTP 層應回 202、無 body。
// batch（JSON 陣列）與無法解析的輸入會得到 -32600／-32700 錯誤回應。
func (s *Server) HandleMessage(ctx context.Context, raw []byte) (out []byte, replied bool, err error) {
	// stateless（HTTP）路徑沒有 stdio 的 per-call goroutine 保護，panic 會直接
	// 穿透到 handler；在此兜底回 -32603，避免整個請求連線被帶走。
	defer func() {
		if r := recover(); r != nil {
			s.logf("HandleMessage panic：%v", r)
			out, replied, err = marshalHTTPResponse(map[string]any{
				"jsonrpc": "2.0",
				"id":      nil,
				"error":   map[string]any{"code": -32603, "message": fmt.Sprintf("內部錯誤：%v", r)},
			})
		}
	}()
	if !json.Valid(raw) {
		return marshalHTTPResponse(map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32700, "message": "Parse error"},
		})
	}
	var req request
	if jerr := json.Unmarshal(raw, &req); jerr != nil {
		return marshalHTTPResponse(map[string]any{
			"jsonrpc": "2.0",
			"id":      nil,
			"error":   map[string]any{"code": -32600, "message": "Invalid Request: batch 未支援"},
		})
	}
	resp := s.handle(ctx, &req)
	if resp == nil {
		return nil, false, nil
	}
	out, _, err = marshalHTTPResponse(resp)
	return out, true, err
}

// marshalHTTPResponse 序列化 JSON-RPC 回應（不轉義 HTML，與 stdio 模式一致）。
func marshalHTTPResponse(v any) ([]byte, bool, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, false, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true, nil
}
