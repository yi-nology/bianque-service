package markettool

// index.go hub 索引与检索面（批次一百三十九，行业对标 G2 发现面/G5 更新面的客户端侧）：
//
//	index-gen  扫 hub packs/ 生成仓根 index.json 机器可读索引（对标 Claude Code
//	           marketplace.json：name/version/experts/description 一次可查，不必翻仓）；
//	           hub validator 对账门禁（checkIndex）保证索引与 packs/ 不漂移；
//	search    关键词检索 hub 包（索引为唯一事实源，hub CI checkIndex 对账保真）；
//	info      单包详情（专家闭包摘要/技能/变更块/链/凭证前提——装机前发现面）；
//	outdated  已装包 vs hub 远端版本对照（--api 读登记面 / --dest 扫落盘目录），
//	           对标 npm outdated；install 侧版本落账（provenance resolved_ref/commit）
//	           让本地行带「装的是哪个 commit」。
//
// install 正确性不依赖索引（仍现场扫目录）——索引是发现/检索优化，漂移只损检索
// 不损安装；对账由 hub CI 兜底。

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/pkg/stringx"
	"gopkg.in/yaml.v3"
)

// hubIndexEntry 索引条目（index.json packs[] 元素；info/search/outdated 共用）。
type hubIndexEntry struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	APIVersion  int      `json:"api_version"`
	Description string   `json:"description,omitempty"`
	Path        string   `json:"path"`    // 仓内相对路径（packs/<name>）
	Experts     []string `json:"experts"` // 专家目录名（--expert 取值口径）
	Skills      int      `json:"skills"`  // 技能条目数（文件或目录）
	Changes     int      `json:"changes"` // 变更块数
	Chain       bool     `json:"chain"`   // 自带诊断链（chain.yaml）
	// RequiresCredentials 包声明凭证类型清单（批601：市场卡片「需凭证」徽标数据面；
	// 警告级声明，词表与 pack.yaml requires_credentials 同源）。
	RequiresCredentials []string `json:"requires_credentials,omitempty"`
	// UserConfig 包声明 user_config 项数（批601：市场卡片「可配置」徽标数据面；
	// 0=未声明；声明合法性由 hub validator 与平台装载期双重把关，索引只计数）。
	UserConfig int `json:"user_config,omitempty"`
}

// hubIndex index.json 顶层结构。
type hubIndex struct {
	GeneratedAt string          `json:"generated_at"`
	Tool        string          `json:"tool"`
	Packs       []hubIndexEntry `json:"packs"`
}

const indexToolName = "bq-markettool index-gen"

// readPackManifest 读 pack.yaml 的索引面字段（name/version/api_version/description +
// 批601：requires_credentials 清单与 user_config 声明计数——市场卡片徽标数据面）。
func readPackManifest(packDir string) (hubIndexEntry, error) {
	raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml"))
	if err != nil {
		return hubIndexEntry{}, err
	}
	var m struct {
		Name        string `yaml:"name"`
		Version     string `yaml:"version"`
		APIVersion  int    `yaml:"api_version"`
		Description string `yaml:"description"`
		// RequiresCredentials 凭证类型清单（警告级声明，词表同 pack.yaml 原文）。
		RequiresCredentials []string `yaml:"requires_credentials"`
		// UserConfig 只计数不展开（声明合法性=hub validator 与平台装载期双重把关）。
		UserConfig []map[string]any `yaml:"user_config"`
	}
	if err := yaml.Unmarshal(raw, &m); err != nil {
		return hubIndexEntry{}, ekiterrors.Wrap(err, "pack.yaml 解析")
	}
	if m.Name == "" {
		m.Name = filepath.Base(packDir)
	}
	return hubIndexEntry{
		Name: m.Name, Version: m.Version, APIVersion: m.APIVersion, Description: m.Description,
		RequiresCredentials: m.RequiresCredentials, UserConfig: len(m.UserConfig),
	}, nil
}

// countSkills 技能条目计数：skills/ 下直接子项（.md/.yaml 文件或目录均计——hub 实仓
// 两种形态并存：目录+SKILL.md 与平铺 yaml）。
func countSkills(packDir string) int {
	entries, err := os.ReadDir(filepath.Join(packDir, "skills"))
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".md") || strings.HasSuffix(e.Name(), ".yaml") {
			n++
		}
	}
	return n
}

