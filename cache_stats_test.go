package bytes

import (
	"flag"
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
	flag.Parse()
	// 仅在普通测试模式下启用缓存统计，避免全局原子 RMW 污染多核并行基准（A20）。
	if f := flag.Lookup("test.bench"); f == nil || f.Value.String() == "" {
		onCacheHit = func() { cacheHits.Add(1) }
		onCacheMiss = func() { cacheMisses.Add(1) }
	}
	os.Exit(m.Run())
}
