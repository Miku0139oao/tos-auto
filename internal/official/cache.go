package official

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// snapshotManifest 是官方資料快照的 manifest.json。
type snapshotManifest struct {
	Version     string          `json:"version"`
	VersionKey  string          `json:"version_key"`
	IndexSHA256 string          `json:"index_sha256"`
	SourceURL   string          `json:"source_url,omitempty"`
	AssetKeyFP  string          `json:"asset_key_fp,omitempty"`
	FetchedAt   string          `json:"fetched_at"`
	Tables      []snapshotTable `json:"tables"`
}

type snapshotTable struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	State     string `json:"state,omitempty"` // ok|empty|excluded|missing（空＝ok，相容舊快照）
	Rows      int    `json:"rows"`
	IndexRows int    `json:"index_rows,omitempty"`
	Bytes     int    `json:"bytes"`
	Checksum  int64  `json:"checksum"`
	SHA256    string `json:"sha256"`
	File      string `json:"file"`
	Included  bool   `json:"included"` // false＝本次未下載（checksum 未變、空表、排除或 missing）
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// WriteSnapshot 把本次抓取結果寫成檔案快照（manifest.json＋<table>.json，原子寫入）。
// 未下載（Skipped／內容相同）的表不落檔，manifest 以 included=false 標記。
func WriteSnapshot(dir string, res *FetchResult) error {
	if dir == "" {
		return fmt.Errorf("WriteSnapshot: 目錄不可為空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("建立快照目錄 %s: %w", dir, err)
	}
	manifest := snapshotManifest{
		Version:     res.Version,
		VersionKey:  res.VersionKey,
		IndexSHA256: res.IndexSHA256,
		SourceURL:   res.IndexURL,
		AssetKeyFP:  res.AssetKeyFP,
		FetchedAt:   res.FetchedAt.Format(time.RFC3339),
	}
	for _, tr := range res.Tables {
		if !assetNameRe.MatchString(tr.Name) {
			return fmt.Errorf("快照表名不合法 %q", tr.Name)
		}
		st := snapshotTable{
			Name: tr.Name, Kind: tr.Kind, State: tr.State, Rows: tr.Rows, IndexRows: tr.IndexRows,
			Bytes: tr.Bytes, Checksum: tr.Checksum, SHA256: tr.SHA256,
		}
		if tr.Changed && tr.Payload != nil {
			file := tr.Name + ".json"
			if err := writeFileAtomic(filepath.Join(dir, file), tr.Payload); err != nil {
				return fmt.Errorf("寫入快照 %s: %w", file, err)
			}
			st.File = file
			st.Included = true
		}
		manifest.Tables = append(manifest.Tables, st)
	}
	buf, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化快照 manifest: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(dir, "manifest.json"), append(buf, '\n')); err != nil {
		return fmt.Errorf("寫入快照 manifest: %w", err)
	}
	return nil
}

// LoadSnapshot 讀取檔案快照（--source DIR 離線匯入）：逐一驗證 SHA-256 與列數，
// 快照不完整（此前的 checksum 快取或 --import=false 未含全部表）時回錯，
// 要求以 --force 重新抓取完整內容。
func LoadSnapshot(dir string, known KnownState, force bool) (*FetchResult, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, fmt.Errorf("讀取快照 manifest（%s）: %w", dir, err)
	}
	var manifest snapshotManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, fmt.Errorf("解析快照 manifest: %w", err)
	}
	if len(manifest.Tables) == 0 {
		return nil, fmt.Errorf("快照 %s 沒有任何表", dir)
	}
	if !force && known.IndexSHA256 != "" && known.IndexSHA256 == manifest.IndexSHA256 && knownComplete(known) {
		return &FetchResult{
			Version: manifest.Version, VersionKey: manifest.VersionKey,
			VersionSource: "snapshot", IndexSHA256: manifest.IndexSHA256,
			FetchedAt: time.Now().UTC(), Unchanged: true, OutDir: dir,
		}, nil
	}

	res := &FetchResult{
		Version:       manifest.Version,
		VersionKey:    manifest.VersionKey,
		VersionSource: "snapshot",
		IndexURL:      manifest.SourceURL,
		IndexSHA256:   manifest.IndexSHA256,
		IndexTables:   len(manifest.Tables),
		AssetKeyFP:    manifest.AssetKeyFP,
		FetchedAt:     time.Now().UTC(),
		OutDir:        dir,
	}
	if t, err := time.Parse(time.RFC3339, manifest.FetchedAt); err == nil {
		res.FetchedAt = t
	}
	seen := make(map[string]bool, len(manifest.Tables))
	for _, st := range manifest.Tables {
		if !assetNameRe.MatchString(st.Name) {
			return nil, fmt.Errorf("快照 manifest 含非法表名 %q", st.Name)
		}
		seen[st.Name] = true
		state := st.State
		if state == "" {
			state = TableStateOK
		}
		if state != TableStateOK {
			for _, req := range requiredTables {
				if req == st.Name {
					return nil, fmt.Errorf("快照的必要表 %s 狀態為 %s；請以 --force 重新抓取", st.Name, state)
				}
			}
			// 空表／排除表／missing 表本來就沒有檔案；保留狀態供匯入標記。
			res.Tables = append(res.Tables, TableResult{
				Name: st.Name, Kind: st.Kind, State: state, Rows: st.Rows,
				IndexRows: st.IndexRows, Checksum: st.Checksum, SHA256: st.SHA256,
				SourceURL: "file:manifest",
			})
			continue
		}
		if !st.Included || st.File == "" {
			return nil, fmt.Errorf("快照不完整：表 %s 未被包含（可能是 checksum 未變的增量抓取）；請以 --force 重新抓取", st.Name)
		}
		if !assetNameRe.MatchString(strings.TrimSuffix(st.File, ".json")) {
			return nil, fmt.Errorf("快照 manifest 含非法檔名 %q", st.File)
		}
		payload, err := os.ReadFile(filepath.Join(dir, st.File))
		if err != nil {
			return nil, fmt.Errorf("讀取快照 %s: %w", st.File, err)
		}
		sum := sha256Hex(payload)
		if st.SHA256 != "" && sum != st.SHA256 {
			return nil, fmt.Errorf("快照 %s SHA-256 不符（manifest %s != 實際 %s）", st.File, st.SHA256, sum)
		}
		rows, err := parseDataPayload(payload)
		if err != nil {
			return nil, fmt.Errorf("解析快照 %s: %w", st.File, err)
		}
		if len(rows) != st.Rows {
			return nil, fmt.Errorf("快照 %s 列數 %d != manifest %d", st.File, len(rows), st.Rows)
		}
		tr := TableResult{
			Name: st.Name, Kind: st.Kind, State: TableStateOK, Rows: len(rows), Bytes: len(payload),
			IndexRows: st.IndexRows, SHA256: sum, Checksum: st.Checksum, SourceURL: "file:" + st.File,
			Payload: payload,
		}
		if fp, ok := known.Tables[st.Name]; ok && !force && fp.SHA256 == sum {
			tr.Changed = false
			tr.Payload = nil
		} else {
			tr.Changed = true
		}
		res.Tables = append(res.Tables, tr)
	}
	for _, name := range requiredTables {
		if !seen[name] {
			return nil, fmt.Errorf("快照缺少必要表 %s", name)
		}
	}
	return res, nil
}
