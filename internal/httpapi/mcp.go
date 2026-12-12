// /mcp：stateless Streamable HTTP。
//   - 僅 POST（GET/DELETE 一律 405，不提供 server-initiated SSE 串流與 session 刪除）。
//   - 認證：Authorization: Bearer tos_…；401 帶 WWW-Authenticate 但不提供 OAuth metadata。
//   - batch（JSON 陣列）一律 400（design-spec §6）。
//   - 工具在 2 秒內完成 → application/json 單一回應；否則升級為 SSE，每 15 秒送
//     `: ping` 註解心跳，完成後以 data: 事件送 JSON-RPC 回應。整體上限 90 秒。
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
	"github.com/Miku0139oao/tos-auto/internal/mcp"
	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

const (
	mcpBodyLimit = 1 << 20 // 1 MiB
	// 請求層逾時是外層保險；實際上限由各工具的 Timeout 決定（serveToolsFor：
	// 一般工具 90 秒，tos_forum_refresh／tos_extreme_refresh 10 分鐘）。
	mcpToolTimeout = 10*time.Minute + 30*time.Second
	sseIdlePing    = 15 * time.Second
	sseFastPath    = 2 * time.Second
)

type mcpResult struct {
	out     []byte
	replied bool
	err     error
}

// allowUnauth 對未認證／無效 token 的請求限流。受信任來源（例如 chat 後端）
// 使用獨立的較寬桶：大量 token 同時過期重試時，預期中的 401 不應變成 429。
func (s *Server) allowUnauth(ip string) bool {
	perMin := s.cfg.UnauthPerMin
	bucket := "unauth:" + ip
	if s.isTrustedIP(ip) {
		bucket = "unauth-trusted:" + ip
		perMin *= 20
	}
	return s.limiter.Allow(bucket, perMin/60, perMin)
}

// handleMCPNotAllowed 回應 GET/DELETE /mcp。
func (s *Server) handleMCPNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", "POST")
	writeJSONError(w, http.StatusMethodNotAllowed, "method_not_allowed", "MCP 端點僅接受 POST")
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": s.cfg.MCPVersion})
}

// handleWellKnown 讓 OAuth discovery 探測快速得到 JSON 404（401 後 client 會來探測）。
func (s *Server) handleWellKnown(w http.ResponseWriter, r *http.Request) {
	writeJSONError(w, http.StatusNotFound, "not_found", "not found")
}

