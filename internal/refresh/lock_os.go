package refresh

import "errors"

var (
	// errLockBusy 表示鎖檔正由另一個持有者占用。
	errLockBusy = errors.New("鎖檔被其他行程持有")
	// errLockRetry 表示取得鎖後發現鎖檔已被替換或移除，需要重試。
	errLockRetry = errors.New("鎖檔已變動，請重試")
)