// scanPackEntry 全量索引一个包：manifest + 专家枚举 + 计数。包级问题（坏 agent.yaml
// 等）不致命——记入返回 notes，索引仍收录该包（安装期与 validator 会硬拦）。
func scanPackEntry(packDir, relPath string) (hubIndexEntry, []string) {
	var notes []string
	entry, err := readPackManifest(packDir)
	if err != nil {
		return hubIndexEntry{}, []string{fmt.Sprintf("跳过 %s：%v", relPath, err)}
	}
	entry.Path = relPath
	if experts, err := packExperts(packDir); err == nil {
		for _, e := range experts {
			entry.Experts = append(entry.Experts, e.Dir)
		}
	} else {
		notes = append(notes, fmt.Sprintf("包 %s 专家枚举失败：%v", entry.Name, err))
	}
	entry.Skills = countSkills(packDir)
	if entries, err := os.ReadDir(filepath.Join(packDir, "changes")); err == nil {
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".yaml") {
				entry.Changes++
			}
		}
	}
	entry.Chain = fileExists(filepath.Join(packDir, "chain.yaml"))
	return entry, notes
}

// scanHubPacks 现场扫描 bundle 内全部包（packs/ 子目录 + 顶层，与 findPackDir 同
// 发现口径，另排除 _/. 前缀）。索引缺失或漂移时的降级事实源。
func scanHubPacks(bundle string) ([]hubIndexEntry, []string) {
	var entries []hubIndexEntry
	var notes []string
	seen := map[string]bool{}
	for _, sub := range []string{filepath.Join(bundle, "packs"), bundle} {
		dirs, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, d := range dirs {
			if !d.IsDir() || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") || seen[d.Name()] {
				continue
			}
			packDir := filepath.Join(sub, d.Name())
			if !fileExists(filepath.Join(packDir, "pack.yaml")) {
				continue
			}
			seen[d.Name()] = true
			rel, err := filepath.Rel(bundle, packDir)
			if err != nil {
				rel = d.Name()
			}
			if e, ns := scanPackEntry(packDir, filepath.ToSlash(rel)); len(ns) == 0 {
				entries = append(entries, e)
			} else {
				notes = append(notes, ns...)
			}
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, notes
}

// loadHubIndex 读 bundle 根 index.json；缺失返回 os.IsNotExist 语义 error，
// 解析失败也返回 error（调用方自行决定降级）。
func loadHubIndex(bundle string) (hubIndex, error) {
	raw, err := os.ReadFile(filepath.Join(bundle, "index.json"))
	if err != nil {
		return hubIndex{}, err
	}
	var idx hubIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return hubIndex{}, ekiterrors.Wrap(err, "index.json 解析")
	}
	return idx, nil
}

// hubEntries 取 bundle 包清单（检索面）：索引为唯一事实源（hub CI checkIndex 对账
// 保证可信）；缺失/损坏/空索引即报错——索引已随批次一百三十九成为 hub 仓常驻件，
// 不再现场扫描降级。
func hubEntries(bundle string) ([]hubIndexEntry, error) {
	idx, err := loadHubIndex(bundle)
	if err != nil {
		return nil, fmt.Errorf("%w: %w（确认 hub 仓根有 index.json，缺失时 hub 侧 `bq-markettool index-gen` 生成后提交）", ErrHubIndexUnavailable, err)
	}
	if len(idx.Packs) == 0 {
		return nil, ekiterrors.New("hub 索引为空（hub 侧重跑 `bq-markettool index-gen` 后提交）")
	}
	return idx.Packs, nil
}

