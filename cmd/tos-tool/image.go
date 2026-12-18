package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/toolapi"
)

// cmdImage 生成攻略圖卡（SVG，可加 PNG）或以 manifest 檢查版本。
func cmdImage(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool image card|enemy|stage <名稱> [--out-dir DIR] [--force] [--no-image] [--png] [--json]；tos-tool image check [--out-dir DIR]")
	}
	sub, rest := args[0], args[1:]
	fs, dbPath, jsonOut := newFlagSet("image")
	outDir := fs.String("out-dir", "", "輸出目錄（預設 assets/generated 或環境變數 TOS_IMG_DIR）")
	force := fs.Bool("force", false, "即使資料未變也重新生成（卡片會重新抓角色圖）")
	noImage := fs.Bool("no-image", false, "不抓角色圖，改用屬性色塊")
	png := fs.Bool("png", false, "同時輸出 PNG（本機需有 rsvg-convert／Inkscape 或 Chrome／Edge／Firefox）")
	theme := fs.String("theme", "dark", "配色主題：dark（深色，預設）或 light（淺色）")
	if err := parseFlags(fs, rest); err != nil {
		return err
	}
	api, err := openAPI(*dbPath)
	if err != nil {
		return err
	}
	dir := *outDir
	if dir == "" {
		dir = os.Getenv("TOS_IMG_DIR")
	}

	switch sub {
	case "card", "enemy", "stage":
		key := strings.TrimSpace(strings.Join(fs.Args(), " "))
		if key == "" {
			return fmt.Errorf("請提供要渲染的%s名稱", map[string]string{"card": "卡片", "enemy": "敵技", "stage": "關卡"}[sub])
		}
		res, err := api.Render(sub, key, toolapi.RenderOptions{
			OutDir: dir, Force: *force, WithImage: !*noImage, PNG: *png, Theme: *theme,
		})
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(res)
		}
		if res.Cached {
			fmt.Printf("已是最新：%s（資料版本 %s）\n", res.File, res.DataVersion)
		} else {
			fmt.Printf("已生成：%s（雜湊 %s）\n", res.File, res.Hash[:12])
		}
		if res.PNGFile != "" {
			fmt.Println("PNG：" + res.PNGFile)
		}
		if res.PNGError != "" {
			return fmt.Errorf("PNG 轉檔失敗：%s", res.PNGError)
		}
		if sub == "card" || sub == "stage" {
			label := "角色圖"
			if sub == "stage" {
				label = "關卡代表圖（BOSS）"
			}
			if res.Portrait {
				fmt.Println(label + "：已嵌入")
			} else {
				fmt.Println(label + "：未嵌入（使用屬性色塊）")
			}
		}
		return nil
	case "check":
		res, err := api.CheckImages(dir)
		if err != nil {
			return err
		}
		if *jsonOut {
			return printJSON(res)
		}
		fmt.Printf("輸出目錄：%s\n資料版本：%s\n檢查 %d 張，過期 %d 張\n",
			res.OutDir, res.DataVersion, res.Checked, res.StaleCount)
		for _, e := range res.Entries {
			if e.Stale {
				fmt.Printf("- %s（%s）：%s\n", e.Key, e.File, e.Reason)
			}
		}
		return nil
	default:
		return fmt.Errorf("未知 image 子命令：%s（可用 card / enemy / stage / check）", sub)
	}
}
