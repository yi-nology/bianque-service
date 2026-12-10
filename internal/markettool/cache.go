package markettool

// cache.go hub bundle 取件 TTL 缓存（批599 B）：
//
//	背景：FetchHubBundle 每次 MkdirTemp git clone——市场浏览页每次挂载即 clone
//	（秒级慢）；管理页低频可接受但拖沓。本文件给取件加一层**目录级 TTL 缓存**：
//
//		SetCache(dir, ttl)   包级单例态；dir 空 / ttl<=0 = 禁用（缺省禁用——
//		                     「配置齐即激活须显性化」纪律：缓存是性能优化，启用=
//		                     显式配置 market.cache_ttl>0，不配则行为与批598 逐字
//		                     一致）。并发安全 sync.Mutex——管理页低频，锁内串行
//		                     clone 可接受，不引 singleflight。
//
//	缓存条目=dir/hub-<sha256(url+ref)[:12]>，自带 marker（fetched_at）。语义：
//	  - 命中（TTL 内）        → 直接用缓存目录，返回的 cleanup 为 no-op（调用方
//	    defer cleanup() 契约不变——绝不能把缓存目录删了）；
//	  - 过期/首次             → clone 到缓存根内临时目录（同文件系统，rename 原子）
//	    → 原子换新（旧条目先删）；rename 失败且目标已在 = 他进程已换新，用现目录；
//	  - clone 失败且有旧条目  → 回落旧条目（哪怕已过期）+ 日志——降级可见不伪装
//	    新鲜（条目 index.json 的 generated_at 与 marker 可辨新旧；clone 失败时
//	    「旧目录总比没有强」，但必须让人知道它旧）。
//	  - 本地路径来源恒不缓存   → 透传（沙盘/e2e 语义，与批598 逐字一致）。
//
//	已知取舍：clone 中途进程崩溃会在缓存根留 .tmp-* 残留（不影响正确性——条目名
//	恒 hub- 前缀；残留由磁盘面自理，不做 GC——YAGNI，出现实弹再加）。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/logging"
	"github.com/oekit/pkg/encoding"
)

var (
	cacheMu sync.Mutex
	// cacheDir/cacheTTL 缓存配置（SetCache 写、FetchHubBundle 读，全程持 cacheMu）。
	cacheDir string
	cacheTTL time.Duration
)

// cacheMarkerName 缓存条目内的取件时间标记（JSON；条目自描述新旧）。
const cacheMarkerName = "bq-cache-meta.json"

type cacheMarker struct {
	FetchedAt time.Time `json:"fetched_at"`
}

// SetCache 配置 bundle 取件缓存（run.go 装配一次性调用）。dir 空 / ttl<=0 = 禁用
// 缓存（FetchHubBundle 回落 per-request clone；行为与批598 一致）。
func SetCache(dir string, ttl time.Duration) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	dir = strings.TrimSpace(dir)
	if dir == "" || ttl <= 0 {
		cacheDir, cacheTTL = "", 0
		return
	}
	cacheDir, cacheTTL = dir, ttl
}

// fetchViaCache 缓存启用时的取件（调用方已持 cacheMu——取件全程串行，管理页
// 低频可接受）。返回的 cleanup 恒为 no-op：缓存模式拿到的目录是共享资产，
// 调用方 defer cleanup() 不得删除它。
func fetchViaCache(url, ref, root string, ttl time.Duration) (string, func(), error) {
	entry := filepath.Join(root, "hub-"+cacheKey(url, ref))
	if fresh := cacheEntryFresh(entry, ttl); fresh {
		return entry, func() {}, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", nil, err
	}
	// clone 落缓存根内临时目录（与条目同文件系统，rename 才是原子换新；
	// 跨设备 rename 会 EXDEV 失败，落 /tmp 就有这个坑）。
	tmp := filepath.Join(root, fmt.Sprintf(".tmp-%d", time.Now().UnixNano()))
	if err := cloneGit(tmp, url, ref); err != nil {
		os.RemoveAll(tmp)
		// clone 失败且旧条目存在（哪怕已过期）→ 回落 + 留痕：降级可见不伪装新鲜。
		if info, serr := os.Stat(entry); serr == nil && info.IsDir() {
			logging.For("markettool").Warnf("hub bundle 缓存刷新失败，回落陈旧缓存 dir=%s"+
				"（条目 index.json 的 generated_at 可辨新旧；源不可达时旧目录总比没有强）: %v", entry, err)
			return entry, func() {}, nil
		}
		return "", nil, err
	}
	if err := writeCacheMarker(tmp); err != nil {
		os.RemoveAll(tmp)
		return "", nil, ekiterrors.Wrap(err, "缓存标记写入失败")
	}
	// 原子换新：旧条目先删，rename 同 fs 原子。rename 失败且目标已在 = 多进程
	// 并发下他进程已换新 → 直接用现目录（谁新用谁，不再比 marker）。
	_ = os.RemoveAll(entry)
	if err := os.Rename(tmp, entry); err != nil {
		os.RemoveAll(tmp)
		if info, serr := os.Stat(entry); serr == nil && info.IsDir() {
			return entry, func() {}, nil
		}
		return "", nil, ekiterrors.Wrap(err, "缓存目录换新失败")
	}
	return entry, func() {}, nil
}

// cacheEntryFresh 条目是否在 TTL 内（marker 缺失/损坏/无时间 = 不新鲜——重取）。
func cacheEntryFresh(entry string, ttl time.Duration) bool {
	raw, err := os.ReadFile(filepath.Join(entry, cacheMarkerName))
	if err != nil {
		return false
	}
	var m cacheMarker
	if err := json.Unmarshal(raw, &m); err != nil || m.FetchedAt.IsZero() {
		return false
	}
	return time.Since(m.FetchedAt) < ttl
}

// writeCacheMarker 落取件时间标记（clone 后、rename 前写进临时目录——条目自带
// marker，原子换新后无需补写）。
func writeCacheMarker(dir string) error {
	raw, err := json.Marshal(cacheMarker{FetchedAt: time.Now()})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, cacheMarkerName), raw, 0o644)
}

// cacheKey 缓存条目键：sha256(url \x00 ref) 前 12 位（\x00 分隔防 url/ref 拼接
// 歧义——缓存键最坏情况是两来源共享条目，加分隔符让这层歧义在结构上不存在）。
func cacheKey(url, ref string) string {
	return encoding.Sha256Hex([]byte(url + "\x00" + ref))[:12]
}