func cmdIndexGen(args []string) error {
	fs := flag.NewFlagSet("index-gen", flag.ExitOnError)
	hub := fs.String("hub", "", "bianque-hub 仓根目录（含 packs/）")
	fs.Parse(args)
	if *hub == "" {
		return ekiterrors.New("--hub 必填（hub 仓根目录）")
	}
	packsDir := filepath.Join(*hub, "packs")
	if !fileExists(packsDir) {
		return ekiterrors.Newf("%s 不存在（--hub 应指向含 packs/ 的仓根）", packsDir)
	}
	dirs, err := os.ReadDir(packsDir)
	if err != nil {
		return err
	}
	idx := hubIndex{GeneratedAt: time.Now().Format("2006-01-02"), Tool: indexToolName}
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(d.Name(), "_") {
			continue
		}
		packDir := filepath.Join(packsDir, d.Name())
		if !fileExists(filepath.Join(packDir, "pack.yaml")) {
			continue
		}
		e, notes := scanPackEntry(packDir, "packs/"+d.Name())
		for _, n := range notes {
			fmt.Println("注意:", n)
		}
		if e.Name != "" {
			idx.Packs = append(idx.Packs, e)
		}
	}
	if len(idx.Packs) == 0 {
		return ekiterrors.Newf("%s 下未发现任何包（缺 pack.yaml）", packsDir)
	}
	sort.Slice(idx.Packs, func(i, j int) bool { return idx.Packs[i].Name < idx.Packs[j].Name })
	out, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(*hub, "index.json")
	if err := os.WriteFile(target, append(out, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("已生成 %s（%d 包）。\n提交进 hub 仓后：search/info 走索引；validator 对账门禁校验其与 packs/ 一致；\noutdated 的远端版本仍以 pack.yaml 现扫为准（索引漂移不误报落后度）。\n", target, len(idx.Packs))
	return nil
}

// ── --json 面 payload 形态（schema 版本化；消费方=脚本/智能体）──

type searchPayload struct {
	Schema   int             `json:"schema"`
	Hub      string          `json:"hub"`
	Keywords []string        `json:"keywords,omitempty"`
	Results  []hubIndexEntry `json:"results"`
}

type infoPayload struct {
	Schema      int             `json:"schema"`
	Hub         string          `json:"hub"`
	Path        string          `json:"path"`
	Pack        hubIndexEntry   `json:"pack"`
	Credentials []string        `json:"requires_credentials,omitempty"`
	Notes       []string        `json:"notes,omitempty"` // 扫描警告（人类面「注意:」行；机器面不丢信号）
	Experts     []expertSummary `json:"experts"`
}

type outdatedPayload struct {
	Schema int           `json:"schema"`
	Hub    string        `json:"hub"`
	Head   string        `json:"head,omitempty"`
	Rows   []outdatedRow `json:"rows"`
}

func cmdSearch(args []string) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("hub 来源：git URL 或本地路径；缺省=官方 hub（%s，%s 可覆盖）", defaultHubURL, envHubURL))
	ref := fs.String("ref", "", "git 分支/标签（缺省=远端默认分支）")
	jsonOut := fs.Bool("json", false, "机器可读输出（schema 版本化 JSON；人类提示全静默）")
	// 关键词从尾随位置参取：search k8s——flag.Parse 在首个非 flag 处停，前导位置参天然落进 Args。
	fs.Parse(args)
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault && !*jsonOut {
		fmt.Printf("未指定 --url：检索官方 hub 缺省来源 %s\n", hubURL)
	}
	keywords := []string{}
	for _, kw := range fs.Args() {
		if kw = strings.TrimSpace(kw); kw != "" {
			keywords = append(keywords, strings.ToLower(kw))
		}
	}
	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	entries, err := hubEntries(bundle)
	if err != nil {
		return err
	}
	matched := make([]hubIndexEntry, 0, len(entries))
	for _, e := range entries {
		if matchEntry(e, keywords) {
			matched = append(matched, e)
		}
	}
	if *jsonOut {
		return emitJSON(searchPayload{Schema: jsonSchema, Hub: hubURL, Keywords: keywords, Results: notNil(matched)})
	}
	if len(matched) == 0 {
		fmt.Printf("无匹配包（共 %d 包，关键词 %v）。\n", len(entries), keywords)
		return nil
	}
	fmt.Printf("%-14s %-8s %-4s %-7s %s\n", "包", "版本", "API", "专家数", "说明")
	for _, e := range matched {
		fmt.Printf("%-14s %-8s %-4d %-7d %s\n", e.Name, orDash(e.Version), e.APIVersion, len(e.Experts), stringx.TruncEllipsis(strings.TrimSpace(e.Description), 60))
	}
	return nil
}

// matchEntry 关键词 AND 语义，命中面=名字/说明/专家目录（大小写不敏感子串）。
func matchEntry(e hubIndexEntry, keywords []string) bool {
	for _, kw := range keywords {
		hay := strings.ToLower(e.Name + " " + e.Description + " " + strings.Join(e.Experts, " "))
		if !strings.Contains(hay, kw) {
			return false
		}
	}
	return true
}

