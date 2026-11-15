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
// 存储/过期/单飞三件全部走上游单源（批次五百七十收编，本文件只剩「键怎么算」与
// 「载入怎么算」两件本仓自己的事）：
//
//   - **TTL 存储** = oekit/pkg/cache.LocalCache（带后台清扫、世代守卫——回源途中被
//     Del 的键不会把旧值回填回来）；
//   - **单飞** = oekit/concurrency/singleflight.Flight（并发 miss 只算一次，其余等
//     同一结果；多个标签页同时打开组视图不会各自扫一遍 5994 文件）。
//
// ⚠️ 两个面**各有各的 Flight**：视图与文档清单此前共用一个 flights map（同一个键），
// 于是「文档清单在算」时进来的组视图请求会等到一个**只写了 docs 的** flight 上，
// 拿到 nil view（反之亦然）——现在按面分实例，结构上不可能串。
package knowledge

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oekit/concurrency/singleflight"
	"github.com/oekit/pkg/cache"
)

// groupsCacheTTL 缓存有效期（治理面变化慢；30 秒内陈旧无感）。
const groupsCacheTTL = 30 * time.Second

// 两个面的缓存与单飞各自独立（键空间可以共用——键里已含目录指纹；面靠实例区分）。
var (
	groupsViewCache  = cache.NewLocalCache[GroupView](cache.LocalConfig[GroupView]{TTL: groupsCacheTTL})
	groupsDocsCache  = cache.NewLocalCache[[]DocEntry](cache.LocalConfig[[]DocEntry]{TTL: groupsCacheTTL})
	groupsViewFlight = singleflight.New[*GroupView]()
	groupsDocsFlight = singleflight.New[[]DocEntry]()
)

// InvalidateGroups 语料变更后显式失效组视图缓存（折叠/提升后调用）。
func InvalidateGroups(dir string) {
	if dir == "" {
		return
	}
	ctx := context.Background()
	key := cacheKey(dir)
	_ = groupsViewCache.Del(ctx, key)
	_ = groupsDocsCache.Del(ctx, key)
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
	ctx := context.Background()
	key := cacheKey(dir)
	if v, _ := groupsDocsCache.Get(ctx, key); v != nil {
		return *v
	}
	docs, err := groupsDocsFlight.Do(ctx, key, func(context.Context) ([]DocEntry, error) {
		d := ListDocs(dir)
		sort.Slice(d, func(i, j int) bool {
			if d[i].UpdatedAt != d[j].UpdatedAt {
				return d[i].UpdatedAt > d[j].UpdatedAt
			}
			return d[i].Path < d[j].Path
		})
		_ = groupsDocsCache.Set(ctx, key, &d) // best-effort 回填
		return d, nil
	})
	if err != nil { // 载入函数不产错；防御性返回空清单（不让单飞错误形态打断页面）
		return nil
	}
	return docs
}

// GroupsOfCached 组视图（带短 TTL 缓存 + 单飞）。
//
// 命中条件：键相同（指纹未变）且未过 TTL。miss 时重算并写回。
//
// **单飞**：并发 miss 只算一次，其余等待同一结果——多标签页同时打开组视图时
// 不会各自扫一遍 5994 文件（否则 N 个标签页 = N×2~3s 的 IO 风暴）。
func GroupsOfCached(dir string, cap int) *GroupView {
	ctx := context.Background()
	key := cacheKey(dir)
	if v, _ := groupsViewCache.Get(ctx, key); v != nil {
		return v
	}
	view, err := groupsViewFlight.Do(ctx, key, func(context.Context) (*GroupView, error) {
		v := GroupsOf(dir, cap)
		_ = groupsViewCache.Set(ctx, key, v) // best-effort 回填
		return v, nil
	})
	if err != nil { // 载入函数不产错；防御性降级由调用方按 nil 处理
		return nil
	}
	return view
}
