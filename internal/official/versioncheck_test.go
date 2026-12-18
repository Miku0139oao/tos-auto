package official

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"2026.701", "2026.701", 0},
		{"2026.701", "2026.702", -1},
		{"2026.702", "2026.701", 1},
		{"2026.999", "2027.101", -1},
		{"2027.1", "2026.999", 1},
		{"2026.701", "2026.701.1", -1},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q,%q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// parseStoreVersion 對兩種樣式取最大版本（舊版列表不影響）。
func TestParseStoreVersion(t *testing.T) {
	page := `<script type="application/ld+json">{"@type":"SoftwareApplication","version":"2026.701"}</script>
<h2>What's New in the Latest Version 2026.699</h2>
<div class="old">2026.700</div>`
	if got := parseStoreVersion([]byte(page)); got != "2026.701" {
		t.Fatalf("parseStoreVersion = %q, want 2026.701（多筆命中取最大）", got)
	}
	if got := parseStoreVersion([]byte(`<h2>What's New in the Latest Version 2027.101</h2>`)); got != "2027.101" {
		t.Fatalf("備援樣式 parseStoreVersion = %q, want 2027.101", got)
	}
	if got := parseStoreVersion([]byte(`<html>no version here</html>`)); got != "" {
		t.Fatalf("無版本字串 parseStoreVersion = %q, want 空", got)
	}
}

func TestProbeLatestVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<script type="application/ld+json">{"version":"2026.701"}</script>`)
	}))
	defer srv.Close()
	t.Setenv(VersionCheckURLEnv, srv.URL)
	res, err := ProbeLatestVersion(context.Background(), srv.Client())
	if err != nil {
		t.Fatalf("ProbeLatestVersion: %v", err)
	}
	if res.Latest != "2026.701" {
		t.Fatalf("latest = %q, want 2026.701", res.Latest)
	}
	if res.Source != srv.URL {
		t.Fatalf("source = %q, want %q", res.Source, srv.URL)
	}
	if res.CheckedAt.IsZero() {
		t.Fatal("CheckedAt 不應為零值")
	}
}

func TestProbeLatestVersionErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>nothing here</html>")
	}))
	defer srv.Close()
	t.Setenv(VersionCheckURLEnv, srv.URL)
	if _, err := ProbeLatestVersion(context.Background(), srv.Client()); err == nil {
		t.Fatal("找不到版本字串應回錯")
	}
	t.Setenv(VersionCheckURLEnv, srv.URL+"/missing")
	if _, err := ProbeLatestVersion(context.Background(), srv.Client()); err == nil {
		t.Fatal("HTTP 404 應回錯")
	}
}

// loginConfigs 404（舊版設定檔下架）必須附「版本可能已過時」提示。
func TestFetchLoginConfigsOutdatedHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := NewClient(Options{})
	_, err := c.FetchLoginConfigsURL(context.Background(), srv.URL+"/x.json")
	if err == nil || !strings.Contains(err.Error(), "版本可能已過時") {
		t.Fatalf("404 應附版本過時提示，got %v", err)
	}
}
