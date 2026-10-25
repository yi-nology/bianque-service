package knowledge

// 知识组治理台（批次四百四十九 A2）与案例提升（A3）。
//
// # A2 解决什么
//
// 知识飞轮把每个 succeeded 会话都归档成一份案例——同输入反复诊断会攒出一整组
// 重复副本（215 实测 4441 份归档仅 259 组，>94% 是重复内容副本，挤占检索 topK）。
// 写入侧有饱和闸（flywheel_group_cap，缺省 5）**增量止血**，但存量压缩只靠
// 一次性运维脚本（bq-kbclean --dedupe CLI）⇒ 治理动作**不可见、不可持续**。
//
// ⇒ A2 把组视图与折叠搬进控制台：组键/案例数/饱和度/最新更新一目了然，
// 一键折叠（保最新删其余）复用既有删除通道（文件删除 + 向量面定点删除 +
// 词料路重扫），不另写删除路径。
//
// # 组键单源纪律
//
// 组键一律经 internal/kbgroup 取（本包不持第二份键逻辑）：飞轮饱和闸（写入侧，
// 键取自会话标题）与组治理台（治理侧，键取自案例文件标题行）**必须同口径**——
// 漂移会让治理台漏删或误删（键不一致 ⇒ 同组被判成不同组 ⇒ 折叠漏删）。
// 两侧的差异只在「键的来源」：写入侧从会话标题取，治理侧从落盘文件标题行取
// （kbgroup.KeyFromDoc）——文件标题行就是写入侧标题的落盘形态。

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/kbgroup"
)

// Group 知识组视图。
type Group struct {
	// Key 组键（internal/kbgroup 口径；空=非案例格式不入组）。
	Key string `json:"key"`
	// Title 组内首个案例的标题（人读形态）。
	Title string `json:"title"`
	// Cases 组内案例数。
	Cases int `json:"cases"`
	// Cap 飞轮同组饱和上限（0=闸关闭）。
	Cap int `json:"cap"`
	// Saturated 组内案例数是否已达/超上限（闸会拦截新归档）。
	Saturated bool `json:"saturated"`
	// Redundant 可折叠数（保留最新一条后应删的数量）。
	Redundant int `json:"redundant"`
	// LastAt 最近更新时刻（RFC3339）。
	LastAt string `json:"last_at"`
	// Docs 组内案例文档（path/name/updated_at），按更新时间降序。
	Docs []GroupDoc `json:"docs"`
}

// GroupDoc 组内一份案例文档。
type GroupDoc struct {
	// Path 相对 knowledge 根的路径（slash 形态；删除面寻址键）。
	Path string `json:"path"`
	// Name 文件名。
	Name string `json:"name"`
	// Title 文档标题。
	Title string `json:"title"`
	// UpdatedAt 更新时间（unix 秒）。
	UpdatedAt int64 `json:"updated_at"`
	// TeamSlug 团队档归属（空=global）。
	TeamSlug string `json:"team_slug"`
}

// GroupView 组治理台总览。
type GroupView struct {
	// Groups 组列表（案例数降序，同数按最近更新降序）。
	Groups []Group `json:"groups"`
	// TotalGroups 组总数。
	TotalGroups int `json:"total_groups"`
	// TotalCases 案例文档总数（组内 + 非案例格式）。
	TotalCases int `json:"total_cases"`
	// Cap 飞轮同组饱和上限。
	Cap int `json:"cap"`
}

// DocEntry 知识目录里的一份文档（组聚合与提升的共同输入）。
type DocEntry struct {
	// Path 相对 knowledge 根（slash 形态）。
	Path string
	// Name 文件名。
	Name string
	// Title 文档标题。
	Title string
	// Input 案例的用户输入段（人读形态；组标题用此——案例 id 前缀对治理无意义）。
	Input string
	// Group 组键（空=非案例格式）。
	Group string
	// Source cases|manual。
	Source string
	// TeamSlug 团队档归属（空=global）。
	TeamSlug string
	// SizeBytes 文件大小。
	SizeBytes int64
	// UpdatedAt 更新时间（unix 秒）。
	UpdatedAt int64
	// Full 绝对路径。
	Full string
}

