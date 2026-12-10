package markettool

// hub_export.go 服务面导出层（批598 A 段，市场后端）：
//
//	bq-markettool CLI 的 hub 取数面（resolveBundle/loadHubIndex/索引条目）一直
//	包内私有——平台服务层（internal/service/plugin）做市场浏览/安装时需要同一套
//	事实源，但 service→markettool 方向上不能翻 CLI 的 fmt.Printf 人类面，也不能
//	让服务层复刻第二份 clone/索引逻辑。本文件把服务面需要的三个动作收口为导出
//	函数：FetchHubBundle（取 bundle）/CatalogFromBundle（读索引）/PreparePackFromHub
//	（按名备好一个包的 staging 目录，含 provenance 落账）。
//
//	依赖方向（docs/architecture-policy.yaml 批598 注）：service → markettool；
//	markettool 只引 fsutil/procx 等，不引 service（原 CopyDir 反向边已下沉消除）。
//
//	错误判别：索引缺失/损坏 = ErrHubIndexUnavailable；索引在而无此包 =
//	ErrPackNotFound（errors.Is 判别；文案面向人，码面向调用方）。

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"
)

// DefaultHubURL 官方 hub 仓缺省来源（conf market.hub_url 空=用它；与 CLI --url
// 缺省同一常量单源）。常量在 discover.go，此处只做导出名。
const DefaultHubURL = defaultHubURL

// 可判别错误（消费方 errors.Is；文案面向人）。
var (
	// ErrHubIndexUnavailable bundle 根缺 index.json 或解析失败（hub 侧重跑
	// `bq-markettool index-gen` 后提交；对账由 hub CI checkIndex 兜底）。
	ErrHubIndexUnavailable = errors.New("hub 索引不可用")
	// ErrPackNotFound 索引在而请求的包名不在其中（本地自建包/已下架/名字拼错）。
	ErrPackNotFound = errors.New("hub 索引无此包")
)

// CatalogEntry hub 索引条目的导出形态（= index-gen 写进 index.json packs[] 的
// 机器可读面；service 层市场浏览与商店卡直接消费）。
type CatalogEntry struct {
	Name        string   `json:"name"`
	Version     string   `json:"version,omitempty"`
	APIVersion  int      `json:"api_version"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`    // 仓内相对路径（packs/<name>）
	Experts     []string `json:"experts"` // 专家目录名（恒非 nil，便于 JSON 面）
	Skills      int      `json:"skills"`  // 技能条目数
	Changes     int      `json:"changes"` // 变更块数
	Chain       bool     `json:"chain"`   // 自带诊断链（chain.yaml）
	// RequiresCredentials 包声明凭证类型清单（批601：「需凭证」徽标数据面）。
	RequiresCredentials []string `json:"requires_credentials,omitempty"`
	// UserConfig 包声明 user_config 项数（批601：「可配置」徽标数据面；0=未声明）。
	UserConfig int `json:"user_config,omitempty"`
}

// FetchHubBundle 取 hub bundle：本地路径直接透传（不 clone、不进缓存——沙盘/e2e
// 语义）；URL 走 git 浅克隆。缓存禁用（缺省，SetCache 未启用）= 每次克隆到临时
// 目录，调用方负责 cleanup()（RemoveAll）。缓存启用 = TTL 内直接用缓存目录，
// cleanup 为 no-op（缓存模式拿到的目录是共享资产；调用方 defer cleanup() 契约
// 两种模式下都安全——no-op 或删临时目录）。语义细节见 cache.go 头注。
//
// 白名单 env 语义（批次五百零一）：clone 子进程经 procx.ChildEnv 只继承
// PATH/HOME/代理/CA 与 SSH_AUTH_SOCK/GIT_SSH_COMMAND/GIT_CONFIG_GLOBAL（私仓
// SSH 取件必需）——宿主其余变量（BQ_* 凭证、内部配置）不进 git 子进程。
func FetchHubBundle(url, ref string) (dir string, cleanup func(), err error) {
	if _, err := os.Stat(url); err == nil {
		return url, func() {}, nil
	}
	if !strings.Contains(url, "://") && !strings.HasPrefix(url, "git@") {
		return "", nil, ekiterrors.Newf("--url 既不是存在的本地路径也不是 URL：%q", url)
	}
	cacheMu.Lock()
	root, ttl := cacheDir, cacheTTL
	if root == "" || ttl <= 0 {
		cacheMu.Unlock()
		return resolveBundle(url, ref) // 缓存禁用：per-request，行为与批598 一致
	}
	defer cacheMu.Unlock()
	return fetchViaCache(url, ref, root, ttl)
}

