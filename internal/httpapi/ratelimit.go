package httpapi

import (
	"sync"
	"time"
)

// Limiter 是依 key 分桶的 token bucket 限流器（per-user／per-IP／未認證請求共用）。
type Limiter struct {
	mu  sync.Mutex
	m   map[string]*tokenBucket
	now func() time.Time
}

type tokenBucket struct {
	tokens float64
	last   time.Time
}

// NewLimiter 建立限流器；now 為 nil 時使用 time.Now。
func NewLimiter(now func() time.Time) *Limiter {
	if now == nil {
		now = time.Now
	}
	return &Limiter{m: map[string]*tokenBucket{}, now: now}
}

// Allow 判斷 key 是否可再消耗一個 token；rate 為每秒回填量、burst 為桶容量。
// 非正值時以 (2, 20) 作為保守預設。
func (l *Limiter) Allow(key string, rate, burst float64) bool {
	if rate <= 0 || burst <= 0 {
		rate, burst = 2, 20
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.m[key]
	if b == nil {
		b = &tokenBucket{tokens: burst, last: now}
		l.m[key] = b
	}
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens += elapsed * rate
		if b.tokens > burst {
			b.tokens = burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	l.cleanupLocked(now)
	return true
}

// cleanupLocked 在桶數量過多時丟棄閒置 10 分鐘以上的桶，避免 map 無限成長。
func (l *Limiter) cleanupLocked(now time.Time) {
	if len(l.m) <= 10000 {
		return
	}
	for k, b := range l.m {
		if now.Sub(b.last) > 10*time.Minute {
			delete(l.m, k)
		}
	}
}

// FailWindow 是滑動視窗的失敗計數器（登入失敗次數限制用）。
// 與 Limiter 不同：只在失敗時 Note，成功不消耗額度。
type FailWindow struct {
	mu  sync.Mutex
	m   map[string][]time.Time
	now func() time.Time
}

// NewFailWindow 建立失敗計數器；now 為 nil 時使用 time.Now。
func NewFailWindow(now func() time.Time) *FailWindow {
	if now == nil {
		now = time.Now
	}
	return &FailWindow{m: map[string][]time.Time{}, now: now}
}

// Blocked 回報 key 在 window 內是否已達 limit 次失敗。
func (f *FailWindow) Blocked(key string, limit int, window time.Duration) bool {
	if limit <= 0 {
		return false
	}
	now := f.now()
	cutoff := now.Add(-window)
	f.mu.Lock()
	defer f.mu.Unlock()
	ts := f.m[key]
	i := 0
	for i < len(ts) && ts[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		ts = append([]time.Time(nil), ts[i:]...)
	}
	f.m[key] = ts
	if len(f.m) > 10000 {
		for k, v := range f.m {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > window {
				delete(f.m, k)
			}
		}
	}
	return len(ts) >= limit
}

// Note 記錄一次失敗。
func (f *FailWindow) Note(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.m[key] = append(f.m[key], f.now())
}
