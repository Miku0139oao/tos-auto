package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// runRequests 以換行分隔的 JSON 請求餵給 server，回傳每行回應（解析後）。
func runRequests(t *testing.T, srv *Server, requests []string) []map[string]any {
	t.Helper()
	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer
	if err := srv.Serve(in, &out); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("回應不是合法 JSON：%q（%v）", line, err)
		}
		responses = append(responses, m)
	}
	return responses
}

func testServer() *Server {
	return &Server{
		Name: "test-server", Version: "9.9.9",
		Tools: []Tool{
			{
				Name:        "echo",
				Description: "回聲工具",
				InputSchema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"text": map[string]any{"type": "string"}},
					"required":   []string{"text"},
				},
				Handler: func(args map[string]any) (any, error) {
					if args["fail"].(bool) {
						return nil, errors.New("刻意失敗")
					}
					return map[string]any{"echo": args["text"]}, nil
				},
			},
		},
	}
}

// Tool.ReadOnly 必須以 annotations.readOnlyHint 出現在 tools/list；未標記的工具
// 不得帶此鍵。chat.tos-ai.app 的 go-agent guest allow-list 只放行帶 readOnlyHint
// 的上游工具（未標視為寫入、fail closed），因此這個序列化是跨服務契約。
func TestToolsListReadOnlyAnnotations(t *testing.T) {
	srv := &Server{Name: "t", Version: "0", Tools: []Tool{
		{Name: "read", Description: "r", InputSchema: map[string]any{"type": "object"}, ReadOnly: true},
		{Name: "write", Description: "w", InputSchema: map[string]any{"type": "object"}},
	}}
	resps := runRequests(t, srv, []string{`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`})
	tools := resps[0]["result"].(map[string]any)["tools"].([]any)
	read := tools[0].(map[string]any)
	ann, ok := read["annotations"].(map[string]any)
	if !ok || ann["readOnlyHint"] != true {
		t.Fatalf("read 工具 annotations = %v，應有 readOnlyHint=true", read["annotations"])
	}
	write := tools[1].(map[string]any)
	if _, ok := write["annotations"]; ok {
		t.Fatalf("write 工具不應帶 annotations：%v", write["annotations"])
	}
}

