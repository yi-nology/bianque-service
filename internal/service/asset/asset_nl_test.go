package asset

// 一句话创建资产单测（批次四百六十三）：假模型桩 + llm.NewStaticRouter——钉住
// 四件事：①生成产物用**同源校验器**校验（skillkit frontmatter / agents 结构体）；
// ②校验不过自修一轮，仍不过回显修复轮清单；③跨包路由关键词冲突在草稿期拦下
// （加载期它是整包加载失败⇒平台起不来）；④查重在草稿层显形（不拖到落盘才 409）。
//
// LLM 真实生成质量由生产实弹验证；单测钉行为契约。

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	einoschema "github.com/cloudwego/eino/schema"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// assetStubModel 固定回复的桩模型（Generate+Stream 双实现）。
type assetStubModel struct{ reply string }

func (m *assetStubModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil
}

func (m *assetStubModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}

// assetSeqModel 按调用次序换剧本的桩（自修轮测试：首轮坏稿、修复轮好稿）。
type assetSeqModel struct {
	replies []string
	calls   int
}

func (m *assetSeqModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	i := m.calls
	m.calls++
	if i >= len(m.replies) {
		i = len(m.replies) - 1
	}
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.replies[i]}, nil
}

func (m *assetSeqModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.replies[0]}, nil)
	sw.Close()
	return sr, nil
}

// 合法草稿样本（各类型一份）。
const (
	goodSkillDoc = `---
name: sql-injection-audit
description: 检查 SQL 注入风险
mode: on_demand
version: 0.1.0
maturity: experimental
---

# SQL 注入审计

## 症状

- 出现拼接查询的报错

## 排查步骤

1. 搜拼接点
`
	goodExpertDoc = `agent:
  slug: specialists/redis-check
  name: Redis 检查Agent
  layer: expert
  kind: llm
  prompt_file: prompt.md
route:
  route_priority: P3
  route_keywords:
  - redis慢查询
  route_group: storage
prompt: |
  你是 Redis 检查Agent，负责只读巡检 Redis 实例。
`
	goodPackDoc = `api_version: 1
name: redis-toolkit
version: 0.1.0
description: Redis 运维工具包
`
)

func newAssetSvc(t *testing.T, mdl einomodel.BaseChatModel, expertsDir string) *AssetSvc {
	t.Helper()
	svc := NewAssetSvc(expertsDir)
	svc.SetNlLLM(llm.NewStaticRouter(mdl))
	svc.SetNlPacks(func() []string { return []string{"redis-toolkit"} })
	return svc
}

// 未装配（LLM 缺失）⇒ 报错而不是静默返回空草稿。
func TestAssetNlNotAssembled(t *testing.T) {
	svc := NewAssetSvc("")
	if _, err := svc.NlDraft(context.Background(), "建个技能", TypeSkill, ""); err == nil {
		t.Fatal("未装配 LLM 时应报错（nil 静默返回=草稿看着像成功）")
	}
}

// 入参守卫：空文本 / 类型非法 / 超长。
func TestAssetNlGuards(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodSkillDoc}, "")
	if _, err := svc.NlDraft(context.Background(), "  ", TypeSkill, ""); err == nil {
		t.Fatal("空描述应报错")
	}
	if _, err := svc.NlDraft(context.Background(), "建个技能", "unknown", ""); err == nil {
		t.Fatal("未知类型应报错")
	}
	if _, err := svc.NlDraft(context.Background(), strings.Repeat("字", maxIntentRunes+1), TypeSkill, ""); err == nil {
		t.Fatal("超长描述应报错")
	}
}

// skill 草稿：合法产物 ⇒ ok；frontmatter 缺 name ⇒ issues。
func TestAssetNlSkillDraft(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodSkillDoc}, "")
	d, err := svc.NlDraft(context.Background(), "建个检查 SQL 注入的技能", TypeSkill, "")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Type != TypeSkill || d.Name != "sql-injection-audit" {
		t.Fatalf("合法技能草稿应 ok 且取到 name: %+v", d)
	}
	if !strings.Contains(d.Content, "sql-injection-audit") {
		t.Fatalf("草稿正文应含完整 SKILL.md: %q", d.Content)
	}

	bad := newAssetSvc(t, &assetStubModel{reply: "---\ndescription: 缺 name\n---\n\n正文\n"}, "")
	d2, err := bad.NlDraft(context.Background(), "建个技能", TypeSkill, "")
	if err != nil {
		t.Fatal(err)
	}
	if d2.OK || len(d2.Issues) == 0 {
		t.Fatalf("缺 name 的技能草稿应回显问题清单: %+v", d2)
	}
}