func cmdInfo(args []string) error {
	names, rest := splitPositionalNames(args)
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("hub 来源：git URL 或本地路径；缺省=官方 hub（%s）", defaultHubURL))
	pack := fs.String("pack", "", "包名（可等价位置参：info k8s-ops）")
	ref := fs.String("ref", "", "git 分支/标签")
	jsonOut := fs.Bool("json", false, "机器可读输出（schema 版本化 JSON；人类提示全静默）")
	fs.Parse(rest)
	solo, err := singlePositional(names, fs.Args())
	if err != nil {
		return err
	}
	packName, err := mergePackName(*pack, solo)
	if err != nil {
		return err
	}
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault && !*jsonOut {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s\n", hubURL)
	}
	if packName == "" {
		return ekiterrors.New("包名必填（位置参或 --pack，如 info k8s-ops；--url 缺省走官方 hub 后可整仓检索 search）")
	}
	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	packDir, err := findPackDir(bundle, packName)
	if err != nil {
		return err
	}
	entry, notes := scanPackEntry(packDir, "")
	if entry.Name == "" {
		return ekiterrors.Newf("包 %s 清单读取失败", packName)
	}
	experts, err := packExperts(packDir)
	if err != nil {
		return ekiterrors.Wrap(err, "专家枚举")
	}
	var creds []string
	if raw, err := os.ReadFile(filepath.Join(packDir, "pack.yaml")); err == nil {
		var m struct {
			RequiresCredentials []string `yaml:"requires_credentials"`
		}
		if yaml.Unmarshal(raw, &m) == nil {
			creds = m.RequiresCredentials
		}
	}
	if *jsonOut {
		return emitJSON(infoPayload{Schema: jsonSchema, Hub: hubURL, Path: packDir,
			Pack: entry, Credentials: creds, Notes: notes, Experts: notNil(experts)})
	}
	for _, n := range notes {
		fmt.Println("注意:", n)
	}
	fmt.Printf("包 %s @ %s\n  版本 %s（api_version %d）\n", entry.Name, packDir, orDash(entry.Version), entry.APIVersion)
	if entry.Description != "" {
		fmt.Printf("  说明：%s\n", entry.Description)
	}
	fmt.Printf("  构成：%d 专家 / %d 技能 / %d 变更块 / 链=%v\n", len(entry.Experts), entry.Skills, entry.Changes, entry.Chain)
	if len(creds) > 0 {
		fmt.Printf("  凭证前提：%s（实例缺失=警告不阻塞）\n", strings.Join(creds, ", "))
	}
	if len(experts) > 0 {
		fmt.Println("  专家：")
		for _, e := range experts {
			state := "可独立安装"
			if e.InstallErr != "" {
				state = "不可独立安装（" + e.InstallErr + "）"
			}
			fmt.Printf("    %-24s %-12s 技能%d %s\n", e.Dir, e.Kind, len(e.Skills), state)
		}
		fmt.Println("  安装：--expert <目录名> 逐个（与整包互斥）；--expert-all 全量")
	}
	return nil
}

// outdatedRow outdated 单行结果。
type outdatedRow struct {
	Plugin   string `json:"plugin"`           // 登记名（迷你包为 <包>.<专家>）
	Source   string `json:"source,omitempty"` // core|market（--api 模式；--dest 为空）
	Local    string `json:"local"`
	Remote   string `json:"remote"`
	RefPack  string `json:"ref_pack,omitempty"` // 迷你包派生源包名（血缘；整包为空）
	Note     string `json:"note"`               // 状态说明
	UpToDate bool   `json:"up_to_date"`
}

