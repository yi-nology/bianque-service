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

	ekiterrors "github.com/oekit/pkg/errors"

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
	force := fs.Bool("force", false, "冲突项也让 hub 覆盖（本地改动会丢——这是唯一的静默覆盖出口，必须显式要求）")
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
		return ekiterrors.Newf("seed 目录不存在：%s（--repo 指向扁鹊仓根）", seedRoot)
	}

	// 基线（批次五百二十）：把「本地改过」变成可判事实——本地改过 + hub 也变
	// ⇒ 冲突显形、默认不覆盖，而不是像此前那样静默把人的改动冲掉。
	base := readSeedBase(seedRoot)
	var baseFiles map[string]string
	if base != nil {
		baseFiles = base.Files
	}
	var ops []syncOp
	var conflicts []syncConflict
	var quiet []string
	var packNames []string
	for name := range strings.SplitSeq(*packs, ",") {
		name = strings.TrimSpace(name)
		if name == "" || name == "_shared" || strings.HasPrefix(name, "_") {
			return ekiterrors.Newf("包名 %q 非法（保留名）", name)
		}
		src := filepath.Join(*hub, "packs", name)
		if _, err := os.Stat(filepath.Join(src, "pack.yaml")); err != nil {
			return ekiterrors.Newf("hub 包 %s 缺 pack.yaml：%s", name, src)
		}
		dst := filepath.Join(seedRoot, name)
		// 基线键是 seed 根相对路径；规划函数按包内相对路径查，故先切出本包的子表。
		var pkgBase map[string]string
		if baseFiles != nil {
			pkgBase = map[string]string{}
			prefix := name + "/"
			for k, v := range baseFiles {
				if strings.HasPrefix(k, prefix) {
					pkgBase[k[len(prefix):]] = v
				}
			}
		}
		plan, skipped, kept, conf, err := planDirSyncWithBase(src, dst, pkgBase)
		if err != nil {
			return err
		}
		if *force && len(conf) > 0 {
			// --force：让位给 hub 并重算（无基线计划 = 全对齐）。本地改动会丢，
			// 故这是唯一的静默覆盖出口，必须由人显式要求。
			freed := len(conf)
			plan, skipped, kept, conf, err = planDirSyncWithBase(src, dst, nil)
			if err != nil {
				return err
			}
			fmt.Printf("  --force：%s 的 %d 处冲突已按 hub 覆盖（本地改动丢弃）\n", name, freed)
		}
		for _, c := range conf {
			conflicts = append(conflicts, syncConflict{Rel: name + "/" + c.Rel, Detail: c.Detail})
		}
		packNames = append(packNames, name)
		ops = append(ops, plan...)
		for _, rel := range skipped {
			fmt.Printf("  跳过（链声明不降级：仓内已是 v3 图模型，hub 侧 v2 由装载期自动迁移兜住）: %s/%s\n", name, rel)
		}
		for _, rel := range kept {
			quiet = append(quiet, name+"/"+rel)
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
		return ekiterrors.Wrap(err, "skills-lock 写入失败")
	}
	for _, c := range conflicts {
		fmt.Println("  " + c.String())
	}
	// 静默放行必须显形：本地改过、hub 没动 ⇒ 原样保留。此前这条路什么都不打印，
	// 维护者看到的是「seed 与 hub 一致」，而两份内容其实不同——那句文案在撒谎。
	if len(quiet) > 0 {
		fmt.Printf("本地改过但 hub 未动的 %d 处：按独立演进原样保留（不覆盖、不计入计划）。\n", len(quiet))
		for _, rel := range quiet {
			fmt.Println("  保留 " + rel)
		}
	}
	if len(ops) == 0 && len(conflicts) == 0 {
		if len(quiet) == 0 {
			fmt.Println("seed 与 hub 一致，无操作（skills-lock.json 已核对）。")
		} else {
			fmt.Println("无待同步变更（本地改动见上，skills-lock.json 已核对）。")
		}
		return nil
	}
	if len(conflicts) > 0 {
		fmt.Printf("\n⚠️  %d 处冲突：这些文件本地改过、hub 侧也有新内容，本次**不覆盖**。\n", len(conflicts))
		fmt.Println("   要么把本地改动上游回 hub，要么加 --force 让 hub 版本覆盖本地（本地改动会丢）。")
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
	// 基线**只在 apply 成功后**写：dry-run 绝不碰它。若像 skills-lock 那样无条件刷，
	// 「本地改过」的痕迹就会在看计划的那一刻被洗白——那正是本批次要根治的形态。
	oldBase := map[string]string{}
	if base != nil {
		oldBase = base.Files
	}
	if err := writeSeedBase(seedRoot, refreshSeedBase(seedRoot, *hub, packNames, oldBase)); err != nil {
		return ekiterrors.Wrap(err, "基线写入失败")
	}
	// apply 后重刷：ADD/MOD 的文件此刻才在盘上，锁必须钉住新内容。
	if err := writeSkillsLock(seedRoot); err != nil {
		return ekiterrors.Wrap(err, "skills-lock 回刷失败")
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

// syncConflict 同步冲突：本地改过**且** hub 侧也有新内容。
//
// 为什么单列而不是照旧覆盖：这正是 AGENTS.md 记着的那个坑——「直接改 seed 会被同步
// 冲掉」。此前它无声无息，因为冲突与普通更新在计划里长得一样（都是一行 MOD）；更糟的
// 是 writeSkillsLock 在 **dry-run 也会重写锁**，于是「本地改过」的痕迹在你看计划的那一刻
// 就被洗白了，pack-lint 也不再红（它的判据是「当前内容 vs 锁」，锁一刷就对上）。
// ⇒ 本批次引入基线文件 .seed-base.json（只在 --apply 且成功后写），把「本地改过」
// 从一句提醒变成可判事实。
type syncConflict struct {
	Rel    string
	Detail string
}

func (c syncConflict) String() string { return "CONFLICT " + c.Rel + "（" + c.Detail + "）" }

// seedBaseName 基线文件名。以 . 开头：go:embed all:seed 会把隐藏文件一并嵌入
// （多几百字节，可接受），而装载器只认 pack.yaml / SKILL.md / agent.yaml，
// 不会被当成包内容。
const seedBaseName = ".seed-base.json"

// seedBase 上次同步时 hub 侧给的内容哈希（seed 根相对路径 → sha256）。
//
// 语义边界（别搞反）：它记的是**同步那一刻的源内容**，不是「当前内容」。若记当前
// 内容，本地一改基线就跟着变，冲突永远检测不出来——那正是 skills-lock 现在的行为，
// 也是它只能当完整性锚、当不了覆盖基线的根本原因。
type seedBase struct {
	Algorithm string            `json:"algorithm"`
	Files     map[string]string `json:"files"`
}

// readSeedBase 读基线；不存在或损坏 ⇒ nil（= 无基线 = 退化为旧的全对齐行为）。
//
// **损坏不报错是有意的**：基线是辅助信息，坏掉不该阻断同步；而且旧仓首次升级本来
// 就没有这个文件，那一步必须走「无基线」路径而不是失败。
func readSeedBase(seedRoot string) *seedBase {
	raw, err := os.ReadFile(filepath.Join(seedRoot, seedBaseName))
	if err != nil {
		return nil
	}
	var b seedBase
	if err := json.Unmarshal(raw, &b); err != nil || b.Files == nil {
		return nil
	}
	return &b
}

// writeSeedBase 写基线（**只在 apply 成功后**调用）。
func writeSeedBase(seedRoot string, files map[string]string) error {
	blob, err := json.MarshalIndent(seedBase{Algorithm: "sha256", Files: files}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(seedRoot, seedBaseName), append(blob, '\n'), 0o644)
}

// hashFileEquals 文件内容哈希是否等于给定 hex。
func hashFileEquals(path, wantHex string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return encoding.Sha256Hex(raw) == wantHex
}

// planDirSync 对齐 dst ≡ src（无基线版本）。保留给「无基线仓」与既有用例：
// 行为与引入基线之前**逐字一致**（ADD / MOD / DEL 全对齐）。
func planDirSync(src, dst string) ([]syncOp, []string, error) {
	ops, skipped, _, _, err := planDirSyncWithBase(src, dst, nil)
	return ops, skipped, err
}

// planDirSyncWithBase 基线感知的对齐计划。
//
// 判定顺序**不可调换**：
//  1. 目标不存在 ⇒ ADD；
//  2. 内容相同 ⇒ 无事；
//  3. 链声明降级 ⇒ skipped —— 这是**纪律跳过，不是本地覆盖**，必须排在冲突判定之前，
//     否则「仓内 v3 / hub v2」每天都会被误报一次冲突；
//  4. 基线里有该文件且本地内容 ≠ 基线 ⇒ **conflict**：既不排入 ops（不覆盖），
//     也不删（本地那份是人写的），只在计划里显形等人决定；
//  5. 其余 ⇒ MOD / DEL。
//
// base 为 nil ⇒ 跳过第 4 步（向后兼容：老仓第一次跑不会满屏冲突）。
//
// 返回值第 3 项 quiet 是**被静默放行的本地改动**（本地改过但 hub 没动）。它不是冲突、
// 不进计划，但**必须有账**：完全静默会让维护者以为自己的改动被同步走了，而它其实
// 原样留在盘上；反过来把它报成冲突又会把冲突列表变成噪声。⇒ 单列出来只做陈述。
func planDirSyncWithBase(src, dst string, base map[string]string) ([]syncOp, []string, []string, []syncConflict, error) {
	strip := func(rel string) bool { return rel == "provenance.json" }
	srcFiles := map[string]bool{}
	var ops []syncOp
	// skipped 记录「因纪律不降级而跳过」的文件（要在计划里显形，不能静默）。
	var skipped []string
	// quiet 记录「本地改过但 hub 没动 ⇒ 按独立演进原样保留」的文件（同样要显形）。
	var quiet []string
	var conflicts []syncConflict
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
			return nil
		}
		if sameFile(p, target) {
			return nil
		}
		// ⭐ 链声明**不降级**：仓内 chain.yaml 已按本仓纪律升到 v3 图模型，而 hub 侧
		// 仍是 v2（那边由**装载期自动迁移**兜住）。若照常同步 ⇒ 仓内被降回 v2 ⇒ 破
		// chain-spec-v3 纪律门禁。⇒ 源侧 v2 且目标侧已 v3 ⇒ 跳过（内容差异是设计内的）。
		if rel == "chain.yaml" && chainSpecWouldDowngrade(p, target) {
			skipped = append(skipped, rel)
			return nil
		}
		if base != nil {
			if prev, ok := base[rel]; ok && !hashFileEquals(target, prev) {
				// 本地内容 ≠ 基线 ⇒ 本地改过。但**改了不等于冲突**：还要看 hub 侧
				// 有没有新内容。hub 当前内容 == 基线 ⇒ hub 没动，本地改动是独立演进
				// ⇒ 静默放行（既不覆盖也不报警）。少了这一层，任何本地改动都会在
				// 每次同步里被报一次冲突，冲突列表随即变成噪声、没人再看。
				if hashFileEquals(p, prev) {
					quiet = append(quiet, rel)
					return nil
				}
				conflicts = append(conflicts, syncConflict{
					Rel:    rel,
					Detail: "本地已改（与上次同步基线不符）且 hub 侧也有新内容；默认不覆盖",
				})
				return nil
			}
		}
		ops = append(ops, syncOp{kind: "MOD", src: p, dst: target})
		return nil
	})
	if err != nil {
		return nil, nil, nil, nil, err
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
			if srcFiles[rel] {
				return nil
			}
			if base != nil {
				if prev, ok := base[rel]; ok && !hashFileEquals(p, prev) {
					conflicts = append(conflicts, syncConflict{
						Rel:    rel,
						Detail: "hub 侧已无此文件，但本地改过；默认不删除",
					})
					return nil
				}
			}
			ops = append(ops, syncOp{kind: "DEL", dst: p})
			return nil
		})
		if err != nil {
			return nil, nil, nil, nil, err
		}
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i].dst < ops[j].dst })
	return ops, skipped, quiet, conflicts, nil
}

