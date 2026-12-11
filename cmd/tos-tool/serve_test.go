package main

// hosted serve 的系統提示（initialize instructions）與實際工具集一致性測試。

import (
	"regexp"
	"strings"
	"testing"
)

// TestServeMCPInstructionsMatchHostedTools：hosted instructions 必須與 serveToolsFor 的實際工具集一致。
func TestServeMCPInstructionsMatchHostedTools(t *testing.T) {
	api, _ := testQueryAPI(t)
	visible := map[string]bool{}
	for _, tl := range serveToolsFor(api, true) { // 用 admin 聯集做存在性核對（含 admin 專屬工具）
		visible[tl.Name] = true
	}

	// hosted 已開放三個健檢工具，提示必須說明綁定入口。
	for _, want := range []string{"tos_checkup_profile", "tos_checkup_rank", "tos_checkup_popular"} {
		if !strings.Contains(serveMCPInstructions, want) {
			t.Errorf("serveMCPInstructions 應說明 %s（含 /account/checkup 綁定流程）", want)
		}
	}
	// 舊文案宣稱遠端不提供健檢，與 hostedCheckupProfile／hostedCheckupRank 行為矛盾。
	if strings.Contains(serveMCPInstructions, "健檢功能在遠端服務不提供") {
		t.Error("serveMCPInstructions 仍宣稱健檢在遠端不提供")
	}
	if !strings.Contains(serveMCPInstructions, "account/checkup") {
		t.Error("serveMCPInstructions 應指引使用者到 https://tos-ai.app/account/checkup 綁定")
	}
	// 反向核對：提示提到的每個 tos_* 名稱都必須是真實工具，改名時立刻抓到。
	for _, ref := range regexp.MustCompile(`tos_[a-z0-9_]+`).FindAllString(serveMCPInstructions, -1) {
		if !visible[ref] {
			t.Errorf("serveMCPInstructions 提及不存在的工具 %s", ref)
		}
	}
}
