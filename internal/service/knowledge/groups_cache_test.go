package knowledge

// 组视图缓存判据（批次四百四十九 A2 性能面）。
//
// 钉的是三件**会静默出错**的事：
//  1. 缓存不能返回**过期**数据（语料变了必须重算）——指纹变了就失效；
//  2. 写面（折叠/提升）后必须**立即**失效——不能让用户「折叠完看到旧数据」；
//  3. 并发 miss 只能算**一次**（单飞）——多标签页各扫一遍 5994 文件是 IO 风暴。

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestGroupsCacheHitAfterFirst 第二次取数命中缓存（指针相同 ⇒ 未重算）。
func TestGroupsCacheHitAfterFirst(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "重复输入")
	writeCase(t, dir, "c2.md", "重复输入")

	first := GroupsOfCached(dir, 5)
	second := GroupsOfCached(dir, 5)
	if first != second {
		t.Fatal("第二次应命中缓存（同一份视图）")
	}
	if first.TotalGroups != 1 || first.TotalCases != 2 {
		t.Fatalf("组视图内容不对: %+v", first)
	}
}

// TestGroupsCacheInvalidatedByFileAdd 新增文件 ⇒ 指纹变 ⇒ 缓存失效重算。
func TestGroupsCacheInvalidatedByFileAdd(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "重复输入")
	first := GroupsOfCached(dir, 5)
	if first.TotalGroups != 1 {
		t.Fatalf("初始应=1 组: %+v", first)
	}
	// 新增另一个输入的案例 ⇒ 组数变 2。
	writeCase(t, dir, "c2.md", "另一个输入")
	second := GroupsOfCached(dir, 5)
	if second.TotalGroups != 2 {
		t.Fatalf("新增文件后应=2 组（缓存须失效）: %+v", second)
	}
	if second == first {
		t.Fatal("指纹变了应重算（不是同一份视图）")
	}
}

// TestGroupsCacheExplicitInvalidate 写面显式失效后立即重算（不等 TTL）。
func TestGroupsCacheExplicitInvalidate(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "重复输入")
	first := GroupsOfCached(dir, 5)

	// 模拟「文件已删但目录条目数未变」的情形（指纹未变）⇒ 靠显式失效兜底。
	InvalidateGroups(dir)
	second := GroupsOfCached(dir, 5)
	if second == first {
		t.Fatal("显式失效后应重算")
	}
}

// TestGroupsCacheSingleflight 并发 miss 只算一次（单飞）。
//
// 判据做法：并发 8 个 goroutine 取同一目录的组视图，断言它们拿到**同一份**视图
// （指针相同）⇒ 只算了一次。
func TestGroupsCacheSingleflight(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 20; i++ {
		writeCase(t, dir, "c"+string(rune('a'+i))+".md", "重复输入")
	}
	InvalidateGroups(dir) // 确保是冷启动

	const n = 8
	views := make([]*GroupView, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			views[i] = GroupsOfCached(dir, 5)
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 1; i < n; i++ {
		if views[i] != views[0] {
			t.Fatal("并发 miss 应共享同一份视图（单飞）")
		}
	}
	if views[0].TotalCases != 20 {
		t.Fatalf("视图内容不对: %+v", views[0])
	}
}

// TestGroupsCacheConcurrentReadWrite 并发读写不 panic（-race 下跑）。
func TestGroupsCacheConcurrentReadWrite(t *testing.T) {
	dir := t.TempDir()
	writeCase(t, dir, "c1.md", "重复输入")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_ = GroupsOfCached(dir, 5)
				InvalidateGroups(dir)
			}
		}()
	}
	wg.Wait()
}

// TestTreeFingerprintChangesOnAdd 指纹随文件增删变化。
func TestTreeFingerprintChangesOnAdd(t *testing.T) {
	dir := t.TempDir()
	before := treeFingerprint(dir)
	if err := os.WriteFile(filepath.Join(dir, "x.md"), []byte("# x\n"), 0o644); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	after := treeFingerprint(dir)
	if before == after {
		t.Fatal("新增文件后指纹应变化")
	}
}