// 自修轮：首稿坏 → 修复稿好 ⇒ ok=true，且恰好 2 次 LLM 调用。
func TestAssetNlSelfRepair(t *testing.T) {
	mdl := &assetSeqModel{replies: []string{
		"---\ndescription: 缺 name\n---\n\n坏稿\n",
		goodSkillDoc,
	}}
	svc := newAssetSvc(t, mdl, "")
	d, err := svc.NlDraft(context.Background(), "建个技能", TypeSkill, "")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 {
		t.Fatalf("首稿失败应触发自修轮（2 次 LLM 调用），实 calls=%d", mdl.calls)
	}
	if !d.OK || d.Name != "sql-injection-audit" {
		t.Fatalf("修复稿应 ok: %+v", d)
	}
}

// 修复轮仍失败：以**修复轮**清单回显（不是首稿清单），ok=false。
func TestAssetNlRepairStillBad(t *testing.T) {
	mdl := &assetSeqModel{replies: []string{
		"---\ndescription: 缺 name\nmode: on_demand\nversion: 0.1.0\nmaturity: experimental\n---\n\n首稿坏\n",
		"---\nname: STILL_BAD_NAME\ndescription: 大写名非法\nmode: on_demand\nversion: 0.1.0\nmaturity: experimental\n---\n\n修复稿也坏\n",
	}}
	svc := newAssetSvc(t, mdl, "")
	d, err := svc.NlDraft(context.Background(), "建个技能", TypeSkill, "")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 || d.OK || len(d.Issues) == 0 {
		t.Fatalf("修复稿仍坏应回显清单且 ok=false: calls=%d %+v", mdl.calls, d)
	}
	if !strings.Contains(strings.Join(d.Issues, "\n"), "STILL_BAD_NAME") {
		t.Fatalf("清单应以修复轮为准: %+v", d.Issues)
	}
	if !strings.Contains(d.Message, "自动重试") {
		t.Fatalf("话术应标注已自动重试: %q", d.Message)
	}
}

// expert 草稿：合法 ⇒ ok，且 agent.yaml 与 prompt.md 分列（Content/Prompt 两字段）。
func TestAssetNlExpertDraft(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodExpertDoc}, "")
	d, err := svc.NlDraft(context.Background(), "造个 Redis 巡检专家", TypeExpert, "")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Name != "specialists/redis-check" {
		t.Fatalf("合法专家草稿应 ok 且取到 slug: %+v", d)
	}
	if !strings.Contains(d.Content, "route_keywords") {
		t.Fatalf("agent.yaml 应含路由段（落盘要扁平合并）: %q", d.Content)
	}
	if !strings.Contains(d.Prompt, "只读巡检") {
		t.Fatalf("prompt 应独立成字段: %q", d.Prompt)
	}
}

// expert 草稿：slug 占用 workflow/ 保留命名空间 ⇒ 拦下（加载期会判失败）。
//
// ⚠️ 断言只认「保留命名空间」这条消息：`workflow/custom/x` 同时也**不匹配 slug 格式**
// （三段），所以若断言只判"issues 非空"或判"含 workflow/"，会被「slug 格式非法」那条
// 误命中 ⇒ 关掉命名空间检查用例照样绿（变异打不死=判据无牙）。
func TestAssetNlExpertReservedNamespace(t *testing.T) {
	bad := strings.Replace(goodExpertDoc, "specialists/redis-check", "workflow/custom/x", 1)
	svc := newAssetSvc(t, &assetStubModel{reply: bad}, "")
	d, err := svc.NlDraft(context.Background(), "造个专家", TypeExpert, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || !strings.Contains(strings.Join(d.Issues, "\n"), "保留命名空间") {
		t.Fatalf("workflow/ 命名空间应被**保留命名空间**那条拦下: %+v", d)
	}
}

// 跨包路由关键词冲突预检：加载期是**整包加载失败**⇒平台起不来，草稿期必须拦下。
func TestAssetNlExpertRouteConflict(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodExpertDoc}, "")
	svc.SetNlRoutes(func() map[string]agents.RouteOwner {
		return map[string]agents.RouteOwner{
			"redis慢查询": {Pack: "other-pack", Slug: "specialists/other", Priority: "P3"},
		}
	})
	d, err := svc.NlDraft(context.Background(), "造个专家", TypeExpert, "redis-toolkit")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || !strings.Contains(strings.Join(d.Issues, "\n"), "redis慢查询") {
		t.Fatalf("跨包同优先级关键词冲突应被拦下: %+v", d)
	}
}