func TestInitializeAndList(t *testing.T) {
	srv := testServer()
	srv.Instructions = "測試系統提示"
	resps := runRequests(t, srv, []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	})
	if len(resps) != 2 { // notification 不回應
		t.Fatalf("回應數 = %d，期望 2", len(resps))
	}
	init := resps[0]
	if init["jsonrpc"] != "2.0" || init["id"].(float64) != 1 {
		t.Errorf("initialize 回應格式錯誤：%v", init)
	}
	result := init["result"].(map[string]any)
	// client 版本在 echo 集合內時應回覆相同版本
	if result["protocolVersion"] != "2025-06-18" {
		t.Errorf("protocolVersion = %v，期望回覆 client 版本", result["protocolVersion"])
	}
	if info := result["serverInfo"].(map[string]any); info["name"] != "test-server" {
		t.Errorf("serverInfo = %v", info)
	}
	// Instructions 非空時必須原樣帶給 client（LLM 的系統提示補充）。
	if result["instructions"] != "測試系統提示" {
		t.Errorf("initialize instructions = %v，期望原樣轉發", result["instructions"])
	}
	tools := resps[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "echo" {
		t.Errorf("tools/list = %v", tools)
	}
	schema := tools[0].(map[string]any)["inputSchema"].(map[string]any)
	if schema["type"] != "object" {
		t.Errorf("inputSchema 型別錯誤：%v", schema)
	}

	// Instructions 為空時不應出現該鍵（handle 以 if s.Instructions != "" 控制）。
	empty := runRequests(t, testServer(), []string{
		`{"jsonrpc":"2.0","id":9,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
	})
	if _, ok := empty[0]["result"].(map[string]any)["instructions"]; ok {
		t.Error("未設定 Instructions 時不應出現 instructions 鍵")
	}
}

// responsesByID 以回應的 id 建立索引；並行呼叫的回應順序不保證。
func responsesByID(t *testing.T, resps []map[string]any) map[int]map[string]any {
	t.Helper()
	byID := make(map[int]map[string]any, len(resps))
	for _, m := range resps {
		if id, ok := m["id"].(float64); ok {
			byID[int(id)] = m
		}
	}
	return byID
}

func TestToolsCall(t *testing.T) {
	resps := responsesByID(t, runRequests(t, testServer(), []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo","arguments":{"text":"你好","fail":false}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"text":"x","fail":true}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"nope","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"unknown/method"}`,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`,
	}))
	if len(resps) != 5 {
		t.Fatalf("回應數 = %d，期望 5", len(resps))
	}
	// 成功呼叫
	content := resps[1]["result"].(map[string]any)["content"].([]any)
	text := content[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "你好") {
		t.Errorf("成功呼叫內容 = %q", text)
	}
	if resps[1]["result"].(map[string]any)["isError"].(bool) {
		t.Error("成功呼叫不應標記 isError")
	}
	// 工具執行錯誤 → isError=true
	if !resps[2]["result"].(map[string]any)["isError"].(bool) {
		t.Error("失敗呼叫應標記 isError")
	}
	// 未知工具 → JSON-RPC error -32602
	if errObj, ok := resps[3]["error"].(map[string]any); !ok || errObj["code"].(float64) != -32602 {
		t.Errorf("未知工具錯誤 = %v", resps[3]["error"])
	}
	// 未知方法 → -32601
	if errObj, ok := resps[4]["error"].(map[string]any); !ok || errObj["code"].(float64) != -32601 {
		t.Errorf("未知方法錯誤 = %v", resps[4]["error"])
	}
	// ping
	if _, ok := resps[5]["result"]; !ok {
		t.Errorf("ping 應有 result：%v", resps[5])
	}
}

// 工具處理函式 panic 不應帶垮 server：回 isError，後續請求照常。
func TestToolsCallPanicRecovered(t *testing.T) {
	srv := &Server{
		Name: "test", Version: "1",
		Tools: []Tool{
			{
				Name:        "boom",
				Description: "panic",
				InputSchema: map[string]any{"type": "object"},
				Handler:     func(args map[string]any) (any, error) { panic("壞了") },
			},
		},
	}
	resps := responsesByID(t, runRequests(t, srv, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"boom","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	}))
	boom := resps[1]["result"].(map[string]any)
	if !boom["isError"].(bool) {
		t.Fatalf("panic 應回 isError：%v", boom)
	}
	if _, ok := resps[2]["result"]; !ok {
		t.Fatalf("panic 後 ping 應照常回應：%v", resps[2])
	}
}

// TestToolsCallConcurrentAndCancelled 驗證：
//  1. 長時間的 tools/call 不阻塞其他請求（fast 先回應）。
//  2. notifications/cancelled 會取消進行中的呼叫（slow 收到 ctx 取消）。
func TestToolsCallConcurrentAndCancelled(t *testing.T) {
	var slowCancelled bool
	srv := &Server{
		Name: "test", Version: "1",
		Tools: []Tool{
			{
				Name:        "slow",
				Description: "等待取消",
				InputSchema: map[string]any{"type": "object"},
				ContextHandler: func(ctx context.Context, args map[string]any) (any, error) {
					select {
					case <-ctx.Done():
						slowCancelled = true
						return nil, ctx.Err()
					case <-time.After(5 * time.Second):
						return nil, errors.New("未被取消")
					}
				},
			},
			{
				Name:        "fast",
				Description: "立即回應",
				InputSchema: map[string]any{"type": "object"},
				Handler:     func(args map[string]any) (any, error) { return map[string]any{"ok": true}, nil },
			},
		},
	}
	resps := responsesByID(t, runRequests(t, srv, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"slow","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"fast","arguments":{}}}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1,"reason":"test"}}`,
	}))
	fast := resps[2]["result"].(map[string]any)
	if fast["isError"].(bool) {
		t.Errorf("fast 不應失敗：%v", fast)
	}
	slow := resps[1]["result"].(map[string]any)
	if !slow["isError"].(bool) {
		t.Errorf("被取消的呼叫應標記 isError：%v", slow)
	}
	text := slow["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "context canceled") {
		t.Errorf("取消訊息 = %q", text)
	}
	if !slowCancelled {
		t.Error("ContextHandler 未收到取消")
	}
}

