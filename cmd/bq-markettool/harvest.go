package main

// harvest 子命令：全量拉取 OpenOcta 三注册表到本地镜像。
// 产物：mirror/index.json（入库的事实源快照）+ mirror/zips/**（zip 缓存，不入库）
// + mirror/details/skills/**（技能详情正文缓存，不入库）。
// 重跑 = 覆盖式刷新（fingerprint 已入 index；变更 diff 报告在 convert 侧输出）。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MirrorIndex 镜像快照（入库；zip 与详情缓存不入库）。
type MirrorIndex struct {
	HarvestedAt string        `json:"harvested_at"`
	BaseURL     string        `json:"base_url"`
	Scope       string        `json:"scope"`
	Skills      []MirrorSkill `json:"skills"`
	MCPs        []MirrorMCP   `json:"mcps"`
	Employees   []MirrorEmp   `json:"employees"`
	Notes       []string      `json:"notes,omitempty"`
}

type MirrorSkill struct {
	ID          string `json:"id"` // folder
	Name        string `json:"name"`
	Category    string `json:"category"`
	Fingerprint string `json:"fingerprint"` // 官网 fingerprint_md5；缺省 sha256(zip)
	Zip         string `json:"zip"`         // mirror 相对路径
	Detail      string `json:"detail"`      // mirror 相对路径
}

type MirrorMCP struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Fingerprint string `json:"fingerprint"`
	Zip         string `json:"zip"`
}

type MirrorEmp struct {
	ID          string `json:"id"` // 官网数字 id（字符串化）
	Fingerprint string `json:"fingerprint"`
	Zip         string `json:"zip"`
}

// 缺省收割的 MCP 运维向分类（OO MCP 广场监控类为 0；数据库/缓存面 ≈219 条）。
var defaultMCPCats = []string{"关系型数据库", "NoSQL 数据库", "缓存", "数据迁移", "数据库与数据"}