// expert 草稿：route_group 非法 ⇒ 拦下（加载期是**整包加载失败**⇒平台起不来，
// 且那时用户只看到「重载失败」，真因被拍平 ⇒ 草稿期就该说清合法值）。
func TestAssetNlExpertRouteGroupInvalid(t *testing.T) {
	bad := strings.Replace(goodExpertDoc, "route_group: storage", "route_group: redis", 1)
	svc := newAssetSvc(t, &assetStubModel{reply: bad}, "")
	svc.SetNlGroups(func() []string { return []string{"storage", "network"} })
	d, err := svc.NlDraft(context.Background(), "造个专家", TypeExpert, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || !strings.Contains(strings.Join(d.Issues, "\n"), "route_group 非法") {
		t.Fatalf("非法 route_group 应被拦下: %+v", d)
	}
}

// 同包重复**不拦**（判据单源：加载期同包重复不失败，只有跨包同优先级才失败）。
func TestAssetNlExpertSamePackNoConflict(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodExpertDoc}, "")
	svc.SetNlRoutes(func() map[string]agents.RouteOwner {
		return map[string]agents.RouteOwner{
			"redis慢查询": {Pack: "redis-toolkit", Slug: "specialists/other", Priority: "P3"},
		}
	})
	d, err := svc.NlDraft(context.Background(), "造个专家", TypeExpert, "redis-toolkit")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK {
		t.Fatalf("同包重复不应拦下（与加载期判据同口径）: %+v", d)
	}
}

// pack 草稿：api_version 必须是 1。
func TestAssetNlPackDraft(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: goodPackDoc}, "")
	d, err := svc.NlDraft(context.Background(), "建个 Redis 工具包", TypePack, "")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Name != "redis-toolkit" {
		t.Fatalf("合法包草稿应 ok 且取到 name: %+v", d)
	}
	bad := newAssetSvc(t, &assetStubModel{reply: "api_version: 2\nname: x-pkg\nversion: 0.1.0\ndescription: d\n"}, "")
	d2, err := bad.NlDraft(context.Background(), "建个包", TypePack, "")
	if err != nil {
		t.Fatal(err)
	}
	if d2.OK || !strings.Contains(strings.Join(d2.Issues, "\n"), "api_version") {
		t.Fatalf("api_version≠1 应被拦下: %+v", d2)
	}
}

// 查重在草稿层显形：同名技能目录已存在 ⇒ issues（不拖到落盘才 409）。
func TestAssetNlSkillDuplicate(t *testing.T) {
	dir := t.TempDir()
	sk := filepath.Join(dir, "redis-toolkit", "skills", "sql-injection-audit")
	if err := os.MkdirAll(sk, 0o755); err != nil {
		t.Fatal(err)
	}
	svc := newAssetSvc(t, &assetStubModel{reply: goodSkillDoc}, dir)
	d, err := svc.NlDraft(context.Background(), "建个技能", TypeSkill, "redis-toolkit")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || !strings.Contains(strings.Join(d.Issues, "\n"), "已存在") {
		t.Fatalf("同名技能应在草稿层显形: %+v", d)
	}
}

// 链类型：**转调链侧**（不重造）——链侧 issues 原样透出，specYAML 原样带回。
func TestAssetNlChainDelegates(t *testing.T) {
	svc := newAssetSvc(t, &assetStubModel{reply: "不该被调用"}, "")
	svc.SetChainDraft(func(_ context.Context, _ string) (string, []string, string, error) {
		return "slug: workflow/custom/x\n", []string{"链侧问题"}, "链侧话术", nil
	})
	d, err := svc.NlDraft(context.Background(), "编个链", TypeChain, "")
	if err != nil {
		t.Fatal(err)
	}
	if d.OK || len(d.Issues) != 1 || d.Issues[0] != "链侧问题" || d.Message != "链侧话术" {
		t.Fatalf("链侧结果应原样透出: %+v", d)
	}
	// 成功路径：slug 从 spec YAML 解析（与链侧校验同款口径）。
	svc2 := newAssetSvc(t, &assetStubModel{reply: "不该被调用"}, "")
	svc2.SetChainDraft(func(_ context.Context, _ string) (string, []string, string, error) {
		return "slug: workflow/custom/redis-flow\nversion: 3\n", nil, "", nil
	})
	d2, err := svc2.NlDraft(context.Background(), "编个链", TypeChain, "")
	if err != nil {
		t.Fatal(err)
	}
	if !d2.OK || d2.Name != "workflow/custom/redis-flow" || d2.SpecYAML == "" {
		t.Fatalf("链草稿应 ok 且带 slug: %+v", d2)
	}
}
