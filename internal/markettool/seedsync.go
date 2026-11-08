// seed-sync 把 bianque-hub 上游仓的包内容单向同步进扁鹊内嵌 seed
// （单源纪律：hub 是唯一编辑点，seed 只是随二进制分发的新机引导快照——直接改
// seed 的内容会在下次同步被覆盖，这是特性不是缺陷）。
//
// 同步规则：
//   - hub 的 packs/<name>/ → internal/agents/seed/<name>/：整目录替换（新增/修改/
//     删除全对齐，防止残留旧文件造成两版缝合）；**剥离 provenance.json**——seed
//     是 core 语义，带来源标记会在首启落盘后被装载器误判为 market 包；
//   - hub 的 knowledge/platform-matrix.md → seed/_shared/prompts/platform-matrix.md
//     （平台速查矩阵同以 hub 为上游；hub 没有该文件则跳过不动 seed 侧）；
//   - 只同步 --packs 白名单（缺省 os-basics），不碰 seed 其余内容；
//   - 缺省 dry-run 打印计划（ADD/MOD/DEL 逐文件），--apply 执行；apply 后提示
//     跑 pack-lint（内嵌 seed 校验）与 go build（seed 是 go:embed，须重编译）。
package markettool

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/oekit/pkg/encoding"
	"gopkg.in/yaml.v3"
)

type syncOp struct {
	kind string // ADD | MOD | DEL
	src  string // hub 侧绝对路径（DEL 为空）
	dst  string // seed 侧绝对路径
}

func (o syncOp) String() string {
	rel := o.dst
	if o.kind == "ADD" || o.kind == "MOD" {
		data, err := os.ReadFile(o.src)
		if err == nil && len(data) > 64*1024 {
			return fmt.Sprintf("%-3s %s (%dKB)", o.kind, rel, len(data)/1024)
		}
	}
	return fmt.Sprintf("%-3s %s", o.kind, rel)
}

