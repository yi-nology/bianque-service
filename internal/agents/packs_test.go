package agents

import (
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// mf 构造 MapFS 文件项。
func mf(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

// load 测试便捷解构（批次五十三 LoadExperts 容器化）：成功路径取四件套，失败即 Fatal。
func load(t *testing.T, fsys fs.FS, maxDepth int) (*Registry, *RoutingTable, []PackMeta, []string) {
	t.Helper()
	out, err := LoadExperts(fsys, maxDepth)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return out.Reg, out.Table, out.Metas, out.Warnings()
}

// packFS 最小双包布局：os-basics（专家+1 消歧）+ k8s（1 专家），覆盖加载器主路径。
// 校验矩阵要求 P0-P4 每级有覆盖且 P0-P5 不得路由 stub——覆盖条目用 kind=engine 桩。
func packFS() fstest.MapFS {
	return fstest.MapFS{
		"_shared/agents.yaml":           mf("api_version: 1\nroute_groups: [storage, container, system, security, tooling, knowledge]\n"),
		"_shared/scheduler.yaml":        mf("slug: workflow/ops-scheduler\nname: 调度\nlayer: primary\nkind: engine\ndispatch_allow: []\n"),
		"_shared/fault-diagnosis.yaml":  mf("slug: workflow/fault-diagnosis\nname: 故障诊断\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-plan.yaml":        mf("slug: workflow/heal-plan\nname: 方案\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/heal-execute.yaml":     mf("slug: workflow/heal-execute\nname: 执行器\nlayer: flow\nkind: engine\npluggable: false\n"),
		"_shared/change-control.yaml":   mf("slug: compliance/change-control\nname: 变更管控\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/post-verify.yaml":      mf("slug: compliance/post-verify\nname: 处置验证\nlayer: governance\nkind: engine\npluggable: false\n"),
		"_shared/ask-ops.yaml":          mf("slug: platform/ask-ops\nname: 采集问答\nlayer: support\nkind: engine\npluggable: false\n"),
		"_shared/security-guard.yaml":   mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\npluggable: false\nroute_priority: P0\nroute_group: security\nroute_keywords: [入侵检测]\n"),
		"os-basics/pack.yaml":           mf("api_version: 1\nname: os-basics\nversion: 1.0.0\n"),
		"os-basics/disk/agent.yaml":     mf("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: stub\npluggable: false\nroute_priority: P6\nroute_group: storage\nsymptoms: [磁盘满]\n"),
		"os-basics/net/agent.yaml":      mf("slug: specialists/net\nname: 网络\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: system\nsymptoms: [断网]\n"),
		"os-basics/patrol/agent.yaml":   mf("slug: workflow/system-patrol\nname: 巡检\nlayer: flow\nkind: engine\npluggable: false\nroute_priority: P1\nroute_group: system\nroute_keywords: [全身体检]\n"),
		"os-basics/tune/agent.yaml":     mf("slug: specialists/tune\nname: 调优\nlayer: expert\nkind: engine\nroute_priority: P2\nroute_group: system\nroute_keywords: [性能调优]\n"),
		"os-basics/plan/agent.yaml":     mf("slug: specialists/plan\nname: 方案\nlayer: expert\nkind: engine\nroute_priority: P3\nroute_group: tooling\nroute_keywords: [修复方案]\n"),
		"os-basics/kb/agent.yaml":       mf("slug: specialists/kb\nname: 知识\nlayer: expert\nkind: engine\nroute_priority: P4\nroute_group: knowledge\nroute_keywords: [知识库检索]\n"),
		"os-basics/disambiguation.yaml": mf("disambiguation:\n  - keyword: 检查\n    rules:\n      - {context: [\"*\"], target: specialists/disk, note: 兜底}\n"),
		"k8s/pack.yaml":                 mf("api_version: 1\nname: k8s\nversion: 0.1.0\n"),
		"k8s/pod/agent.yaml":            mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: container\nsymptoms: [pod重启]\n"),
	}
}

func TestLoadExpertsHappyPath(t *testing.T) {
	reg, tbl, metas, warns := load(t, packFS(), 5)
	if len(warns) != 0 {
		t.Fatalf("意外警告: %v", warns)
	}
	if len(metas) != 2 {
		t.Fatalf("metas=%v", metas)
	}
	if reg.PackOf("specialists/pod") != "k8s" || reg.PackOf("specialists/disk") != "os-basics" {
		t.Fatalf("PackOf 归属错误: pod=%v disk=%v", reg.PackOf("specialists/pod"), reg.PackOf("specialists/disk"))
	}
	if _, ok := tbl.BySlug("specialists/disk"); !ok {
		t.Fatal("disk 未登记路由")
	}
	// 注册即授权：主调度器 dispatch_allow 自动并入全部路由条目。
	sched, _ := reg.Get("workflow/ops-scheduler")
	if len(sched.DispatchAllow) != 8 {
		t.Fatalf("auto-grant 失败: %v", sched.DispatchAllow)
	}
	// 消歧闭包锁：disk 显式 pluggable:false。
	d, _ := reg.Get("specialists/disk")
	if !d.Locked() {
		t.Fatal("disk 应为锁定（显式 pluggable:false）")
	}
	// 条目排序确定性：同优先级按（包名, 声明序）。
	var order []string
	for _, e := range tbl.Entries() {
		order = append(order, e.Slug)
	}
	want := "specialists/security-guard,workflow/system-patrol,specialists/tune,specialists/plan,specialists/kb,specialists/pod,specialists/disk,specialists/net"
	if strings.Join(order, ",") != want {
		t.Fatalf("条目顺序非确定: %v", order)
	}
}

func TestLoadExpertsAPIVersionGate(t *testing.T) {
	bad := fstest.MapFS{
		"_shared/agents.yaml": mf("api_version: 1\nroute_groups: [storage]\n"),
		"p/pack.yaml":         mf("api_version: 2\nname: p\nversion: 1.0.0\n"),
	}
	if _, err := LoadExperts(bad, 5); err == nil || !strings.Contains(err.Error(), "api_version") {
		t.Fatalf("api_version 门未拦截: %v", err)
	}
}

func TestLoadExpertsWorkflowReserved(t *testing.T) {
	bad := packFS()
	bad["k8s/chain/agent.yaml"] = mf("slug: workflow/k8s-chain\nname: 链\nlayer: flow\nkind: engine\n")
	_, err := LoadExperts(bad, 5)
	if err == nil || !strings.Contains(err.Error(), "workflow/") {
		t.Fatalf("workflow/ 保留命名空间未拦截: %v", err)
	}
}

func TestLoadExpertsSameLayerConflict(t *testing.T) {
	bad := packFS()
	bad["k8s/dup/agent.yaml"] = mf("slug: specialists/dup\nname: 重\nlayer: expert\nkind: stub\nroute_priority: P6\nroute_group: container\nsymptoms: [磁盘满]\n")
	_, err := LoadExperts(bad, 5)
	if err == nil || !strings.Contains(err.Error(), "磁盘满") {
		t.Fatalf("同层 symptoms 跨包重复未拦截: %v", err)
	}
}

func TestLoadExpertsCrossLayerWarn(t *testing.T) {
	fs2 := packFS()
	fs2["k8s/pod/agent.yaml"] = mf("slug: specialists/pod\nname: Pod\nlayer: expert\nkind: engine\nroute_priority: P2\nroute_group: container\nroute_keywords: [磁盘满]\n")
	out, err := LoadExperts(fs2, 5)
	if err != nil {
		t.Fatalf("跨层重复不应失败: %v", err)
	}
	if len(out.Warnings()) == 0 {
		t.Fatal("跨层重复未产生警告")
	}
}

func TestLoadExpertsDisambigKeywordCrossPack(t *testing.T) {
	bad := packFS()
	bad["k8s/disambiguation.yaml"] = mf("disambiguation:\n  - keyword: 检查\n    rules:\n      - {context: [\"*\"], target: specialists/pod, note: 兜底}\n")
	if _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("消歧 keyword 跨包重复未拦截")
	}
}

func TestLoadExpertsClosureAutoLock(t *testing.T) {
	// 硬规则 target（fault-diagnosis）未显式锁定 → 自动闭锁 + 警告（不 fail 装包）。
	fs2 := packFS()
	fs2["_shared/fault-diagnosis.yaml"] = mf("slug: workflow/fault-diagnosis\nname: 故障诊断\nlayer: flow\nkind: engine\n")
	out, err := LoadExperts(fs2, 8)
	if err != nil {
		t.Fatalf("自动闭锁不应失败: %v", err)
	}
	reg, warns := out.Reg, out.Warnings()
	d, _ := reg.Get(HardRuleTarget)
	if !d.Locked() {
		t.Fatal("被硬规则引用的 def 未自动闭锁")
	}
	found := false
	for _, w := range warns {
		if strings.Contains(w, HardRuleTarget) {
			found = true
		}
	}
	if !found {
		t.Fatalf("自动闭锁未产生警告: %v", warns)
	}
	// 消歧 target 不闭锁（闸门 2 跳过落兜底已自洽）——disk 显式 false 之外，net 未被锁。
	net, _ := reg.Get("specialists/net")
	if net.Locked() {
		t.Fatal("消歧 target 不应被闭包锁定（禁用=接受兜底语义）")
	}
	// P0 红线条目未锁定 → 校验失败。
	fs3 := packFS()
	fs3["_shared/security-guard.yaml"] = mf("slug: specialists/security-guard\nname: 安全\nlayer: expert\nkind: engine\nroute_priority: P0\nroute_group: security\nroute_keywords: [入侵检测]\n")
	if _, err := LoadExperts(fs3, 8); err == nil || !strings.Contains(err.Error(), "P0") {
		t.Fatalf("P0 未锁定未拦截: %v", err)
	}
}

func TestLoadExpertsPathEscape(t *testing.T) {
	bad := packFS()
	bad["os-basics/disk/agent.yaml"] = mf("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: llm\nprompt_file: ../../etc/passwd\nmax_iterations: 3\n")
	if _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("prompt_file 路径逃逸未拦截")
	}
}

func TestLoadExpertsMissingPrompt(t *testing.T) {
	bad := packFS()
	bad["os-basics/disk/agent.yaml"] = mf("slug: specialists/disk\nname: 磁盘\nlayer: expert\nkind: llm\nprompt_file: prompt.md\nmax_iterations: 3\n")
	if _, err := LoadExperts(bad, 5); err == nil {
		t.Fatal("llm prompt 文件缺失未拦截")
	}
}

// 平台级专家目录（_shared/<dir>/agent.yaml）：创建接口 pack=_shared 的落点，
// 加载器必须装载（def + 路由条目 + prompt 文件）——此前只扫 _shared 平铺 yaml，
// 写进子目录的专家会「reload 成功但永不进注册表」。
func TestLoadExpertsSharedSubdirExpert(t *testing.T) {
	fsys := packFS()
	fsys["_shared/sre/agent.yaml"] = mf("slug: specialists/sre\nname: SRE\nlayer: expert\nkind: llm\ntemperature: 0.2\nmax_iterations: 24\nprompt_file: prompt.md\npluggable: true\nroute_priority: P6\nroute_group: system\nroute_keywords: [SRE 值班]\n")
	fsys["_shared/sre/prompt.md"] = mf("你是 SRE 运维工程师。")
	reg, tbl, _, _ := load(t, fsys, 5)
	if got := reg.PackOf("specialists/sre"); got != "_shared" {
		t.Fatalf("平台级子目录专家归属应为 _shared，got %q", got)
	}
	if _, ok := tbl.BySlug("specialists/sre"); !ok {
		t.Fatal("平台级子目录专家未登记路由")
	}
	def, ok := reg.Get("specialists/sre")
	if !ok || def.Name != "SRE" {
		t.Fatalf("平台级子目录专家未注册: %+v", def)
	}
}

// TestLoadExpertsSeedReal 真实 seed 全量加载守门：迁移内容与加载器契约的回归锚点。
func TestLoadExpertsSeedReal(t *testing.T) {
	out, err := LoadExperts(os.DirFS("seed"), 8)
	if err != nil {
		t.Fatalf("seed 加载失败: %v", err)
	}
	reg, tbl, metas := out.Reg, out.Table, out.Metas
	if len(reg.Slugs()) != 46 {
		t.Fatalf("seed slug 数应为 46（33 见前史 + 批六百四十三基础包内嵌：db-ops/docker-ops/mw-ops/nginx-ops/obs-ops/k8s-ops/cicd-ops/web-ops 八包 seed-sync 带入=10 个 imports/* 分析师（docker/cache/mq/pipeline/obs/k8s-workload/web-inspector/nginx/pg/mysql）+ 4 条例检链链顶 workflow/*（db/mw/obs/k8s 例检）[2026-11-21 用户令基础插件 hub→本地，hub 侧同批删除] − 批六百六十一 obs-insight 包退役删除 1 个 imports/obs-insight-analyst [2026-11-23 用户令删除，seed 目录同批摘除]）: %d", len(reg.Slugs()))
	}
	// 批六百六十一：obs-insight 包退役删除（用户令）——原「未登记即红」翻转为钉「不得回潮」。
	if _, ok := reg.Get("imports/obs-insight-analyst"); ok {
		t.Fatal("imports/obs-insight-analyst 不应登记（obs-insight 包已退役删除，批六百六十一）")
	}
	if _, ok := reg.Get("imports/om-gitlab-ci-analyst"); !ok {
		t.Fatal("imports/om-gitlab-ci-analyst 未登记（om-gitlab-ci seed-sync）")
	}
	if _, ok := reg.Get("imports/zentao-pm-analyst"); !ok {
		t.Fatal("imports/zentao-pm-analyst 未登记（zentao-mini seed-sync）")
	}
	if _, ok := reg.Get("imports/starter-analyst"); !ok {
		t.Fatal("imports/starter-analyst 未登记（chain-starter seed-sync）")
	}
	if _, ok := tbl.BySlug("specialists/k8s-health"); !ok {
		t.Fatal("specialists/k8s-health 未登记路由（k8s-pack seed 归位）")
	}
	if _, ok := tbl.BySlug("platform/monitoring"); !ok {
		t.Fatal("platform/monitoring 未登记路由（A5 监控数据平面）")
	}
	if _, ok := tbl.BySlug("specialists/security-assistant"); !ok {
		t.Fatal("security-assistant 未登记路由")
	}
	// 平台固定锁/闭包锁/红线锁抽查。
	for _, slug := range []string{"platform/ask-ops", "workflow/fault-diagnosis", "specialists/security-assistant",
		"workflow/system-patrol", "workflow/heal-plan", "workflow/heal-execute", "compliance/change-control", "compliance/post-verify"} {
		def, ok := reg.Get(slug)
		if !ok {
			t.Fatalf("%s 未注册", slug)
		}
		if !def.Locked() {
			t.Fatalf("%s 应为锁定", slug)
		}
	}
	// prompt 资产可达（包内相对 + _shared 交叉引用）。
	if _, err := reg.Prompt("specialists/io-analysis"); err != nil {
		t.Fatalf("io-analysis prompt 读取失败: %v", err)
	}
	if _, err := reg.Prompt("platform/ask-ops"); err != nil {
		t.Fatalf("ask-ops prompt 读取失败: %v", err)
	}
	found := false
	for _, m := range metas {
		if m.Name == "os-basics" {
			found = true
		}
	}
	if !found {
		t.Fatal("os-basics 包元数据缺失")
	}
}

// TestPackSourceProvenance 包来源判定（批次五十三）：provenance.json 存在=market
// （Origin 取 base_url 域名），缺省=core——市场运行时按此裁决可卸载性。
func TestPackSourceProvenance(t *testing.T) {
	fs := packFS()
	fs["k8s/provenance.json"] = mf(`{"base_url": "https://openocta.com", "employees": []}`)
	_, _, metas, _ := load(t, fs, 5)
	byDir := map[string]PackMeta{}
	for _, m := range metas {
		byDir[m.Dir] = m
	}
	if got := byDir["k8s"]; got.Source != PackSourceMarket || got.Origin != "openocta.com" {
		t.Fatalf("k8s 应为 market/openocta.com: %+v", got)
	}
	if got := byDir["os-basics"]; got.Source != PackSourceCore || got.Origin != "" {
		t.Fatalf("os-basics 应为 core 无 Origin: %+v", got)
	}
	// 坏 provenance.json：存在仍判 market（文件是 convert 管线的产物标记），
	// 但 Origin 损失（溯源尽力而为，不因溯源文件坏而拒包）。
	fs["k8s/provenance.json"] = mf(`not-json`)
	_, _, metas2, _ := load(t, fs, 5)
	for _, m := range metas2 {
		if m.Dir == "k8s" && (m.Source != PackSourceMarket || m.Origin != "") {
			t.Fatalf("坏 provenance 应为 market 且无 Origin: %+v", m)
		}
	}
}

// TestLoadOutcomeDiagnostics 结构化诊断的码与线缆渲染："code: message" 前缀保序。
func TestLoadOutcomeDiagnostics(t *testing.T) {
	fs := packFS()
	// optional 引用缺失 → 诊断码 skill_ref_optional_dropped。
	fs["os-basics/ghostdep/agent.yaml"] = mf("slug: specialists/ghostdep\nname: 幽\nlayer: expert\nkind: stub\nskills:\n  - {name: phantom, optional: true}\n")
	out, err := LoadExperts(fs, 5)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	hit := false
	for _, d := range out.Diag {
		if d.Code == DiagSkillRefOptionalDropped && d.Pack == "os-basics" && d.Severity == "warning" {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("缺 skill_ref_optional_dropped 诊断: %+v", out.Diag)
	}
	warns := out.Warnings()
	if len(warns) != len(out.Diag) || !strings.Contains(warns[0], DiagSkillRefOptionalDropped+": ") {
		t.Fatalf("Warnings 线缆渲染应带码前缀: %v", warns)
	}
}

func TestPlugboard(t *testing.T) {
	p := NewPlugboard([]string{"a", "b"}, map[string]bool{"b": true, "ghost": true})
	if !p.Enabled("a") || p.Enabled("b") {
		t.Fatal("plug 启停语义错误")
	}
	if !p.Enabled("unknown") {
		t.Fatal("未登记 slug 应视为启用（注册表是它的错误路径）")
	}
	if len(p.Disabled()) != 1 || p.Disabled()[0] != "b" {
		t.Fatalf("Disabled 应剔除未登记项: %v", p.Disabled())
	}
	var nilPlug *Plugboard
	if !nilPlug.Enabled("a") {
		t.Fatal("nil plug 应全启用")
	}
}

// TestChainKeywordConflict 链路由词与专家关键词跨包同层重复 → 校验失败（链不能绕过冲突纪律）。
func TestChainKeywordConflict(t *testing.T) {
	bad := packFS()
	bad["k8s/chain.yaml"] = mf("slug: workflow/k8s-diagnosis\nname: K8s链\nroute_priority: P0\nroute_group: container\nroute_keywords: [入侵检测]\nsteps:\n  - agent: specialists/pod\n    instruction: \"x {{input}}\"\n")
	if _, err := LoadExperts(bad, 8); err == nil {
		t.Fatal("链路由词与专家同层重复未拦截")
	}
	// 跨层重复（链词为 P2 独有词与专家 P0 词不同）→ 不失败即可路由
	okfs := packFS()
	okfs["k8s/chain.yaml"] = mf("slug: workflow/k8s-diagnosis\nname: K8s链\nroute_priority: P1\nroute_group: container\nroute_keywords: [k8s诊断]\nsteps:\n  - agent: specialists/pod\n    instruction: \"采集 {{input}}\"\n")
	reg, tbl, _, warns := load(t, okfs, 8)
	if _, ok := tbl.BySlug("workflow/k8s-diagnosis"); !ok {
		t.Fatal("链路由条目未登记")
	}
	// 链 def 合成：engine/flow + 步骤权限边
	cd, _ := reg.Get("workflow/k8s-diagnosis")
	if cd.Kind != KindEngine || !slices.Contains(cd.DispatchAllow, "specialists/pod") {
		t.Fatalf("链合成 def 异常: %+v", cd)
	}
	_ = warns
}

// TestAutoGrantVerdictJudge 包链顶装载期自动授予合议派发边（spec 2026-09-15-verdict-judge
// Task 7）：加边、幂等、warn 留痕三点断言；judge 未注册时静默跳过由 packFS 系测试
// （无 verdict-judge 装载零警告）间接覆盖。
func TestAutoGrantVerdictJudge(t *testing.T) {
	reg, err := NewRegistry([]*AgentDef{
		{Slug: "pack/demo-chain", Name: "演示链", Layer: "flow", Kind: KindEngine,
			DispatchAllow: []string{"specialists/memory-analysis"}},
		{Slug: "specialists/memory-analysis", Name: "记忆分析", Layer: "expert", Kind: KindEngine},
		{Slug: JudgeWorkflowSlug, Name: "结论合议", Layer: "flow", Kind: KindEngine},
	}, 4)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	chains := map[string]*ChainDef{"pack/demo-chain": {Slug: "pack/demo-chain"}}
	dgs := &diagSink{}
	autoGrantVerdictJudge(reg, chains, dgs)
	def, _ := reg.Get("pack/demo-chain")
	if !slices.Contains(def.DispatchAllow, JudgeWorkflowSlug) {
		t.Fatalf("链顶应自动获得合议边: %v", def.DispatchAllow)
	}
	if len(dgs.items) == 0 {
		t.Fatal("自动授权必须留 warn 痕")
	}
	autoGrantVerdictJudge(reg, chains, dgs) // 幂等：重复装载不得重复加边
	def, _ = reg.Get("pack/demo-chain")
	count := 0
	for _, s := range def.DispatchAllow {
		if s == JudgeWorkflowSlug {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("重复装载不得重复加边: %d", count)
	}
}