func TestProtocolVersionFallback(t *testing.T) {
	resps := runRequests(t, testServer(), []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","id":4,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
	})
	byID := responsesByID(t, resps)
	// 不在 echo 集合的版本（含沒有 Streamable HTTP 的 2024-11-05 與允許 batch 的 2025-03-26）
	// 一律回 server 最新版；集合內版本原值回覆。
	for _, id := range []int{1, 2, 3} {
		if got := byID[id]["result"].(map[string]any)["protocolVersion"]; got != ProtocolVersion {
			t.Errorf("request id %d：不受支援的版本應回覆 %s，得到 %v", id, ProtocolVersion, got)
		}
	}
	if got := byID[4]["result"].(map[string]any)["protocolVersion"]; got != "2025-11-25" {
		t.Errorf("2025-11-25 應原值回覆，得到 %v", got)
	}
}

// HandleMessage 是 stateless HTTP 模式的入口：單一訊息進、序列化回應出。
func TestHandleMessage(t *testing.T) {
	srv := testServer()
	ctx := context.Background()

	out, replied, err := srv.HandleMessage(ctx, []byte(`{"jsonrpc":"2.0","id":7,"method":"ping"}`))
	if err != nil || !replied {
		t.Fatalf("ping: replied=%v err=%v", replied, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("回應不是合法 JSON：%v", err)
	}
	if m["id"].(float64) != 7 {
		t.Errorf("id = %v", m["id"])
	}

	// 通知：無回應（HTTP 層回 202）
	_, replied, err = srv.HandleMessage(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil || replied {
		t.Fatalf("notification 應 replied=false：replied=%v err=%v", replied, err)
	}

	// 無法解析 → -32700
	out, _, _ = srv.HandleMessage(ctx, []byte(`{oops`))
	if err := json.Unmarshal(out, &m); err != nil || m["error"].(map[string]any)["code"].(float64) != -32700 {
		t.Fatalf("parse error 回應 = %s", out)
	}

	// batch（JSON 陣列）→ -32600
	out, _, _ = srv.HandleMessage(ctx, []byte(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`))
	if err := json.Unmarshal(out, &m); err != nil || m["error"].(map[string]any)["code"].(float64) != -32600 {
		t.Fatalf("batch 應回 -32600，得到 %s", out)
	}

	// 未知工具訊息固定為 "Unknown tool: <name>"（隱藏工具與不存在的工具不可區分）
	out, _, _ = srv.HandleMessage(ctx, []byte(`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"tos_secret","arguments":{}}}`))
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("未知工具回應不是 JSON：%v", err)
	}
	errObj := m["error"].(map[string]any)
	if errObj["code"].(float64) != -32602 || errObj["message"] != "Unknown tool: tos_secret" {
		t.Errorf("未知工具錯誤 = %v", errObj)
	}
}

// 工具 handler panic 不得穿透 HandleMessage（HTTP stateless 路徑沒有 goroutine 保護）。
func TestHandleMessageRecoversToolPanic(t *testing.T) {
	srv := &Server{
		Name: "panic-server", Version: "0.0.1",
		Tools: []Tool{{
			Name:    "boom",
			Handler: func(map[string]any) (any, error) { panic("boom") },
		}},
	}
	out, replied, err := srv.HandleMessage(context.Background(),
		[]byte(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"boom","arguments":{}}}`))
	if err != nil || !replied {
		t.Fatalf("panic 應轉成錯誤回應：replied=%v err=%v", replied, err)
	}
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("回應不是合法 JSON：%s", out)
	}
	errObj := m["error"].(map[string]any)
	if errObj["code"].(float64) != -32603 || !strings.Contains(fmt.Sprint(errObj["message"]), "boom") {
		t.Fatalf("panic 回應 = %v", errObj)
	}
}

// 隱藏工具不得出現在 tools/list，也無法被呼叫（FilterVisible）。
func TestFilterVisible(t *testing.T) {
	tools := []Tool{
		{Name: "user_tool"},
		{Name: "admin_tool", AdminOnly: true},
		{Name: "render", ServerDisabled: true},
		{Name: "checkup", V1Disabled: true},
	}
	user := FilterVisible(tools, false)
	if len(user) != 1 || user[0].Name != "user_tool" {
		t.Fatalf("一般使用者可見工具 = %+v", user)
	}
	admin := FilterVisible(tools, true)
	if len(admin) != 2 || admin[0].Name != "user_tool" || admin[1].Name != "admin_tool" {
		t.Fatalf("管理員可見工具 = %+v", admin)
	}
}

