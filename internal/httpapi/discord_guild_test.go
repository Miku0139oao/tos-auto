package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchGuildMember(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/users/@me/guilds" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer access123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]string{{"id": "111"}, {"id": "222"}})
	}))
	defer ts.Close()

	old := discordAPIBase
	discordAPIBase = ts.URL
	defer func() { discordAPIBase = old }()

	e := newTestEnv(t, func(c *Config) { c.DiscordGuildID = "222" })
	ok, err := e.srv.fetchGuildMember(context.Background(), ts.Client(), "access123")
	if err != nil || !ok {
		t.Fatalf("公會成員比對：ok=%v err=%v，預期 ok=true", ok, err)
	}

	e.srv.cfg.DiscordGuildID = "333"
	ok, err = e.srv.fetchGuildMember(context.Background(), ts.Client(), "access123")
	if err != nil || ok {
		t.Fatalf("非成員公會：ok=%v err=%v，預期 ok=false", ok, err)
	}
}
