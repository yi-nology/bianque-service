package markettool

// cache.go 单元测试（批599 B）：TTL 缓存行为矩阵。clone 经包级 cloneGit 变量
// 注入计数/失败模拟（不触网不依赖 git 二进制；t.Cleanup 还原单例态——缓存配置
// 与 clone 注入是包级状态，测试间不得泄漏）。覆盖：TTL 内复用（clone 计数=1，
// cleanup no-op）/过期重取/clone 失败回落旧缓存（可判别）/禁用回落 per-request
// （cleanup 删临时目录）/本地路径恒透传不缓存。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// staleMarkerJSON 造一份「拨旧时间」的 marker（白盒同包构造 cacheMarker）。
func staleMarkerJSON(t *testing.T, fetchedAt time.Time) []byte {
	t.Helper()
	raw, err := json.Marshal(cacheMarker{FetchedAt: fetchedAt})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// writeIndexBundle 造一个最小可读 bundle（根 index.json，至少一个包——空索引
// 会被 CatalogFromBundle 拒，与 CLI search 同口径）。version 进 generated_at 供
// 「换新内容可辨」断言。
func writeIndexBundle(t *testing.T, dir, version string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	index := `{"generated_at":"2026-11-18-` + version + `","tool":"t","packs":[` +
		`{"name":"demo-pack","version":"1.0.0","api_version":1,"path":"packs/demo-pack","experts":[],"skills":0,"changes":0,"chain":false}]}`
	if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
}

// cacheTestEnv 注入 clone 计数 stub + 缓存配置，返回计数指针；Cleanup 还原包级态。
func cacheTestEnv(t *testing.T, root string, ttl time.Duration) *int {
	t.Helper()
	count := 0
	prevClone := cloneGit
	cloneGit = func(dst, url, ref string) error {
		count++
		writeIndexBundle(t, dst, "clone"+string(rune('0'+count)))
		return nil
	}
	SetCache(root, ttl)
	t.Cleanup(func() {
		cloneGit = prevClone
		SetCache("", 0)
	})
	return &count
}

func TestFetchHubBundleCacheTTLReuse(t *testing.T) {
	root := t.TempDir()
	count := cacheTestEnv(t, root, time.Hour)
	const hub = "https://hub.example/repo.git"
	dir1, cleanup1, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	dir2, cleanup2, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("second fetch: %v", err)
	}
	if *count != 1 {
		t.Fatalf("TTL 内第二次取件应命中缓存（clone 计数=1）: %d", *count)
	}
	if dir1 != dir2 {
		t.Fatalf("两次应返回同一缓存目录: %q vs %q", dir1, dir2)
	}
	// cleanup 契约：缓存模式 no-op——调完目录还在且索引可读（绝不能把共享缓存删了）。
	cleanup1()
	cleanup2()
	if _, serr := os.Stat(filepath.Join(dir1, "index.json")); serr != nil {
		t.Fatalf("cleanup 后缓存目录必须仍在: %v", serr)
	}
	if _, cerr := CatalogFromBundle(dir1); cerr != nil {
		t.Fatalf("缓存目录应可直接读索引: %v", cerr)
	}
}

func TestFetchHubBundleCacheExpiredRefetch(t *testing.T) {
	root := t.TempDir()
	count := cacheTestEnv(t, root, time.Hour)
	const hub = "https://hub.example/repo.git"
	dir1, _, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	// 直接把 marker 拨旧（TTL 过期；白盒同包操作，不靠 sleep）。
	marker := staleMarkerJSON(t, time.Now().Add(-2*time.Hour))
	if werr := os.WriteFile(filepath.Join(dir1, cacheMarkerName), marker, 0o644); werr != nil {
		t.Fatal(werr)
	}
	dir2, cleanup, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("refetch: %v", err)
	}
	if *count != 2 {
		t.Fatalf("过期后应重取（clone 计数=2）: %d", *count)
	}
	// 原子换新的语义=路径稳定、内容换新（条目路径由键决定，rename 原地替换）；
	// 内容可辨面=clone stub 每次写不同的 generated_at。
	if dir2 != dir1 {
		t.Fatalf("条目路径应稳定（原地换新）: %q vs %q", dir2, dir1)
	}
	if idx, rerr := os.ReadFile(filepath.Join(dir2, "index.json")); rerr != nil ||
		!strings.Contains(string(idx), "clone2") {
		t.Fatalf("过期重取后内容应换新: %v %s", rerr, idx)
	}
	cleanup()
	if _, serr := os.Stat(dir2); serr != nil {
		t.Fatalf("cleanup no-op 契约（缓存模式）: %v", serr)
	}
	// 不同 ref = 不同缓存条目（键含 ref）。
	if _, _, ferr := FetchHubBundle(hub, "main"); ferr != nil {
		t.Fatalf("ref variant: %v", ferr)
	}
	if *count != 3 {
		t.Fatalf("不同 ref 应另起条目再 clone: %d", *count)
	}
}

