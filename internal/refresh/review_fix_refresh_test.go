package refresh

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Miku0139oao/tos-auto/internal/forum"
)

// TestAcquireLockStaleFileReusedAndRemoved 驗證殘留舊鎖檔可直接接手、寫入本次持有人
// 資訊並在釋放後移除（不再經 rename 認領刪除）。
func TestAcquireLockStaleFileReusedAndRemoved(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "refresh.lock")
	if err := os.WriteFile(lock, []byte("pid=1 token=old started=now\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-lockStaleAfter - time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	release, err := AcquireLock(lock)
	if err != nil {
		t.Fatalf("過期鎖檔應可取得: %v", err)
	}
	data, err := os.ReadFile(lock)
	if err != nil {
		t.Fatalf("鎖檔應存在: %v", err)
	}
	if !strings.Contains(string(data), fmt.Sprintf("pid=%d", os.Getpid())) || !strings.Contains(string(data), "token=") {
		t.Fatalf("鎖檔應寫入本次持有人資訊，got %q", string(data))
	}
	release()
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("釋放後鎖檔應移除，stat err=%v", err)
	}
}

// TestLockStaleMissingFileIsNotStale 驗證鎖檔不存在（剛被釋放／移除）時不會被誤判為過期。
func TestLockStaleMissingFileIsNotStale(t *testing.T) {
	if lockStale(filepath.Join(t.TempDir(), "missing.lock")) {
		t.Fatal("不存在的鎖檔不應判定為過期")
	}
}

// TestAcquireLockRejectsLegacyLiveLockFile 驗證舊版本（只用 O_EXCL 鎖檔、無 OS 鎖）
// 持有的新鮮鎖檔仍會被視為使用中，且拒絕時不得刪除該鎖檔。
func TestAcquireLockRejectsLegacyLiveLockFile(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "refresh.lock")
	content := fmt.Sprintf("pid=%d token=legacy started=%s\n",
		os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(lock, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(lock); err == nil || !strings.Contains(err.Error(), "已在執行中") {
		t.Fatalf("新鮮既有鎖檔應視為使用中，got err=%v", err)
	}
	got, err := os.ReadFile(lock)
	if err != nil || string(got) != content {
		t.Fatalf("拒絕取得時不應更動既有鎖檔：content=%q err=%v", string(got), err)
	}
}

// TestRunForumHotListingZeroIsError 驗證列表回 200 但解析 0 筆（維護頁／反爬頁）時
// RunForumHot 回錯誤並設階段錯誤，不再靜默回報成功。
func TestRunForumHotListingZeroIsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body>維護中，請稍後再試</body></html>`)
	}))
	defer srv.Close()
	old := newForumClient
	newForumClient = func() *forum.Client {
		return &forum.Client{HTTP: srv.Client(), Base: srv.URL, MinInterval: 0}
	}
	t.Cleanup(func() { newForumClient = old })

	dbPath := filepath.Join(t.TempDir(), "tos.db")
	sum, err := RunForumHot(context.Background(), Options{DBPath: dbPath})
	if err == nil || !strings.Contains(err.Error(), "列表解析 0 筆") {
		t.Fatalf("列表解析 0 筆應回錯，got err=%v sum=%+v", err, sum)
	}
	if sum.OK {
		t.Fatalf("列表解析 0 筆時 sum.OK 應為 false：%+v", sum)
	}
	if len(sum.Stages) != 1 || sum.Stages[0].Name != "forum_hot" || sum.Stages[0].Err == "" {
		t.Fatalf("階段錯誤應記錄原因：%+v", sum.Stages)
	}
}

// TestRunWeeklyOfficialHonorsEnvSource 驗證設定 TOS_OFFICIAL_SOURCE（離線快照目錄）
// 且未設版本時，RunWeekly 不再把 official 階段略過，而會交給官方匯入流程處理。
func TestRunWeeklyOfficialHonorsEnvSource(t *testing.T) {
	t.Setenv("TOS_OFFICIAL_SOURCE", t.TempDir())
	t.Setenv("TOS_OFFICIAL_VERSION", "")
	t.Setenv("TOS_OFFICIAL_VERSION_KEY", "")
	dbPath := filepath.Join(t.TempDir(), "tos.db")
	sum, err := RunWeekly(context.Background(), Options{
		DBPath:     dbPath,
		SkipCards:  true,
		SkipStages: true,
		SkipTeam:   true,
		SkipForum:  true,
		Logf:       func(string, ...any) {},
	})
	var officialStage *Stage
	for i := range sum.Stages {
		if sum.Stages[i].Name == "official" {
			officialStage = &sum.Stages[i]
		}
	}
	if officialStage == nil {
		t.Fatalf("RunWeekly 缺少 official 階段：%+v", sum.Stages)
	}
	if officialStage.Skipped {
		t.Fatalf("設定 TOS_OFFICIAL_SOURCE 時不應 skip official：%+v", *officialStage)
	}
	if officialStage.Err == "" {
		t.Fatalf("空快照目錄應在 official 階段回報錯誤：%+v", *officialStage)
	}
	if err == nil {
		t.Fatalf("official 階段失敗時 RunWeekly 應回錯：%+v", sum)
	}
}