func cmdHarvest(args []string) error {
	fs := flag.NewFlagSet("harvest", flag.ExitOnError)
	scope := fs.String("scope", "devops", "收割范围：devops（技能=DevOps 子树，员工=全量，MCP=运维向分类）| all")
	mirror := fs.String("mirror", "market/mirror", "镜像输出根目录")
	baseURL := fs.String("base-url", defaultBaseURL, "注册表 base URL")
	delayMS := fs.Int("delay-ms", 60, "逐请求间隔毫秒（对源站友好）")
	diffOut := fs.String("diff-out", "market/gen/harvest-diff.md", "与上次快照的 diff 报告路径（空=不写）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *scope != "devops" && *scope != "all" {
		return fmt.Errorf("-scope 仅支持 devops|all")
	}
	// 旧快照：diff 基线（重跑覆盖刷新前先读出）
	prevIdx, hasPrev := loadPrevIndex(filepath.Join(*mirror, "index.json"))
	client := newRegistryClient(*baseURL, time.Duration(*delayMS)*time.Millisecond)

	for _, d := range []string{
		*mirror,
		filepath.Join(*mirror, "zips", "skills"),
		filepath.Join(*mirror, "zips", "mcps"),
		filepath.Join(*mirror, "zips", "employees"),
		filepath.Join(*mirror, "details", "skills"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	idx := MirrorIndex{HarvestedAt: time.Now().Format(time.RFC3339), BaseURL: *baseURL, Scope: *scope}

	if err := harvestSkills(client, *mirror, *scope, &idx); err != nil {
		return err
	}
	// 分段落盘：skills 段收完先写一次——后续段崩溃时已收割技能仍可用（终版覆盖同一路径）。
	// 部分版写盘失败不中断收割，终版写盘失败仍报错。
	_ = writeIndex(filepath.Join(*mirror, "index.json"), idx)
	if err := harvestMCPs(client, *mirror, *scope, &idx); err != nil {
		return err
	}
	// employees 段全量收割（列表 category 字段脏，不可用于过滤）。
	if err := harvestEmployees(client, *mirror, &idx); err != nil {
		return err
	}

	idxPath := filepath.Join(*mirror, "index.json")
	if err := writeIndex(idxPath, idx); err != nil {
		return err
	}
	fmt.Printf("镜像快照 → %s（技能 %d / MCP %d / 员工 %d）\n", idxPath, len(idx.Skills), len(idx.MCPs), len(idx.Employees))
	for _, n := range idx.Notes {
		fmt.Println("note:", n)
	}
	if *diffOut != "" {
		if err := writeHarvestDiff(*diffOut, prevIdx, hasPrev, &idx); err != nil {
			return err
		}
		fmt.Printf("增量 diff → %s\n", *diffOut)
	}
	return nil
}

// harvestSkills 技能段收割（cmdHarvest 拆出）：DevOps 子树过滤（scope=devops 时）→
// 详情落盘 → zip 下载。单条失败 note-and-continue（与 MCP/员工段同一容错口径——此前
// 任一条抖动即整轮作废，已下载的几百个 zip 不进 index，重跑从头再来）。
func harvestSkills(client *registryClient, mirror, scope string, idx *MirrorIndex) error {
	var cats []Category
	if err := client.getJSON("/api/v1/categories?scope=skill", &cats); err != nil {
		return fmt.Errorf("拉取技能分类树: %w", err)
	}
	var list []SkillItem
	if err := client.getJSON("/api/v1/skills", &list); err != nil {
		return fmt.Errorf("拉取技能列表: %w", err)
	}
	devopsIDs, ok := collectSubtree(cats, "DevOps")
	if !ok {
		return fmt.Errorf("分类树无 DevOps 节点")
	}
	devopsNames := subtreeNames(cats, "DevOps")
	fmt.Printf("[skills] 全量 %d 条\n", len(list))
	for _, s := range list {
		if scope == "devops" && !skillInDevops(s, devopsIDs, devopsNames) {
			continue
		}
		entry := MirrorSkill{ID: s.Folder, Name: s.Name, Category: s.CategoryCn}
		var det SkillDetail
		if err := client.getJSON("/api/v1/skills/"+s.Folder, &det); err != nil {
			idx.Notes = append(idx.Notes, fmt.Sprintf("技能 %s(%s) 详情失败: %v", s.Name, s.Folder, err))
			continue
		}
		detRel := filepath.ToSlash(filepath.Join("details", "skills", sanitizeName(s.Folder)+".json"))
		if raw, err := json.MarshalIndent(det, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(mirror, detRel), raw, 0o644)
		}
		entry.Detail = detRel
		if fp, _ := det.Frontmatter["fingerprint_md5"].(string); fp != "" {
			entry.Fingerprint = fp
		}
		zipRel := filepath.ToSlash(filepath.Join("zips", "skills", sanitizeName(s.Folder)+".zip"))
		if err := client.saveZip("/api/v1/skills/"+s.Folder+"/download", filepath.Join(mirror, zipRel)); err != nil {
			idx.Notes = append(idx.Notes, fmt.Sprintf("技能 %s(%s) 下载失败: %v", s.Name, s.Folder, err))
			continue
		}
		entry.Zip = zipRel
		if entry.Fingerprint == "" {
			entry.Fingerprint = fileSHA256(filepath.Join(mirror, zipRel))
		}
		idx.Skills = append(idx.Skills, entry)
	}
	fmt.Printf("[skills] 收割 %d 条\n", len(idx.Skills))
	return nil
}

// harvestMCPs MCP 段收割（cmdHarvest 拆出）：scope=devops 时按运维向分类白名单过滤。
func harvestMCPs(client *registryClient, mirror, scope string, idx *MirrorIndex) error {
	var mcps []MCPItem
	if err := client.getJSON("/api/v1/mcps", &mcps); err != nil {
		return fmt.Errorf("拉取 MCP 列表: %w", err)
	}
	mcpOpsNames := map[string]bool{}
	for _, n := range defaultMCPCats {
		mcpOpsNames[n] = true
	}
	fmt.Printf("[mcps] 全量 %d 条\n", len(mcps))
	for _, m := range mcps {
		if scope == "devops" && !mcpOpsNames[m.Category] {
			continue
		}
		entry := MirrorMCP{ID: m.ID.String(), Name: m.Name, Category: m.Category}
		zipRel := filepath.ToSlash(filepath.Join("zips", "mcps", sanitizeName(m.ID.String())+".zip"))
		if err := client.saveZip("/api/v1/mcps/"+m.ID.String()+"/download", filepath.Join(mirror, zipRel)); err != nil {
			idx.Notes = append(idx.Notes, fmt.Sprintf("MCP %s(%s) 下载失败: %v", m.Name, m.ID.String(), err))
			continue
		}
		entry.Fingerprint = fileSHA256(filepath.Join(mirror, zipRel))
		entry.Zip = zipRel
		idx.MCPs = append(idx.MCPs, entry)
	}
	fmt.Printf("[mcps] 收割 %d 条\n", len(idx.MCPs))
	return nil
}

// harvestEmployees 员工段收割（cmdHarvest 拆出，全量——列表 category 字段脏不可过滤）。
func harvestEmployees(client *registryClient, mirror string, idx *MirrorIndex) error {
	var emps []EmployeeItem
	if err := client.getJSON("/api/v1/employees", &emps); err != nil {
		return fmt.Errorf("拉取员工列表: %w", err)
	}
	fmt.Printf("[employees] 全量 %d 条\n", len(emps))
	for _, e := range emps {
		entry := MirrorEmp{ID: e.ID.String()}
		zipRel := filepath.ToSlash(filepath.Join("zips", "employees", sanitizeName(e.ID.String())+".zip"))
		if err := client.saveZip("/api/v1/employees/"+e.ID.String()+"/download", filepath.Join(mirror, zipRel)); err != nil {
			idx.Notes = append(idx.Notes, fmt.Sprintf("员工 %s(%s) 下载失败: %v", e.Name, e.ID.String(), err))
			continue
		}
		entry.Fingerprint = fileSHA256(filepath.Join(mirror, zipRel))
		entry.Zip = zipRel
		idx.Employees = append(idx.Employees, entry)
	}
	fmt.Printf("[employees] 收割 %d 条\n", len(idx.Employees))
	return nil
}

// loadPrevIndex 读取旧快照做 diff 基线（缺失/损坏 = 无基线）。
func loadPrevIndex(path string) (*MirrorIndex, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var idx MirrorIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		return nil, false
	}
	return &idx, true
}

