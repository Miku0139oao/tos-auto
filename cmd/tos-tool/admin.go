// admin 子命令：bootstrap 與伺服器維運。
// 密碼一律由 stdin 讀取（單行；可用 echo '…' | tos-tool admin …），不放在命令列參數，
// 避免留在 shell history 與 process list。
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/Miku0139oao/tos-auto/internal/auth"
	"github.com/Miku0139oao/tos-auto/internal/db"
)

func cmdAdmin(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool admin <bootstrap|user|invite|token|stats> ...")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "bootstrap":
		return cmdAdminBootstrap(rest)
	case "user":
		return cmdAdminUser(rest)
	case "invite":
		return cmdAdminInvite(rest)
	case "token":
		return cmdAdminToken(rest)
	case "stats":
		return cmdAdminStats(rest)
	default:
		return fmt.Errorf("未知的 admin 子命令：%s（可用 bootstrap / user / invite / token / stats）", sub)
	}
}

// openAdminDB 開啟資料庫並回傳 auth Manager（admin 需可寫）。
func openAdminDB(path string) (*db.DB, *auth.Manager, error) {
	if path == "" {
		path = os.Getenv("TOS_DB")
	}
	if path == "" {
		path = "/srv/tos-ai/data/tos.db"
	}
	d, err := db.Open(path)
	if err != nil {
		return nil, nil, err
	}
	return d, auth.New(d), nil
}

