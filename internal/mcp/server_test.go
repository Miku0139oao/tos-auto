package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

func TestInitializeAndList(t *testing.T) {
	resps := runRequests(t, testServer(), []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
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
	// client 版本受支援時應回覆相同版本
	if result["protocolVersion"] != "2024-11-05" {
		t.Errorf("protocolVersion = %v，期望回覆 client 版本", result["protocolVersion"])
	}
	if info := result["serverInfo"].(map[string]any); info["name"] != "test-server" {
		t.Errorf("serverInfo = %v", info)
	}
	tools := resps[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "echo" {
		t.Errorf("tools/list = %v", tools)
	}
	schema := tools[0].(map[string]any)["inputSchema"].(map[string]any)
	if schema["type"] != "object" {
		t.Errorf("inputSchema 型別錯誤：%v", schema)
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
	})
	result := resps[0]["result"].(map[string]any)
	if result["protocolVersion"] != ProtocolVersion {
		t.Errorf("不受支援的版本應回覆 server 最新版 %s，得到 %v", ProtocolVersion, result["protocolVersion"])
	}
}