// CatalogFromBundle 读 bundle 根 index.json 的包清单（检索面唯一事实源；hub CI
// checkIndex 对账保真）。缺失/损坏 → ErrHubIndexUnavailable；空索引 → error
// （与 CLI search 同口径：不现场扫描降级）。返回按包名排序的稳定展示序。
func CatalogFromBundle(bundle string) ([]CatalogEntry, error) {
	entries, err := hubEntries(bundle)
	if err != nil {
		return nil, err
	}
	out := make([]CatalogEntry, 0, len(entries))
	for _, e := range entries {
		experts := e.Experts
		if experts == nil {
			experts = []string{}
		}
		out = append(out, CatalogEntry{
			Name: e.Name, Version: e.Version, APIVersion: e.APIVersion,
			Description: e.Description, Path: e.Path,
			Experts: experts, Skills: e.Skills, Changes: e.Changes, Chain: e.Chain,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// HubGeneratedAt index.json 的 generated_at（展示面；索引缺失/解析失败=空串，
// 不阻塞浏览主流程）。
func HubGeneratedAt(bundle string) string {
	idx, err := loadHubIndex(bundle)
	if err != nil {
		return ""
	}
	return idx.GeneratedAt
}

// PreparePackFromHub 按名备好一个 hub 包的安装 staging：
//
//	取 bundle → 索引查包（ErrPackNotFound 可判别）→ 拷贝包目录到临时 staging
//	→ provenance 落账（base_url/pack/pack_version/resolved_ref/resolved_commit
//	/generated_at——装机来源审计与 outdated 对照的事实源）。
//
// 返回 staging 包目录（顶层即 pack.yaml；服务层 Install 的 stagePack 直接吃）与
// cleanup（清 staging + bundle 两层临时目录；本地路径 bundle 的 cleanup=no-op）。
// commit 取自 bundle 的 git HEAD（本地目录/非 git 来源读不到=留空，provenance
// 删键不留残值——换来源重装时旧账不失实）。
func PreparePackFromHub(url, ref, packName string) (staging string, cleanup func(), err error) {
	packName = strings.TrimSpace(packName)
	if packName == "" {
		return "", nil, ekiterrors.New("包名必填")
	}
	bundle, bundleCleanup, err := resolveBundle(url, ref)
	if err != nil {
		return "", nil, err
	}
	fail := func(e error) (string, func(), error) {
		bundleCleanup()
		return "", nil, e
	}
	idx, ierr := loadHubIndex(bundle)
	if ierr != nil {
		return fail(fmt.Errorf("%w: %w（确认 hub 仓根有 index.json，缺失时 hub 侧 `bq-markettool index-gen` 生成后提交）", ErrHubIndexUnavailable, ierr))
	}
	var entry *hubIndexEntry
	for i := range idx.Packs {
		if idx.Packs[i].Name == packName {
			entry = &idx.Packs[i]
			break
		}
	}
	if entry == nil {
		return fail(fmt.Errorf("%w: %s（hub 共登记 %d 包；本地自建包与已下架包不在市场目录）", ErrPackNotFound, packName, len(idx.Packs)))
	}
	packDir, perr := resolveIndexedPackDir(bundle, entry.Path)
	if perr != nil {
		return fail(perr)
	}
	tmp, terr := os.MkdirTemp("", "bq-hubpack-*")
	if terr != nil {
		return fail(terr)
	}
	staged := filepath.Join(tmp, "pack")
	if cerr := copyTree(packDir, staged); cerr != nil {
		_ = os.RemoveAll(tmp)
		return fail(cerr)
	}
	commit := gitHead(bundle) // 浅克隆/本地 git 仓均可；读不到=留空
	if aerr := enrichProvenance(staged, url, ref, commit, entry.Name, entry.Version); aerr != nil {
		_ = os.RemoveAll(tmp)
		return fail(aerr)
	}
	return staged, func() {
		_ = os.RemoveAll(tmp)
		bundleCleanup()
	}, nil
}

// resolveIndexedPackDir 把索引条目的仓内相对路径解析为 bundle 内绝对路径，
// 并拦越界（索引是数据面，路径字段不得把取件点带出 bundle——zip-slip 同款防线）。
func resolveIndexedPackDir(bundle, relPath string) (string, error) {
	full := filepath.Join(bundle, filepath.FromSlash(relPath))
	if rel, err := filepath.Rel(bundle, full); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ekiterrors.Newf("索引路径非法（越出 bundle）: %s", relPath)
	}
	if !fileExists(filepath.Join(full, "pack.yaml")) {
		return "", ekiterrors.Newf("包目录 %s 缺 pack.yaml（索引与仓漂移；hub 侧重跑 `bq-markettool index-gen` 后提交）", relPath)
	}
	return full, nil
}