func (s *Server) handleMCP(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)

	raw, ok := bearerToken(r)
	if !ok || raw == "" {
		// 未認證請求也限流（30/min/IP）。
		if !s.allowUnauth(ip) {
			w.Header().Set("Retry-After", "60")
			writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "請求過於頻繁")
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="tos-ai"`)
		writeJSONError(w, http.StatusUnauthorized, "unauthorized", "需要 API token（請至 /account 建立）")
		return
	}

	u, tokenID, err := s.auth.VerifyToken(raw)
	if err != nil {
		// 一般 API token 查無此雜湊時，改驗 /api/session 簽發的短效派生 token。
		// 兩者共用使用者身分、配額與限流；短效 token 無 token id（不更新 last_used_at）。
		if su, ok := s.verifySessionMCPToken(raw, s.now().UTC()); ok {
			u, tokenID, err = su, 0, nil
		}
	}
	if err != nil {
		// 無效 token 也吃未認證額度，避免無限次猜測／DB 查詢。
		if !s.allowUnauth(ip) {
			w.Header().Set("Retry-After", "60")
			writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "請求過於頻繁")
			return
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="tos-ai"`)
		status := http.StatusUnauthorized
		if errors.Is(err, auth.ErrUserDisabled) {
			status = http.StatusForbidden
		}
		writeJSONError(w, status, "unauthorized", "token 無效、已過期或帳號已停用")
		return
	}

	// 速率限制：2 rps / burst 20 per-user；10 rps / burst 30 per-IP。
	// 受信任來源（loopback 或 TOS_TRUSTED_IPS，例如遠端 chat 後端）不佔公用
	// IP 桶：它代表全體使用者共用一個來源，仍受 per-user 限流與配額約束。
	trusted := s.isTrustedIP(ip)
	userOK := s.limiter.Allow(fmt.Sprintf("user:%d", u.ID), s.cfg.UserRPS, s.cfg.UserBurst)
	ipOK := trusted || s.limiter.Allow("ip:"+ip, s.cfg.IPRPS, s.cfg.IPBurst)
	if !userOK || !ipOK {
		w.Header().Set("Retry-After", "1")
		writeJSONError(w, http.StatusTooManyRequests, "rate_limited", "請求過於頻繁，請稍候")
		return
	}
	// 每日配額：3000/user + 5000/IP（Asia/Singapore 日界）；受信任來源只計 user 桶。
	// per-user 上限以三層模型解析（override → plan → meta 預設；§4）-1＝無限制、
	// 0＝meta 缺鍵時 fallback 靜態 TOS_MCP_USER_DAILY。每次請求解析＝改配額即時生效。
	userDaily := s.cfg.UserDaily
	if q, err := s.db.EffectiveQuota(u.ID); err == nil {
		switch {
		case q < 0: // -1：無限制（usage.Allow 以 limit<=0 表示不限）
			userDaily = 0
		case q > 0:
			userDaily = q
		}
	}
	ipDaily := s.cfg.IPDaily
	if trusted {
		ipDaily = math.MaxInt64
	}
	if !s.usage.Allow(u.ID, userDaily, s.ipHash(ip), ipDaily) {
		// 設計規範 §9：超限只計數、不逐筆寫日誌，避免被拒絕的請求把 user_logs 灌爆。
		w.Header().Set("Retry-After", "3600")
		writeJSONError(w, http.StatusTooManyRequests, "quota_exhausted", "已達今日呼叫上限，請明日再試")
		return
	}

	// last_used_at 更新不阻塞請求（auth.TouchToken 內建 60 秒節流）；短效 session token 無 id。
	if tokenID > 0 {
		go func() { _ = s.auth.TouchToken(tokenID) }()
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcpBodyLimit+1))
	if err != nil {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "payload_too_large", "請求過大（上限 1 MiB）")
		return
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		writeJSONError(w, http.StatusBadRequest, "empty_body", "空請求")
		return
	}
	if trimmed[0] == '[' {
		writeJSONError(w, http.StatusBadRequest, "batch_not_supported", "不支援 JSON-RPC batch")
		return
	}

	// per-request 身分：ForUser 回傳獨立淺拷貝，工具閉包只會看到自己的 API。
	reqAPI := s.baseAPI.ForUser(u.ID, toolapi.DefaultLimits)
	tools := s.toolsFor(reqAPI, u.Role == "admin")
	srv := &mcp.Server{
		Name:         s.cfg.MCPName,
		Version:      s.cfg.MCPVersion,
		Instructions: s.cfg.MCPInstructions,
		Tools:        tools,
	}

	logAction, logDetail, trackMCP := summarizeMCPRequest(trimmed)
	start := s.now()

	ctx, cancel := context.WithTimeout(r.Context(), mcpToolTimeout)
	defer cancel()

	done := make(chan mcpResult, 1)
	go func() {
		out, replied, herr := srv.HandleMessage(ctx, trimmed)
		done <- mcpResult{out: out, replied: replied, err: herr}
	}()

	logResult := func(res mcpResult, timedOut bool) {
		if !trackMCP {
			return
		}
		status := "ok"
		if timedOut || res.err != nil || mcpResultHasError(res.out) {
			status = "err"
		}
		ms := s.now().Sub(start).Milliseconds()
		if ms < 0 {
			ms = 0
		}
		s.usage.RecordLog(db.UserLog{
			UserID:    u.ID,
			Kind:      "mcp",
			Action:    logAction,
			Detail:    logDetail,
			IP:        ip,
			UserAgent: r.UserAgent(),
			Status:    status,
			LatencyMS: ms,
			TokenID:   tokenID, // v19 hook：0＝短效 session token
		})
	}

	acceptsSSE := strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	if !acceptsSSE {
		select {
		case res := <-done:
			logResult(res, false)
			s.finishMCPJSON(w, res)
		case <-ctx.Done():
			logResult(mcpResult{}, true)
			writeJSONError(w, http.StatusGatewayTimeout, "timeout", "工具執行逾時（90 秒）")
		}
		return
	}

	// 快路徑：2 秒內完成就直接回 JSON。
	select {
	case res := <-done:
		logResult(res, false)
		s.finishMCPJSON(w, res)
		return
	case <-time.After(sseFastPath):
	case <-ctx.Done():
		logResult(mcpResult{}, true)
		writeJSONError(w, http.StatusGatewayTimeout, "timeout", "工具執行逾時（90 秒）")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		res := <-done
		logResult(res, false)
		s.finishMCPJSON(w, res)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": ping\n\n")
	flusher.Flush()

	ticker := time.NewTicker(sseIdlePing)
	defer ticker.Stop()
	for {
		select {
		case res := <-done:
			logResult(res, false)
			payload := res.out
			if res.err != nil {
				payload, _ = json.Marshal(map[string]any{
					"jsonrpc": "2.0", "id": nil,
					"error": map[string]any{"code": -32603, "message": "內部錯誤"},
				})
			}
			if res.replied {
				fmt.Fprintf(w, "data: %s\n\n", payload)
			}
			flusher.Flush()
			return
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-ctx.Done():
			logResult(mcpResult{}, true)
			fmt.Fprint(w, "event: error\ndata: {\"jsonrpc\":\"2.0\",\"id\":null,\"error\":{\"code\":-32000,\"message\":\"timeout\"}}\n\n")
			flusher.Flush()
			return
		}
	}
}