func cmdSeedSync(args []string) error {
	fs := flag.NewFlagSet("seed-sync", flag.ExitOnError)
	hub := fs.String("hub", "", fmt.Sprintf("bianque-hub 仓根目录（含 packs/ 与 knowledge/）；缺省自动识别：当前目录→同级 ../bianque-hub（%s 可常设）", envHubDir))
	repo := fs.String("repo", ".", "扁鹊仓根目录（seed 位于 internal/agents/seed）")
	packs := fs.String("packs", "os-basics", "逗号分隔的同步包白名单")
	apply := fs.Bool("apply", false, "执行同步（缺省 dry-run 只打印计划）")
	fs.Parse(args)

	// hub 缺省自动识别（维护者惯例布局=两仓同级）；在 hub 仓里误跑时 --repo 缺省
	// 仍指当前目录，下方 seed 目录校验会硬拦，不会把同步写进 hub 自身。
	hubDir, err := resolveHubDir(*hub)
	if err != nil {
		return err
	}
	*hub = hubDir
	seedRoot := filepath.Join(*repo, "internal", "agents", "seed")
	if _, err := os.Stat(filepath.Join(seedRoot, "_shared")); err != nil {
		return fmt.Errorf("seed 目录不存在：%s（--repo 指向扁鹊仓根）", seedRoot)
	}

	var ops []syncOp
	for name := range strings.SplitSeq(*packs, ",") {
		name = strings.TrimSpace(name)
		if name == "" || name == "_shared" || strings.HasPrefix(name, "_") {
			return fmt.Errorf("包名 %q 非法（保留名）", name)
		}
		src := filepath.Join(*hub, "packs", name)
		if _, err := os.Stat(filepath.Join(src, "pack.yaml")); err != nil {
			return fmt.Errorf("hub 包 %s 缺 pack.yaml：%s", name, src)
		}
		dst := filepath.Join(seedRoot, name)
		plan, skipped, err := planDirSync(src, dst)
		if err != nil {
			return err
		}
		ops = append(ops, plan...)
		for _, rel := range skipped {
			fmt.Printf("  跳过（链声明不降级：仓内已是 v3 图模型，hub 侧 v2 由装载期自动迁移兜住）: %s/%s\n", name, rel)
		}
	}
	// 平台速查矩阵：hub knowledge/ → seed _shared/prompts（存在才同步）。
	if km := filepath.Join(*hub, "knowledge", "platform-matrix.md"); fileExists(km) {
		dst := filepath.Join(seedRoot, "_shared", "prompts", "platform-matrix.md")
		if !fileExists(dst) || !sameFile(km, dst) {
			ops = append(ops, syncOp{kind: "MOD", src: km, dst: dst})
		}
	}

	// skills-lock 无论有无同步都刷新（首次落锁场景：锁文件不存在时「无操作」也要落）。
	// 批次一百二十七实弹：此处首刷只兜无操作/干跑路径——ADD 项此刻尚未落盘，先刷会把
	// 新包永远关在锁外（chain-starter 首发 3 条全漏，pack-lint 只对锁内条目验哈希，
	// 缺失方向不设防＝「seed 与锁漂移静默上车」在此复现）；apply 后必须重刷。
	if err := writeSkillsLock(seedRoot); err != nil {
		return fmt.Errorf("skills-lock 写入失败: %w", err)
	}
	if len(ops) == 0 {
		fmt.Println("seed 与 hub 一致，无操作（skills-lock.json 已核对）。")
		return nil
	}
	fmt.Printf("同步计划（hub → seed，%d 项）：\n", len(ops))
	for _, op := range ops {
		fmt.Println("  " + op.String())
	}
	if !*apply {
		fmt.Println("\ndry-run：加 --apply 执行。")
		return nil
	}
	if err := applySync(ops); err != nil {
		return err
	}
	// apply 后重刷：ADD/MOD 的文件此刻才在盘上，锁必须钉住新内容。
	if err := writeSkillsLock(seedRoot); err != nil {
		return fmt.Errorf("skills-lock 回刷失败: %w", err)
	}
	fmt.Printf("\n已应用 %d 项（skills-lock.json 已刷新）。后续：go run ./cmd/pack-lint（内嵌 seed 校验）+ go build（seed 为 go:embed 须重编译）。\n", len(ops))
	return nil
}

