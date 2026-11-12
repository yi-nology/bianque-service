// 知识组视图的短 TTL 缓存（批次四百四十九 A2 性能面）。
//
// # 为什么需要
//
// 组视图要扫**整个**知识目录（生产 5994 案例实测：每次 2~3s）⇒ 打开「知识组」
// 页签要等 2~3 秒，浏览器点击都可能超时（目视复核实测）。
// 而组视图的内容**变化极慢**（只有飞轮归档/提升/折叠会改它）⇒ 缓存收益极大。
//
// # 缓存键与失效
//
// 键 = 知识目录绝对路径 + **目录树指纹**（各子目录的 mtime + 条目数）。
// 指纹变了（文件增删/改名）⇒ 缓存失效重算。
//
// ⚠️ **已知边界**：**文件内容被改但文件名与目录结构不变**时，指纹不变 ⇒ 缓存
// 仍返回旧值。案例是追加式归档（内容变 = 新案例落盘 = 目录条目变 ⇒ 指纹变），
// 手册内容手改是**唯一**的漏检场景——影响面=手册标题（组标题只取案例输入段，
// 手册不进组）⇒ 对组视图**零影响**。可接受。
//
// # 显式失效
//
// 折叠（A2 写面）与提升（A3 写面）会改语料 ⇒ 调 InvalidateGroups(dir) 立即失效
// ——不让用户「折叠完立刻看到旧数据」。
//
// # 并发
//
// 用 mutex 保护；**单飞**（singleflight 语义：并发 miss 只算一次，其余等待）——
// 多个标签页同时打开组视图时不会各自扫一遍 5994 文件。
package knowledge

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// groupsCache 组视图缓存（按目录 + 指纹）。
type groupsCacheEntry struct {
	// view 缓存的组视图（调用方**只读**——共享同一份，不做深拷贝）。
	view *GroupView
	// at 写入时刻（TTL 判定）。
	at time.Time
}

// docsCacheEntry 文档清单缓存条目。
type docsCacheEntry struct {
	// docs 文档清单（updated_at 降序；调用方**只读**）。
	docs []DocEntry
	// at 写入时刻（TTL 判定）。
	at time.Time
}

// groupsFlight 单飞单元（并发 miss 共用一次计算）。
type groupsFlight struct {
	// done 计算完成信号（close 后等待方可返回）。
	done chan struct{}
	// view 组视图计算结果（close 前写入）。
	view *GroupView
	// docs 文档清单计算结果（close 前写入）。
	docs []DocEntry
}

var groupsCache struct {
	mu      sync.Mutex
	entries map[string]*groupsCacheEntry
	docs    map[string]*docsCacheEntry
	flights map[string]*groupsFlight
}

// groupsCacheTTL 缓存有效期（治理面变化慢；30 秒内陈旧无感）。
const groupsCacheTTL = 30 * time.Second

// InvalidateGroups 语料变更后显式失效组视图缓存（折叠/提升后调用）。
func InvalidateGroups(dir string) {
	if dir == "" {
		return
	}
	groupsCache.mu.Lock()
	delete(groupsCache.entries, cacheKey(dir))
	delete(groupsCache.docs, cacheKey(dir))
	groupsCache.mu.Unlock()
}

// cacheKey 缓存键 = 目录 + 目录树指纹。
//
// 指纹 = 各子目录的 mtime(秒) + 条目数（按相对路径排序后拼接）——文件增删/
// 改名会改父目录 mtime 与条目数 ⇒ 指纹变 ⇒ 失效。
func cacheKey(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return abs + "|" + treeFingerprint(abs)
}

// treeFingerprint 目录树指纹（子目录 mtime + 条目数）。
func treeFingerprint(root string) string {
	var b strings.Builder
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil //nolint:nilerr // 单目录不可读跳过
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil //nolint:nilerr // stat 失败跳过
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil //nolint:nilerr // rel 不可算跳过
		}
		entries := 0
		if des, derr := os.ReadDir(p); derr == nil {
			entries = len(des)
		}
		b.WriteString(filepath.ToSlash(rel))
		b.WriteByte(':')
		b.WriteString(strconv.FormatInt(info.ModTime().Unix(), 10))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(entries))
		b.WriteByte(';')
		return nil
	})
	return b.String()
}

// ListDocsCached 文档清单（带短 TTL 缓存 + 单飞）。
//
// 与组视图同源：语料扫描（5998 篇 = 5998 次文件读）不该每次请求都做一遍
// （实测 /knowledge/docs 全量 5.5s ⇒ 文档管理页浏览器直接崩页）。
//
// 排序：updated_at 降序（与既有 docs 端点口径一致）。
func ListDocsCached(dir string) []DocEntry {
	key := cacheKey(dir)
	groupsCache.mu.Lock()
	if e, ok := groupsCache.docs[key]; ok && time.Since(e.at) < groupsCacheTTL {
		groupsCache.mu.Unlock()
		return e.docs
	}
	if f, ok := groupsCache.flights[key]; ok {
		groupsCache.mu.Unlock()
		<-f.done
		return f.docs
	}
	f := &groupsFlight{done: make(chan struct{})}
	if groupsCache.flights == nil {
		groupsCache.flights = map[string]*groupsFlight{}
	}
	groupsCache.flights[key] = f
	groupsCache.mu.Unlock()

	docs := ListDocs(dir)
	slices.SortFunc(docs, func(a, b DocEntry) int {
		if a.UpdatedAt != b.UpdatedAt {
			return cmp.Compare(b.UpdatedAt, a.UpdatedAt)
		}
		return cmp.Compare(a.Path, b.Path)
	})

	groupsCache.mu.Lock()
	if groupsCache.docs == nil {
		groupsCache.docs = map[string]*docsCacheEntry{}
	}
	groupsCache.docs[key] = &docsCacheEntry{docs: docs, at: time.Now()}
	delete(groupsCache.flights, key)
	f.docs = docs
	close(f.done)
	groupsCache.mu.Unlock()
	return docs
}

// 命中条件：键相同（指纹未变）且未过 TTL。miss 时重算并写回。
//
// **单飞**：并发 miss 只算一次，其余等待同一结果——多标签页同时打开组视图时
// 不会各自扫一遍 5994 文件（否则 N 个标签页 = N×2~3s 的 IO 风暴）。
func GroupsOfCached(dir string, cap int) *GroupView {
	key := cacheKey(dir)
	groupsCache.mu.Lock()
	if e, ok := groupsCache.entries[key]; ok && time.Since(e.at) < groupsCacheTTL {
		groupsCache.mu.Unlock()
		return e.view
	}
	// 单飞：同一 key 的并发 miss 共用一个进行中的计算。
	if f, ok := groupsCache.flights[key]; ok {
		groupsCache.mu.Unlock()
		<-f.done
		return f.view
	}
	f := &groupsFlight{done: make(chan struct{})}
	if groupsCache.flights == nil {
		groupsCache.flights = map[string]*groupsFlight{}
	}
	groupsCache.flights[key] = f
	groupsCache.mu.Unlock()

	view := GroupsOf(dir, cap)

	groupsCache.mu.Lock()
	if groupsCache.entries == nil {
		groupsCache.entries = map[string]*groupsCacheEntry{}
	}
	groupsCache.entries[key] = &groupsCacheEntry{view: view, at: time.Now()}
	delete(groupsCache.flights, key)
	f.view = view
	close(f.done)
	groupsCache.mu.Unlock()
	return view
}
