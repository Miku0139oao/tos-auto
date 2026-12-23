package render

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Manifest 記錄某個輸出目錄中所有圖卡的版本資訊。
// 以「資料版本＋內容雜湊」判斷圖卡是否過期：資料快照變了或內容變了才需要重新生成。
type Manifest struct {
	Tool        string                  `json:"tool"`
	Version     string                  `json:"version"`
	DataVersion string                  `json:"data_version"`
	UpdatedAt   string                  `json:"updated_at"`
	Items       map[string]ManifestItem `json:"items"`
}

// ManifestItem 是單一圖卡的版本記錄。
type ManifestItem struct {
	File        string `json:"file"`
	Kind        string `json:"kind"`
	Key         string `json:"key"`
	Hash        string `json:"hash"`
	DataVersion string `json:"data_version"`
	GeneratedAt string `json:"generated_at"`
	Bytes       int    `json:"bytes"`
	PNGFile     string `json:"png_file,omitempty"` // 由 --png 產生的點陣圖（選填）
	PNGBytes    int    `json:"png_bytes,omitempty"`
}

// ManifestPath 回傳輸出目錄中的 manifest 檔名。
func ManifestPath(dir string) string { return filepath.Join(dir, "manifest.json") }

// LoadManifest 讀取 manifest；檔案不存在時回傳空的 manifest。
func LoadManifest(dir string) (*Manifest, error) {
	path := ManifestPath(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Manifest{Items: map[string]ManifestItem{}}, nil
		}
		return nil, fmt.Errorf("讀取 manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("解析 manifest %s: %w", path, err)
	}
	if m.Items == nil {
		m.Items = map[string]ManifestItem{}
	}
	return &m, nil
}

// UpdateManifest 在檔案鎖保護下重新載入、修改並儲存 manifest。
// 避免兩個行程同時 Load→Save 時互相覆蓋（lost update）。
func UpdateManifest(dir string, fn func(*Manifest)) error {
	unlock, err := lockManifest(dir)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := LoadManifest(dir)
	if err != nil {
		return err
	}
	fn(m)
	return m.Save(dir)
}

// lockManifest 以 OS 層檔案鎖（Unix flock／Windows LockFileEx）獨占輸出目錄的
// manifest 鎖檔：行程死亡時由核心自動釋放，不靠 mtime 猜測殘留鎖後再依路徑刪除，
// 避免兩個行程同時搶回殘留鎖刪到對方新鎖的 TOCTOU，也不會因刪除失敗而無限忙迴圈。
// 等待鎖超過 5 秒回傳逾時錯誤。
func lockManifest(dir string) (func(), error) {
	path := filepath.Join(dir, ".manifest.lock")
	deadline := time.Now().Add(5 * time.Second)
	for {
		lf, err := acquireFileLock(path)
		if err == nil {
			lf.writeInfo(fmt.Sprintf("pid=%d started=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339)))
			return lf.release, nil
		}
		if !errors.Is(err, errLockBusy) && !errors.Is(err, errLockRetry) {
			return nil, fmt.Errorf("建立 manifest 鎖: %w", err)
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("等待 manifest 鎖逾時：%s", path)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Save 以原子寫入方式儲存 manifest（先寫暫存檔再改名）。
func (m *Manifest) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	path := ManifestPath(dir)
	tmp, err := os.CreateTemp(dir, ".manifest-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