func cmdOutdated(args []string) error {
	fs := flag.NewFlagSet("outdated", flag.ExitOnError)
	srcURL := fs.String("url", "", fmt.Sprintf("hub 来源：git URL 或本地路径；缺省=官方 hub（%s，%s 可覆盖）", defaultHubURL, envHubURL))
	ref := fs.String("ref", "", "git 分支/标签")
	api := fs.String("api", "", fmt.Sprintf("扁鹊实例基址（读插件登记面为本地面）；--api/--dest 皆缺省时自动探测本机 %s", defaultAPIBase))
	token := fs.String("token", "", "API Bearer token（缺省回落 "+envToken+"）")
	user := fs.String("user", "", "API 登录用户名（缺省回落 "+envUser+"）")
	pass := fs.String("pass", "", "API 登录口令（缺省回落 "+envPass+"）")
	dest := fs.String("dest", "", "experts 目录路径（落盘模式为本地面）")
	jsonOut := fs.Bool("json", false, "机器可读输出（schema 版本化 JSON；人类提示全静默）")
	fs.Parse(args)
	hubURL, usedDefault := resolveHubURL(*srcURL)
	if usedDefault && !*jsonOut {
		fmt.Printf("未指定 --url：使用官方 hub 缺省来源 %s\n", hubURL)
	}
	tgt, err := resolveTarget(*api, *dest, "本地对照面")
	if err != nil {
		return err
	}
	if !*jsonOut {
		tgt.announce()
	}
	tok, usr, pwd := resolveCreds(*token, *user, *pass)
	bundle, cleanup, err := resolveBundle(hubURL, *ref)
	if err != nil {
		return err
	}
	defer cleanup()
	// 远端事实源=pack.yaml 现扫（索引可能滞后；落后度宁可现查）。
	entries, notes := scanHubPacks(bundle)
	for _, n := range notes {
		if !*jsonOut {
			fmt.Println("注意:", n)
		}
	}
	remote := map[string]hubIndexEntry{}
	for _, e := range entries {
		remote[e.Name] = e
	}
	head := gitHead(bundle)
	if head != "" && !*jsonOut {
		fmt.Printf("hub 远端 @ %s\n", head)
	}

	var rows []outdatedRow
	if tgt.API != "" {
		rows, err = outdatedFromAPI(tgt.API, tok, usr, pwd, remote)
	} else {
		rows, err = outdatedFromDest(tgt.Dest, remote)
	}
	if err != nil {
		return err
	}
	if *jsonOut {
		return emitJSON(outdatedPayload{Schema: jsonSchema, Hub: hubURL, Head: head, Rows: notNil(rows)})
	}
	if len(rows) == 0 {
		fmt.Println("本地面为空：没有任何已装包可比对。")
		return nil
	}
	fmt.Printf("%-32s %-10s %-10s %s\n", "插件", "本地", "hub 远端", "状态")
	stale := 0
	for _, r := range rows {
		fmt.Printf("%-32s %-10s %-10s %s\n", r.Plugin, orDash(r.Local), orDash(r.Remote), r.Note)
		if !r.UpToDate {
			stale++
		}
	}
	if stale > 0 {
		fmt.Printf("\n%d 个包与 hub 远端不同；升级重跑 install 即可（已存在自动转升级）。\n", stale)
	} else {
		fmt.Println("\n全部与 hub 远端一致。")
	}
	return nil
}

