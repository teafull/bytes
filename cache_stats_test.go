package bytes

import (
	"os"
	"sync/atomic"
	"testing"
)

// 缓存命中/未命中计数：仅存在于测试构建中，发布构建热路径零全局原子操作（R2）。
var (
	cacheHits   atomic.Int64
	cacheMisses atomic.Int64
)

func TestMain(m *testing.M) {
	onCacheHit = func() { cacheHits.Add(1) }
	onCacheMiss = func() { cacheMisses.Add(1) }
	os.Exit(m.Run())
}

// withoutCacheStats 在基准测量区间内关闭测试计数钩子，使基准精确反映发布构建
// （热路径零全局原子 RMW）的真实性能，同时不破坏与基准同跑的缓存计数单测。
func withoutCacheStats(b *testing.B) {
	b.Helper()
	oldHit, oldMiss := onCacheHit, onCacheMiss
	onCacheHit, onCacheMiss = nil, nil
	b.Cleanup(func() { onCacheHit, onCacheMiss = oldHit, oldMiss })
}