// refreshSeedBase 重算基线：本次涉及的包里，**与 hub 源内容相同**的文件记为新基线；
// 其余（冲突保留的本地件 / 链声明 skipped）保留旧基线不动——冲突没解决就该持续可见。
// 已在盘上消失的文件从基线移除（否则下次会拿一个不存在的路径永判冲突）。
func refreshSeedBase(seedRoot, hub string, packNames []string, old map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range old {
		out[k] = v
	}
	for _, name := range packNames {
		srcRoot := filepath.Join(hub, "packs", name)
		dstRoot := filepath.Join(seedRoot, name)
		_ = filepath.WalkDir(dstRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == ".DS_Store" {
				return nil
			}
			rel, relErr := filepath.Rel(dstRoot, p)
			if relErr != nil {
				return nil
			}
			rel = filepath.ToSlash(rel)
			srcPath := filepath.Join(srcRoot, rel)
			if fileExists(srcPath) && sameFile(srcPath, p) {
				if raw, readErr := os.ReadFile(srcPath); readErr == nil {
					out[name+"/"+rel] = encoding.Sha256Hex(raw)
				}
			}
			return nil
		})
		prefix := name + "/"
		for k := range out {
			if strings.HasPrefix(k, prefix) && !fileExists(filepath.Join(seedRoot, k)) {
				delete(out, k)
			}
		}
	}
	return out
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