// apiAdminList 拉插件登记面（outdated/update 共用）：登录换 token 语义一致；
// 401/403 给凭据提示而非裸状态码。
func apiAdminList(apiBase, token, user, pass string) ([]adminPlugin, error) {
	base := normalizeAPIBase(apiBase)
	if token == "" && user != "" {
		t, err := apiLogin(base, user, pass)
		if err != nil {
			return nil, err
		}
		token = t
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/api/v1/plugins/admin", nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, apiDialHint(base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ekiterrors.Newf("插件登记面 %d：请提供有效凭据（--token 或 --user/--pass，须 admin；亦可 BQMT_TOKEN/BQMT_USER+BQMT_PASS 常设）", resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return nil, &apiError{status: resp.StatusCode, body: raw}
	}
	var out struct {
		Data struct {
			Plugins []adminPlugin `json:"plugins"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, ekiterrors.Wrap(err, "登记面响应解析")
	}
	return out.Data.Plugins, nil
}

// outdatedFromAPI 登记面为本地面：整包按名字对；迷你包按血缘 derived_from.pack 对
// 源包版本（迷你包远端无独立条目）。
func outdatedFromAPI(base, token, user, pass string, remote map[string]hubIndexEntry) ([]outdatedRow, error) {
	rows0, err := apiAdminList(base, token, user, pass)
	if err != nil {
		return nil, err
	}
	rows := make([]outdatedRow, 0, len(rows0))
	for _, p := range rows0 {
		row := outdatedRow{Plugin: p.Name, Source: p.Source, Local: p.Version}
		remoteName := p.Name
		if p.DerivedFrom != nil && p.DerivedFrom.Pack != "" {
			row.RefPack = p.DerivedFrom.Pack
			remoteName = p.DerivedFrom.Pack
		}
		re, ok := remote[remoteName]
		if !ok {
			row.Note = "hub 无此包（本地自建或已下架）"
			rows = append(rows, row)
			continue
		}
		row.Remote = re.Version
		row.Note, row.UpToDate = diffNote(p.Version, re.Version, p.Source == "core")
		rows = append(rows, row)
	}
	return rows, nil
}

// outdatedFromDest 落盘目录为本地面：扫 dest 下一级含 pack.yaml 的目录（跳过 _ 前缀）。
func outdatedFromDest(dest string, remote map[string]hubIndexEntry) ([]outdatedRow, error) {
	dirs, err := os.ReadDir(dest)
	if err != nil {
		return nil, fmt.Errorf("读 --dest 目录 %s: %w（落盘模式本地面应指向 experts 目录）", dest, err)
	}
	var rows []outdatedRow
	for _, d := range dirs {
		if !d.IsDir() || strings.HasPrefix(d.Name(), "_") || strings.HasPrefix(d.Name(), ".") {
			continue
		}
		packDir := filepath.Join(dest, d.Name())
		if !fileExists(filepath.Join(packDir, "pack.yaml")) {
			continue
		}
		_, localVer, _, err := readPackMeta(packDir)
		if err != nil {
			// 坏包目录 skip+note 不硬失败（与 listFromDest 同口径）：对照面一行坏不拖整表。
			rows = append(rows, outdatedRow{Plugin: d.Name(), Note: fmt.Sprintf("清单读取失败（无法对照）：%v", err)})
			continue
		}
		row := outdatedRow{Plugin: d.Name(), Local: localVer}
		remoteName := d.Name()
		if df := readDerivedFrom(packDir); df != nil && df.Pack != "" {
			row.RefPack = df.Pack
			remoteName = df.Pack
		}
		re, ok := remote[remoteName]
		if !ok {
			row.Note = "hub 无此包（本地自建或已下架）"
			rows = append(rows, row)
			continue
		}
		row.Remote = re.Version
		row.Note, row.UpToDate = diffNote(localVer, re.Version, false)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Plugin < rows[j].Plugin })
	return rows, nil
}

// readDerivedFrom 读目录下 provenance.json 的 derived_from 血缘（读不到=nil）。
func readDerivedFrom(packDir string) *struct {
	Pack   string `json:"pack"`
	Expert string `json:"expert"`
} {
	raw, err := os.ReadFile(filepath.Join(packDir, "provenance.json"))
	if err != nil {
		return nil
	}
	var prov struct {
		DerivedFrom *struct {
			Pack   string `json:"pack"`
			Expert string `json:"expert"`
		} `json:"derived_from"`
	}
	if json.Unmarshal(raw, &prov) != nil || prov.DerivedFrom == nil {
		return nil
	}
	return prov.DerivedFrom
}

// diffNote 版本对照说明：可解析的语义版本给方向（可升级/本地超前），解析不了只报
// 「不同（请人工比对）」——版本串无 semver 承诺，不冒充判断。
func diffNote(local, remote string, isCore bool) (string, bool) {
	suffix := ""
	if isCore {
		suffix = "（内置 core；升级=社区接管）"
	}
	if local == "" {
		return "本地版本未知" + suffix, false
	}
	if local == remote {
		return "一致" + suffix, true
	}
	if less, ok := semverLess(local, remote); ok {
		if less {
			return "可升级" + suffix, false
		}
		return "本地超前于 hub" + suffix, true
	}
	return fmt.Sprintf("不同（本地 %s / hub %s，请人工比对）", local, remote), false
}

// semverLess 点分数字前缀比较（1.2.10 > 1.2.9；前缀相同比段数；每段必须整体为
// 数字——"2026-10-05" 这类日期串/非数字段一律不可比）。返回 ok=false 表示不可比。
func semverLess(a, b string) (bool, bool) {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	na, nb := make([]int, 0, len(pa)), make([]int, 0, len(pb))
	for _, parts := range []struct {
		in  []string
		out *[]int
	}{{pa, &na}, {pb, &nb}} {
		for _, s := range parts.in {
			n, err := strconv.Atoi(s)
			if err != nil || n < 0 {
				return false, false
			}
			*parts.out = append(*parts.out, n)
		}
	}
	for i := 0; i < len(na) || i < len(nb); i++ {
		var va, vb int
		if i < len(na) {
			va = na[i]
		}
		if i < len(nb) {
			vb = nb[i]
		}
		if va != vb {
			return va < vb, true
		}
	}
	return false, true
}

// gitHead bundle 目录的 HEAD commit（浅克隆与本地 git 仓均可；非 git 目录=空串）。
func gitHead(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// 字符截断（中文友好，超长加省略号）的口径单源是 `oekit/pkg/stringx.TruncEllipsis`
// （批次三百八十九）：本仓原先自写一份私有副本，语义一致但 n<0 会 panic。
//
// ⚠️ 本模块的 requires 只授权 ext:github.com/oekit ⇒ 用 oekit 的原语
// （textutil 是它的门面，但本模块未获授权引 oagentkit 前缀）。
