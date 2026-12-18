package toolapi

import "testing"

func TestForumThreadRejectsNonPositiveID(t *testing.T) {
	a := testAPI(t)
	for _, ident := range []string{"0", "-5", "https://forum.gamer.com.tw/C.php?bsn=23805&snA=0"} {
		if _, err := a.ForumThread(ident, 0, 0); err == nil {
			t.Errorf("識別碼 %q 應回錯誤，而不是落入關鍵字搜尋", ident)
		}
	}
}