// writeSkillsLock 全 seed 技能/包清单哈希钉版（批次九十八，G7；CubePlex skills-lock
// 借鉴）：遍历 internal/agents/seed 下全部 pack.yaml 与 SKILL.md，按相对路径 sha256
// 落 skills-lock.json（内容寻址完整性锚）。pack-lint 校验一致性——seed 快照被手工
// 改动/部分提交时 lint 即红，防「seed 与锁漂移」静默上车。
func writeSkillsLock(seedRoot string) error {
	type entry struct {
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	out := map[string]entry{}
	err := filepath.WalkDir(seedRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() == ".DS_Store" {
			return nil
		}
		if d.Name() != "SKILL.md" && d.Name() != "pack.yaml" && d.Name() != "agent.yaml" {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(seedRoot, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = entry{
			SHA256: encoding.Sha256Hex(data), Size: int64(len(data)),
		}
		return nil
	})
	if err != nil {
		return err
	}
	blob, err := json.MarshalIndent(map[string]any{"algorithm": "sha256", "files": out}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(seedRoot, "skills-lock.json"), append(blob, '\n'), 0o644)
}

// chainSpecWouldDowngrade 这次同步会不会把声明**降级**。
//
// ⭐ 判据是**纯版本比较**（目标侧 version > 源侧 version ⇒ 是降级），**不引用
// 平台纪律常量**（agents.GraphVersion）：seed-sync 是内容工具面，不该知道
// 「链模型第几版算合规」这种平台细节——那是纪律门禁（guardcheck）的事。
// 纯比较还更通用：任何「声明里有版本号」的同步都能用同一条判据。
//
// ⭐ 事实源辨析（别搞反）：**仓内**的 chain.yaml 已按平台纪律升到 v3 图模型，
// 而 **hub 侧仍是 v2** —— hub 侧**合法**（那边由装载期自动迁移兜住，纪律门禁的
// 判据面明确排除内容仓）。⇒ 「内容单源」是**内容语义单源**，不是**文件逐字单源**：
// 平台有纪律时，内嵌快照承载的是「已适配本仓纪律的版本」。
func chainSpecWouldDowngrade(src, dst string) bool {
	srcVer, ok := chainSpecVersion(src)
	if !ok {
		return false // 源侧解析不出来 ⇒ 不在此判据面（YAML 坏了归包校验/装载期 fail-fast）
	}
	dstVer, ok := chainSpecVersion(dst)
	if !ok {
		return false
	}
	return dstVer > srcVer
}

// chainSpecVersion 读链声明的顶层 version 字段（解析失败 ⇒ ok=false）。
func chainSpecVersion(path string) (int, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	var doc struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return 0, false
	}
	return doc.Version, true
}

// planDirSync 对齐 dst ≡ src（strip：provenance.json 不进 seed；dst 里的 strip 文件
// 若存在则删除）。DEL 只允许出现在被替换的包目录内。
func planDirSync(src, dst string) ([]syncOp, []string, error) {
	strip := func(rel string) bool { return rel == "provenance.json" }
	srcFiles := map[string]bool{}
	var ops []syncOp
	// skipped 记录「因纪律不降级而跳过」的文件（要在计划里显形，不能静默）。
	var skipped []string
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || d.Name() == ".DS_Store" || d.Name() == ".git" {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strip(rel) {
			return nil
		}
		srcFiles[rel] = true
		target := filepath.Join(dst, rel)
		if !fileExists(target) {
			ops = append(ops, syncOp{kind: "ADD", src: p, dst: target})
		} else if !sameFile(p, target) {
			// ⭐ 链声明**不降级**：仓内 chain.yaml 已按本仓纪律升到 v3 图模型，
			// 而 hub 侧仍是 v2 树模型（hub 侧由**装载期自动迁移**兜住，那边不需要改）。
			// 若照常同步 ⇒ 仓内被降回 v2 ⇒ 破本仓的 chain-spec-v3 纪律门禁
			// （实测：sync 后 guardcheck 立刻报「链声明必须是 v3 图模型」）。
			// ⇒ 源侧 v2 且目标侧已 v3 ⇒ 跳过该文件（内容差异是**设计内**的）。
			if rel == "chain.yaml" && chainSpecWouldDowngrade(p, target) {
				skipped = append(skipped, rel)
				return nil
			}
			ops = append(ops, syncOp{kind: "MOD", src: p, dst: target})
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// dst 有 src 没有的（含 strip 文件）→ 删除对齐。
	if fileExists(dst) {
		err = filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
				return err
			}
			rel, err := filepath.Rel(dst, p)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if !srcFiles[rel] {
				ops = append(ops, syncOp{kind: "DEL", dst: p})
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].dst < ops[j].dst })
	return ops, skipped, nil
}

func applySync(ops []syncOp) error {
	for _, op := range ops {
		switch op.kind {
		case "DEL":
			if err := os.Remove(op.dst); err != nil {
				return err
			}
			// 回收被清空的父目录（空目录残留同样是两版缝合；包根在 hub 侧必有
			// pack.yaml，不会被误删到 seed 根之上）。
			for dir := filepath.Dir(op.dst); ; dir = filepath.Dir(dir) {
				if dir == "." || dir == string(filepath.Separator) {
					break
				}
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) > 0 {
					break
				}
				if err := os.Remove(dir); err != nil {
					break // 竞态下非空/占用即停，不阻断同步
				}
			}
		case "ADD", "MOD":
			if err := os.MkdirAll(filepath.Dir(op.dst), 0o755); err != nil {
				return err
			}
			data, err := os.ReadFile(op.src)
			if err != nil {
				return err
			}
			if err := os.WriteFile(op.dst, data, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func sameFile(a, b string) bool {
	da, err := os.ReadFile(a)
	if err != nil {
		return false
	}
	db, err := os.ReadFile(b)
	if err != nil {
		return false
	}
	return bytes.Equal(da, db)
}