// ListDocs 遍历知识目录产出文档清单（组聚合与提升共用同一扫描口径）。
//
// 只收 .md/.markdown（与既有 listKnowledgeDocs 同款）；大小/时间取 stat。
func ListDocs(dir string) []DocEntry {
	out := []DocEntry{}
	if dir == "" {
		return out
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil //nolint:nilerr // 单文件不可读跳过继续
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if ext != ".md" && ext != ".markdown" {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return nil //nolint:nilerr // rel 不可算跳过
		}
		rel = filepath.ToSlash(rel)
		teamSlug := kbgroup.TeamSlugOf(rel)
		scoped := rel
		if teamSlug != "" {
			scoped = strings.TrimPrefix(rel, "teams/"+teamSlug+"/")
		}
		// 一次读文件，三处复用（docTitle/KeyFromDoc/InputFromDoc 各自开一次文件 ⇒
		// 5994 案例 = 1.8 万次 open，实测 groups 端点 2.7s；合并后单次读）。
		head := readHead(p)
		e := DocEntry{
			Path:     rel,
			Name:     filepath.Base(rel),
			Title:    head.title,
			Group:    kbgroup.KeyFromTitle(head.input),
			Source:   "manual",
			TeamSlug: teamSlug,
			Full:     p,
		}
		// 组标题用**用户输入段**（人读形态）——案例 id 前缀（「案例 0930-7vfs：」）
		// 对治理者无意义，治理台要看的是「用户当时说了什么」。
		e.Input = head.input
		if strings.HasPrefix(scoped, "cases/") {
			e.Source = "cases"
		}
		if info, ierr := d.Info(); ierr == nil {
			e.SizeBytes = info.Size()
			e.UpdatedAt = info.ModTime().Unix()
		}
		out = append(out, e)
		return nil
	})
	return out
}

// headInfo 文档头部信息（一次读文件取三处，避免重复 IO）。
type headInfo struct {
	// title 首个一级标题或首个非空行（截 80 字）。
	title string
	// input 案例的用户输入段（标题行冒号后；非案例格式为空）。
	input string
}

// readHead 读文件头部：标题 + 用户输入段（**一次**打开取两处）。
//
// 为什么合成一次读：5994 案例的语料目录下，docTitle/KeyFromDoc/InputFromDoc
// 各自开一次文件 = 1.8 万次 open（实测 groups 端点 2.7s，浏览器点击都超时）。
// ⇒ 解析规则仍**只有一份**（kbgroup.InputFromTitleLine），这里只做 IO 合并。
func readHead(full string) headInfo {
	f, err := os.Open(full)
	if err != nil {
		return headInfo{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	first := true
	var title, titleLine string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if first {
			first = false
			titleLine = line
			title = line
			if strings.HasPrefix(line, "# ") {
				title = strings.TrimSpace(strings.TrimPrefix(line, "# "))
			}
		}
		break
	}
	if title == "" {
		return headInfo{}
	}
	return headInfo{title: truncateRunes(title, 80), input: kbgroup.InputFromTitleLine(titleLine)}
}

// docTitle 首个一级标题或首个非空行（读不到=空串）。
func docTitle(full string) string {
	b, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "# "))
		}
		return truncateRunes(line, 80)
	}
	return ""
}

// truncateRunes 按 rune 截断（中文按字计，不切半个字）。
func truncateRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n])
}

// GroupsOf 组视图（按组聚合）。cap=飞轮饱和上限（0=闸关闭）。
func GroupsOf(dir string, cap int) *GroupView {
	docs := ListDocs(dir)
	view := &GroupView{Groups: []Group{}, Cap: cap}
	byKey := map[string]*Group{}
	totalCases := 0
	for _, d := range docs {
		if d.Source != "cases" {
			continue
		}
		totalCases++
		if d.Group == "" {
			continue // 非案例格式（标题行读不到）不入组——键缺失时无法判定同组
		}
		g, ok := byKey[d.Group]
		if !ok {
			g = &Group{Key: d.Group, Cap: cap, Docs: []GroupDoc{}}
			byKey[d.Group] = g
		}
		g.Cases++
		g.Docs = append(g.Docs, GroupDoc{
			Path: d.Path, Name: d.Name, Title: d.Title,
			UpdatedAt: d.UpdatedAt, TeamSlug: d.TeamSlug,
		})
		// 组标题取**用户输入段**（组内首个案例的输入）——「案例 <id>：」前缀对治理
		// 无意义；输入读不到（非案例格式）时回落文档标题。
		if g.Title == "" {
			if d.Input != "" {
				g.Title = d.Input
			} else {
				g.Title = d.Title
			}
		}
	}
	for _, g := range byKey {
		sort.Slice(g.Docs, func(i, j int) bool {
			if g.Docs[i].UpdatedAt != g.Docs[j].UpdatedAt {
				return g.Docs[i].UpdatedAt > g.Docs[j].UpdatedAt
			}
			return g.Docs[i].Path < g.Docs[j].Path
		})
		if len(g.Docs) > 0 {
			g.LastAt = fmtTime(time.Unix(g.Docs[0].UpdatedAt, 0))
		}
		g.Saturated = cap > 0 && g.Cases >= cap
		g.Redundant = g.Cases - 1 // 保最新一条
		if g.Redundant < 0 {
			g.Redundant = 0
		}
		view.Groups = append(view.Groups, *g)
	}
	sort.Slice(view.Groups, func(i, j int) bool {
		if view.Groups[i].Cases != view.Groups[j].Cases {
			return view.Groups[i].Cases > view.Groups[j].Cases
		}
		return view.Groups[i].LastAt > view.Groups[j].LastAt
	})
	view.TotalGroups = len(view.Groups)
	view.TotalCases = totalCases
	return view
}