// readStdinLine 從 stdin 讀一行（去尾端 CR/LF）。
func readStdinLine(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	r := bufio.NewReader(os.Stdin)
	line, err := r.ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("讀取 stdin 失敗：%w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func readNewPassword() (string, error) {
	pw, err := readStdinLine("密碼（至少 10 字元，從 stdin 讀取）: ")
	if err != nil {
		return "", err
	}
	if err := auth.ValidatePassword(pw); err != nil {
		return "", err
	}
	return pw, nil
}

func cmdAdminBootstrap(args []string) error {
	fs := flag.NewFlagSet("admin bootstrap", flag.ContinueOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑")
	username := fs.String("username", "", "管理員使用者名稱")
	email := fs.String("email", "", "管理員 email")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, am, err := openAdminDB(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	password, err := readNewPassword()
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	adminID, claimed, err := d.BootstrapAdmin(db.BootstrapParams{
		Username:     *username,
		Email:        *email,
		PasswordHash: hash,
	})
	if err != nil {
		return err
	}
	codes, err := am.GenerateRecoveryCodes(adminID)
	if err != nil {
		return fmt.Errorf("管理員已建立（#%d），但產生恢復碼失敗：%w", adminID, err)
	}
	fmt.Printf("bootstrap 完成：管理員 #%d %s（%s）\n", adminID, *username, *email)
	fmt.Printf("已將 %d 則既有筆記（user_id=0）轉為管理員私人筆記。\n", claimed)
	fmt.Println("恢復碼（僅顯示一次，請立即保存）：")
	for _, c := range codes {
		fmt.Println("  " + c)
	}
	return nil
}

func cmdAdminUser(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("用法：tos-tool admin user <create|list|disable|enable|set-role|reset-password> ...")
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("admin user "+sub, flag.ContinueOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑")
	username := fs.String("username", "", "使用者名稱")
	email := fs.String("email", "", "email（create 用）")
	role := fs.String("role", "user", "角色：user|admin（create／set-role）")
	noPassword := fs.Bool("no-password", false, "建立僅 Discord 帳號（無密碼）")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	d, am, err := openAdminDB(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()

	switch sub {
	case "create":
		var hash string
		if !*noPassword {
			pw, err := readNewPassword()
			if err != nil {
				return err
			}
			if hash, err = auth.HashPassword(pw); err != nil {
				return err
			}
		}
		u, err := am.CreateUser(auth.CreateUserParams{Username: *username, Email: *email, PasswordHash: hash, Role: *role})
		if err != nil {
			return err
		}
		fmt.Printf("已建立使用者 #%d %s（%s，role=%s）\n", u.ID, u.Username, u.Email, u.Role)
		return nil
	case "list":
		users, err := am.ListUsers()
		if err != nil {
			return err
		}
		fmt.Printf("%-4s %-24s %-32s %-6s %-8s %s\n", "ID", "使用者", "Email", "角色", "狀態", "建立")
		for _, u := range users {
			fmt.Printf("%-4d %-24s %-32s %-6s %-8s %s\n", u.ID, u.Username, u.Email, u.Role, u.Status, u.CreatedAt)
		}
		return nil
	}

	// 以下操作都需要既有使用者
	u, err := am.FindUserByUsername(*username)
	if err != nil {
		return fmt.Errorf("找不到使用者 %q：%w", *username, err)
	}
	switch sub {
	case "disable":
		if err := am.SetStatus(u.ID, "disabled"); err != nil {
			return err
		}
		fmt.Printf("已停用 %s（既有 session 與 token 已失效）\n", u.Username)
	case "enable":
		if err := am.SetStatus(u.ID, "active"); err != nil {
			return err
		}
		fmt.Printf("已啟用 %s\n", u.Username)
	case "set-role":
		if err := am.SetRole(u.ID, *role); err != nil {
			return err
		}
		fmt.Printf("已將 %s 的角色設為 %s\n", u.Username, *role)
	case "reset-password":
		pw, err := readNewPassword()
		if err != nil {
			return err
		}
		if err := am.AdminResetPassword(u.ID, pw); err != nil {
			return err
		}
		fmt.Printf("已重設 %s 的密碼（既有 session 與 token 已失效）\n", u.Username)
	default:
		return fmt.Errorf("未知的 admin user 子命令：%s（可用 create / list / disable / enable / set-role / reset-password）", sub)
	}
	return nil
}

func cmdAdminInvite(args []string) error {
	if len(args) == 0 || args[0] != "create" {
		return fmt.Errorf("用法：tos-tool admin invite create [--uses N] [--expires 168h] [--note 說明] [--by 管理員名稱]")
	}
	fs := flag.NewFlagSet("admin invite create", flag.ContinueOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑")
	uses := fs.Int("uses", 1, "可使用次數（0＝無上限）")
	expires := fs.Duration("expires", 0, "有效期（例如 168h；0＝不過期）")
	note := fs.String("note", "", "備註")
	by := fs.String("by", "", "建立者使用者名稱（記錄用）")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	d, am, err := openAdminDB(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	createdBy := int64(0)
	if strings.TrimSpace(*by) != "" {
		u, err := am.FindUserByUsername(*by)
		if err != nil {
			return fmt.Errorf("找不到建立者 %q：%w", *by, err)
		}
		createdBy = u.ID
	}
	code, err := am.CreateInvite(createdBy, *uses, *expires, *note)
	if err != nil {
		return err
	}
	fmt.Printf("邀請碼（僅顯示一次）：%s\n", code)
	return nil
}

func cmdAdminToken(args []string) error {
	if len(args) == 0 || args[0] != "revoke" {
		return fmt.Errorf("用法：tos-tool admin token revoke --username 名稱 [--id N]（省略 --id 表示撤銷全部）")
	}
	fs := flag.NewFlagSet("admin token revoke", flag.ContinueOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑")
	username := fs.String("username", "", "使用者名稱")
	id := fs.Int64("id", 0, "只撤銷指定 token（0＝全部）")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	d, am, err := openAdminDB(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	u, err := am.FindUserByUsername(*username)
	if err != nil {
		return fmt.Errorf("找不到使用者 %q：%w", *username, err)
	}
	if *id > 0 {
		if err := am.RevokeToken(u.ID, *id); err != nil {
			return err
		}
		fmt.Printf("已撤銷 token #%d\n", *id)
		return nil
	}
	if err := am.RevokeAllTokens(u.ID); err != nil {
		return err
	}
	fmt.Printf("已撤銷 %s 的全部 token\n", u.Username)
	return nil
}

func cmdAdminStats(args []string) error {
	fs := flag.NewFlagSet("admin stats", flag.ContinueOnError)
	dbPath := fs.String("db", "", "SQLite 資料庫路徑")
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, _, err := openAdminDB(*dbPath)
	if err != nil {
		return err
	}
	defer d.Close()
	var users, activeUsers, admins, sharedNotes, privateNotes, activeTokens, invites int64
	row := d.SQL().QueryRow(`SELECT
		(SELECT COUNT(*) FROM users),
		(SELECT COUNT(*) FROM users WHERE status = 'active'),
		(SELECT COUNT(*) FROM users WHERE role = 'admin' AND status = 'active'),
		(SELECT COUNT(*) FROM agent_notes WHERE user_id = 0),
		(SELECT COUNT(*) FROM agent_notes WHERE user_id > 0),
		(SELECT COUNT(*) FROM api_tokens WHERE revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)),
		(SELECT COUNT(*) FROM invite_codes)`, "9999")
	if err := row.Scan(&users, &activeUsers, &admins, &sharedNotes, &privateNotes, &activeTokens, &invites); err != nil {
		return err
	}
	fmt.Printf("使用者：%d（active %d，admin %d）\n", users, activeUsers, admins)
	fmt.Printf("筆記：共享 %d 則、私人 %d 則\n", sharedNotes, privateNotes)
	fmt.Printf("API token（有效）：%d　邀請碼（累計）：%d\n", activeTokens, invites)
	return nil
}