func TestFetchHubBundleCacheCloneFailureFallsBackToStale(t *testing.T) {
	root := t.TempDir()
	count := cacheTestEnv(t, root, time.Hour)
	const hub = "https://hub.example/repo.git"
	dir1, _, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("first fetch: %v", err)
	}
	staleIndex, rerr := os.ReadFile(filepath.Join(dir1, "index.json"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	// 拨旧 marker + clone 开始失败 → 回落旧缓存（哪怕过期）+ cleanup no-op。
	marker := staleMarkerJSON(t, time.Now().Add(-2*time.Hour))
	if werr := os.WriteFile(filepath.Join(dir1, cacheMarkerName), marker, 0o644); werr != nil {
		t.Fatal(werr)
	}
	prev := cloneGit
	cloneGit = func(dst, url, ref string) error {
		*count++
		return errors.New("simulated clone failure")
	}
	defer func() { cloneGit = prev }()
	dir2, cleanup, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatalf("clone 失败且旧缓存存在应回落而非报错: %v", err)
	}
	if *count != 2 {
		t.Fatalf("应尝试过刷新（计数=2）: %d", *count)
	}
	if dir2 != dir1 {
		t.Fatalf("应回落旧缓存目录: %q vs %q", dir2, dir1)
	}
	cleanup()
	if _, serr := os.Stat(filepath.Join(dir2, "index.json")); serr != nil {
		t.Fatalf("回落目录必须完好（cleanup no-op）: %v", serr)
	}
	if idx, rerr := os.ReadFile(filepath.Join(dir2, "index.json")); rerr != nil || string(idx) != string(staleIndex) {
		t.Fatalf("回落内容应保持陈旧原样（降级可见，不伪装新鲜）")
	}
}

func TestFetchHubBundleCacheDisabledFallsBackToPerRequest(t *testing.T) {
	root := t.TempDir()
	count := cacheTestEnv(t, root, 0) // ttl=0 = 禁用
	const hub = "https://hub.example/repo.git"
	dir1, cleanup1, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatal(err)
	}
	dir2, cleanup2, err := FetchHubBundle(hub, "")
	if err != nil {
		t.Fatal(err)
	}
	if *count != 2 {
		t.Fatalf("禁用缓存应 per-request clone（计数=2）: %d", *count)
	}
	if dir1 == dir2 {
		t.Fatal("per-request 模式应各回各的临时目录")
	}
	// cleanup 契约：非缓存模式删临时目录。
	cleanup1()
	cleanup2()
	if _, serr := os.Stat(dir1); !os.IsNotExist(serr) {
		t.Fatalf("非缓存 cleanup 应删临时目录: %v", serr)
	}
	// SetCache 显式禁用（dir 空）同语义。
	SetCache("", time.Hour)
	if _, _, ferr := FetchHubBundle(hub, ""); ferr != nil {
		t.Fatal(ferr)
	}
	if *count != 3 {
		t.Fatalf("dir 空也应禁用缓存: %d", *count)
	}
}

func TestFetchHubBundleLocalPathNeverCached(t *testing.T) {
	root := t.TempDir()
	count := cacheTestEnv(t, root, time.Hour)
	local := writeFakeHub(t) // 本地目录 hub（透传语义的判定面）
	dir, cleanup, err := FetchHubBundle(local, "")
	if err != nil {
		t.Fatal(err)
	}
	if dir != local {
		t.Fatalf("本地路径应原样透传: %q", dir)
	}
	if *count != 0 {
		t.Fatalf("本地路径不得触发 clone: %d", *count)
	}
	cleanup()
	// 缓存根不得出现本地路径的条目。
	if ents, _ := os.ReadDir(root); len(ents) != 0 {
		t.Fatalf("本地路径不得进缓存: %v", ents)
	}
}