// CollapsePlan 组折叠计划：保最新 N 条（keep=1 保最新一条），其余列入删除。
//
// keep<=0 视为 1（至少保留一条——全删不是「折叠」而是「清空」，语义不同）。
func CollapsePlan(group Group, keep int) (kept []GroupDoc, removed []GroupDoc) {
	if keep <= 0 {
		keep = 1
	}
	if keep >= len(group.Docs) {
		return group.Docs, nil
	}
	// Docs 已按更新时间降序 ⇒ 前 keep 条是最新的。
	return group.Docs[:keep], group.Docs[keep:]
}

// PromoteResult 案例提升结果。
type PromoteResult struct {
	// Path 新建的手册文档路径（相对 knowledge 根）。
	Path string `json:"path"`
	// Source 源案例路径。
	Source string `json:"source"`
	// Bytes 落盘字节数。
	Bytes int `json:"bytes"`
}

// PromoteCase 案例 → 手册：复制案例内容到 knowledge 根成手册文档。
//
// 为什么服务端一步到位而不是纯前端：手册内容需要**去掉案例脚手架**（会话
// 脚手架/引导话术对读者无意义），但**保留正文**；纯前端预填也能做，然而
// 「落哪、叫什么、是否与既有手册重名」是服务端才知道的事实——服务端做一次
// 到位（前端只传目标名与可选正文覆盖）。
//
// 冲突策略：同名手册已存在=拒绝（409 语义），不静默覆盖——手册是人工资产，
// 覆盖等于丢内容。
func PromoteCase(dir string, srcPath string, name string, content string) (*PromoteResult, error) {
	if dir == "" {
		return nil, fmt.Errorf("知识库未配置")
	}
	docs := ListDocs(dir)
	var src *DocEntry
	for i := range docs {
		if docs[i].Path == srcPath {
			src = &docs[i]
			break
		}
	}
	if src == nil {
		return nil, fmt.Errorf("源文档不存在: %s", srcPath)
	}
	if src.Source != "cases" {
		return nil, fmt.Errorf("只能提升案例文档（源为 %s）", src.Source)
	}
	target := sanitizeDocName(name)
	if target == "" {
		return nil, fmt.Errorf("手册名非法")
	}
	if strings.TrimSpace(content) == "" {
		// 未指定正文 ⇒ 取案例正文（剥掉案例标题行与会话脚手架段）。
		b, err := os.ReadFile(src.Full)
		if err != nil {
			return nil, err
		}
		content = manualBodyFromCase(string(b))
	}
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("手册内容为空")
	}
	full := filepath.Join(dir, filepath.FromSlash(target))
	if _, err := os.Stat(full); err == nil {
		return nil, fmt.Errorf("同名文档已存在: %s", target)
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return nil, err
	}
	return &PromoteResult{Path: target, Source: srcPath, Bytes: len(content)}, nil
}

// manualBodyFromCase 案例 → 手册正文：剥掉「# 案例 <id>：<标题>」标题行与
// 会话脚手架段（- 会话：… / - 状态：… 两行），保留「## 处理报告」起的正文。
//
// 为什么要剥：案例是给 agent 检索的存档（含会话元信息便于溯源），手册是给人读的
// 手册（脚手架是噪声）。留着脚手架的手册既冗余又会把会话 id 混进正式文档。
func manualBodyFromCase(caseText string) string {
	lines := strings.Split(caseText, "\n")
	out := []string{}
	started := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !started {
			if strings.HasPrefix(trimmed, "# ") {
				continue // 案例标题行（连同会话 id 与原始输入）不进手册
			}
			if trimmed == "" {
				continue
			}
			// 会话脚手架段（- 会话：… / - 状态：…）不进手册。
			if strings.HasPrefix(trimmed, "- 会话：") || strings.HasPrefix(trimmed, "- 状态：") {
				continue
			}
		}
		if strings.HasPrefix(trimmed, "## ") {
			started = true
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// sanitizeDocName 文件名消毒：仅取 base、去路径分隔符，缺省补 .md。
// 返回空=非法（穿越/空名）。
func sanitizeDocName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == ".." || name == "/" || name == "" {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") && !strings.HasSuffix(strings.ToLower(name), ".markdown") {
		name += ".md"
	}
	return name
}