// writeHarvestDiff 指纹对比输出新增/变更/下架三栏（更新流的人工审读入口）。
func writeHarvestDiff(path string, prev *MirrorIndex, hasPrev bool, next *MirrorIndex) error {
	var b strings.Builder
	b.WriteString("# harvest 增量 diff\n\n")
	if !hasPrev {
		b.WriteString("无历史快照（首次收割基线）：技能 " + fmt.Sprint(len(next.Skills)) +
			" / MCP " + fmt.Sprint(len(next.MCPs)) + " / 员工 " + fmt.Sprint(len(next.Employees)) + "\n")
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		return os.WriteFile(path, []byte(b.String()), 0o644)
	}
	added, changed, removed := 0, 0, 0
	diff := func(kind string, prevItems, nextItems []struct {
		id, fp string
	}) {
		prevMap := map[string]string{}
		for _, it := range prevItems {
			prevMap[it.id] = it.fp
		}
		nextMap := map[string]string{}
		for _, it := range nextItems {
			nextMap[it.id] = it.fp
		}
		var addLines, chLines, rmLines []string
		for id, fp := range nextMap {
			if prev, ok := prevMap[id]; !ok {
				addLines = append(addLines, id)
			} else if prev != fp {
				chLines = append(chLines, id)
			}
		}
		for id := range prevMap {
			if _, ok := nextMap[id]; !ok {
				rmLines = append(rmLines, id)
			}
		}
		sort.Strings(addLines)
		sort.Strings(chLines)
		sort.Strings(rmLines)
		emit := func(title string, lines []string) {
			if len(lines) == 0 {
				return
			}
			b.WriteString("## " + kind + " · " + title + "（" + fmt.Sprint(len(lines)) + "）\n")
			for _, l := range lines {
				b.WriteString("- " + l + "\n")
			}
			b.WriteString("\n")
		}
		emit("新增", addLines)
		emit("变更", chLines)
		emit("下架", rmLines)
		added += len(addLines)
		changed += len(chLines)
		removed += len(rmLines)
	}
	var skP, skN, mcP, mcN, emP, emN []struct {
		id, fp string
	}
	for _, s := range prev.Skills {
		skP = append(skP, struct {
			id, fp string
		}{s.ID, s.Fingerprint})
	}
	for _, s := range next.Skills {
		skN = append(skN, struct {
			id, fp string
		}{s.ID, s.Fingerprint})
	}
	for _, m := range prev.MCPs {
		mcP = append(mcP, struct {
			id, fp string
		}{m.ID, m.Fingerprint})
	}
	for _, m := range next.MCPs {
		mcN = append(mcN, struct {
			id, fp string
		}{m.ID, m.Fingerprint})
	}
	for _, e := range prev.Employees {
		emP = append(emP, struct {
			id, fp string
		}{e.ID, e.Fingerprint})
	}
	for _, e := range next.Employees {
		emN = append(emN, struct {
			id, fp string
		}{e.ID, e.Fingerprint})
	}
	diff("技能", skP, skN)
	diff("MCP", mcP, mcN)
	diff("员工", emP, emN)
	if added+changed+removed == 0 {
		b.WriteString("无变化（指纹全同）\n")
	} else {
		fmt.Fprintf(&b, "**汇总**: 新增 %d / 变更 %d / 下架 %d —— 变更项重跑 convert 重生成后过 pack-lint\n", added, changed, removed)
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// subtreeNames 收集 rootName 子树全部分类名。
func subtreeNames(nodes []Category, rootName string) map[string]bool {
	names := map[string]bool{}
	var walk func(c Category)
	walk = func(c Category) {
		names[c.Name] = true
		for _, ch := range c.Children {
			walk(ch)
		}
	}
	var find func(ns []Category) bool
	find = func(ns []Category) bool {
		for _, n := range ns {
			if n.Name == rootName {
				walk(n)
				return true
			}
			if find(n.Children) {
				return true
			}
		}
		return false
	}
	find(nodes)
	return names
}

func sanitizeName(s string) string {
	return sanitizeTo(strings.TrimSpace(s), func(r rune) bool {
		return isASCIILetterDigit(r) || r == '-' || r == '_' || r == '.'
	}, func(rune) byte { return '_' }, "", "item")
}

// writeIndex 镜像索引落盘（skills 段收完先写部分版，全部段收完写终版覆盖同一路径）。
func writeIndex(path string, idx MirrorIndex) error {
	out, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

func fileSHA256(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
