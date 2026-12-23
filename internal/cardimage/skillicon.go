package cardimage

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"strconv"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/unityasset"
)

// 官方敵技圖示 bundle：patchInfo@android 的 gameplayicons/iconNNN（NNN 為 3 位
// 補零，例如 gameplayicons/icon011、gameplayicons/icon1687）。bundle 內是一張
// 64×64 的 Texture2D（ETC2_RGBA8 等），與維基 SkillIcon 用的 SKI###.png 是同
// 一張圖，逐像素一致；舊式 SI###.png、ES* 等圖示不在官方 patch bundle 內。

// SkillIconBundleName 回傳官方敵技圖示 bundle 名稱（gameplayicons/iconNNN）。
func SkillIconBundleName(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("gameplayicons/icon%03d", n)
}

// SkillIconNumber 解析官方敵技圖示檔名 SKI###.png 的編號；不符合回 0。
// 前綴不分大小寫（MediaWiki 檔名首字母正規化），其餘必須是純數字與 .png。
func SkillIconNumber(filename string) int {
	name := strings.TrimSpace(filename)
	if len(name) <= 7 || !strings.EqualFold(name[:3], "ski") || !strings.EqualFold(name[len(name)-4:], ".png") {
		return 0
	}
	digits := name[3 : len(name)-4]
	if len(digits) == 0 || len(digits) > 4 {
		return 0
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return 0
		}
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// SkillIconFromBundle 把官方 gameplayicons bundle 的貼圖轉成 PNG bytes。
// 一般的敵技圖示是單張 64×64 貼圖；只取第一張有效貼圖（尺寸上限 512），
// 避免異常 bundle 觸發過大的 PNG 編碼配置。
func SkillIconFromBundle(bundleData []byte) ([]byte, error) {
	b, err := unityasset.ParseBundle(bundleData)
	if err != nil {
		return nil, fmt.Errorf("解析官方敵技圖示 bundle: %w", err)
	}
	texs, err := b.Textures()
	if err != nil {
		return nil, err
	}
	return skillIconPNGFromTextures(texs)
}

func skillIconPNGFromTextures(texs []*unityasset.Texture2D) ([]byte, error) {
	for _, t := range texs {
		if t == nil || t.Image == nil || t.Width <= 0 || t.Height <= 0 || t.Width > 512 || t.Height > 512 {
			continue
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, t.Image); err != nil {
			return nil, fmt.Errorf("編碼官方敵技圖示 PNG: %w", err)
		}
		return buf.Bytes(), nil
	}
	return nil, fmt.Errorf("%w: 敵技圖示 bundle 沒有有效貼圖", ErrNoAsset)
}

// FetchSkillIcon 下載並解碼官方敵技圖示（gameplayicons/iconNNN）→ PNG bytes。
func (s *OfficialSource) FetchSkillIcon(ctx context.Context, n int) ([]byte, error) {
	name := SkillIconBundleName(n)
	if name == "" {
		return nil, fmt.Errorf("%w: 無效的敵技圖示編號 %d", ErrNoAsset, n)
	}
	data, err := s.FetchBundleByName(ctx, name)
	if err != nil {
		return nil, err
	}
	return SkillIconFromBundle(data)
}