// 超大輸出必須結構化截斷：仍是合法 JSON、帶 truncated/original_bytes、且小於上限。
func TestMarshalToolResultTruncates(t *testing.T) {
	big := strings.Repeat("神魔之塔", 50000) // ~600KB
	payload := map[string]any{
		"hits":  []any{map[string]any{"text": big}, map[string]any{"text": big}},
		"count": 2,
	}
	text, truncated, orig, err := MarshalToolResult(payload, MaxToolTextBytes)
	if err != nil {
		t.Fatalf("MarshalToolResult: %v", err)
	}
	if !truncated || orig <= MaxToolTextBytes {
		t.Fatalf("應被截斷：truncated=%v orig=%d", truncated, orig)
	}
	if len(text) > MaxToolTextBytes {
		t.Fatalf("截斷後仍超限：%d bytes", len(text))
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("截斷結果不是合法 JSON")
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m["truncated"] != true || int(m["original_bytes"].(float64)) != orig {
		t.Fatalf("截斷標記不符：%v", m)
	}

	// 小輸出原樣通過
	text, truncated, _, err = MarshalToolResult(map[string]any{"ok": true}, MaxToolTextBytes)
	if err != nil || truncated || text != `{"ok":true}` {
		t.Fatalf("小輸出 = %q truncated=%v err=%v", text, truncated, err)
	}
}

// 單一巨型字串無法結構化縮減到上限內時，回傳含說明的合法 JSON。
func TestMarshalToolResultFallback(t *testing.T) {
	huge := strings.Repeat("x", 10*MaxToolTextBytes)
	text, truncated, orig, err := MarshalToolResult(huge, 64)
	if err != nil || !truncated || orig != len(huge)+2 {
		t.Fatalf("truncated=%v orig=%d err=%v", truncated, orig, err)
	}
	if !json.Valid([]byte(text)) {
		t.Fatalf("fallback 不是合法 JSON：%q", text)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(text), &m); err != nil || m["truncated"] != true {
		t.Fatalf("fallback 內容 = %q", text)
	}
}

// MediaResult：Result 序列化為 text content，Images 轉成 MCP image content
// （base64 data＋mimeType）；空 mime、空資料與超過 MaxToolImageBytes 的圖片
// 一律略過，不得混進 content。
func TestToolsCallMediaResult(t *testing.T) {
	srv := &Server{
		Name: "media", Version: "0",
		Tools: []Tool{{
			Name:        "render",
			InputSchema: map[string]any{"type": "object"},
			Handler: func(args map[string]any) (any, error) {
				return MediaResult{
					Result: map[string]any{"file": "card-1.svg"},
					Images: []ImageContent{
						{MIMEType: "image/svg+xml", Data: []byte("<svg>ok</svg>")},
						{MIMEType: "", Data: []byte("no-mime")},
						{MIMEType: "image/png", Data: nil},
						{MIMEType: "image/png", Data: make([]byte, MaxToolImageBytes+1)},
					},
				}, nil
			},
		}},
	}
	resps := responsesByID(t, runRequests(t, srv, []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"render","arguments":{}}}`,
	}))
	result := resps[1]["result"].(map[string]any)
	if result["isError"].(bool) {
		t.Fatalf("MediaResult 呼叫不應標記 isError：%v", result)
	}
	content := result["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content 數 = %d，預期 text＋1 張圖：%v", len(content), content)
	}
	text := content[0].(map[string]any)
	if text["type"] != "text" || !strings.Contains(text["text"].(string), "card-1.svg") {
		t.Fatalf("text content = %v", text)
	}
	img := content[1].(map[string]any)
	if img["type"] != "image" || img["mimeType"] != "image/svg+xml" {
		t.Fatalf("image content = %v", img)
	}
	data, err := base64.StdEncoding.DecodeString(img["data"].(string))
	if err != nil || string(data) != "<svg>ok</svg>" {
		t.Fatalf("image data 解碼 = %q err=%v", data, err)
	}
}