func summarizeMCPRequest(raw []byte) (action, detail string, track bool) {
	var msg struct {
		Method string `json:"method"`
		Params struct {
			Name       string         `json:"name"`
			Arguments  map[string]any `json:"arguments"`
			ClientInfo struct {
				Name string `json:"name"`
			} `json:"clientInfo"`
		} `json:"params"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil || msg.Method == "" {
		return "", "", false
	}
	switch msg.Method {
	case "initialize":
		return "initialize", msg.Params.ClientInfo.Name, true
	case "tools/list":
		return "tools/list", "", true
	case "tools/call":
		act := msg.Params.Name
		if act == "" {
			act = "tools/call"
		}
		var parts []string
		for _, k := range []string{"query", "q", "card", "stage", "name", "skill", "tag", "key", "kind", "id", "thread", "shared"} {
			// 筆記寫入的 key＝筆記主題（標題）、kind＝分類：屬私人筆記內容，
			// 依 spec §2「最小可見」／§9「禁止顯示筆記內容、筆記標題」不得寫進日誌。
			if act == "tos_remember" && (k == "key" || k == "kind") {
				continue
			}
			if v, ok := msg.Params.Arguments[k]; ok && v != nil {
				s := fmt.Sprint(v)
				if s != "" {
					parts = append(parts, k+"="+s)
				}
				if len(parts) >= 2 {
					break
				}
			}
		}
		return act, strings.Join(parts, " "), true
	default:
		if strings.HasPrefix(msg.Method, "notifications/") || msg.Method == "ping" {
			return "", "", false
		}
		return msg.Method, "", true
	}
}

func mcpResultHasError(out []byte) bool {
	if len(out) == 0 {
		return false
	}
	var res struct {
		Error  any `json:"error"`
		Result *struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return false
	}
	return res.Error != nil || (res.Result != nil && res.Result.IsError)
}

// finishMCPJSON 以 application/json 回覆（通知 → 202 無 body）。
func (s *Server) finishMCPJSON(w http.ResponseWriter, res mcpResult) {
	if res.err != nil {
		s.logf("mcp 序列化失敗：%v", res.err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "內部錯誤")
		return
	}
	if !res.replied {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(res.out)
}
