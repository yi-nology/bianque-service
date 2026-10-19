package credential

// 自然语言配置凭证单测（批次一百八十三）：假模型桩复用 nlStubModel/nlSeqModel——
// 验证抽取归一（类型名册/secret 剥离/default 回填/枚举形状）与未装配/空入参守卫、
// 自修轮两路径、同名前置查重。LLM 真实抽取质量由生产实弹验证，单测钉行为契约。

import (
	"context"
	einoschema "github.com/cloudwego/eino/schema"
	"strings"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

const credNlOkJSON = `{"type":"http_api","name":"gitlab-prod","fields":{"base_url":"https://git.example.com","auth_type":"bearer"},"labels":["生产"],"scope":"global"}`

func newCredNlSvc(t *testing.T, mdl einomodel.BaseChatModel) *CredentialSvc {
	t.Helper()
	svc, _, _ := newCredSvc(t)
	svc.SetNlLLM(llm.NewStaticRouter(mdl))
	return svc
}

func TestCredentialNlDraftExtraction(t *testing.T) {
	svc := newCredNlSvc(t, &nlStubModel{reply: credNlOkJSON})
	d, err := svc.NlDraft(context.Background(), "帮我把生产 GitLab 的凭证配上")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Type != "http_api" || d.Name != "gitlab-prod" || d.Scope != "global" {
		t.Fatalf("抽取归一异常: %+v", d)
	}
	if d.Fields["base_url"] != "https://git.example.com" || d.Fields["auth_type"] != "bearer" {
		t.Fatalf("字段抽取异常: %+v", d.Fields)
	}
	if len(d.Labels) != 1 || d.Labels[0] != "生产" {
		t.Fatalf("标签抽取异常: %+v", d.Labels)
	}
}

// default 回填：草稿缺 auth_type → 回填枚举缺省 none（与手工表单预填同形态）。
func TestCredentialNlDraftDefaultFill(t *testing.T) {
	svc := newCredNlSvc(t, &nlStubModel{reply: `{"type":"http_api","name":"grafana","fields":{"base_url":"http://grafana.internal:3000"}}`})
	d, err := svc.NlDraft(context.Background(), "配一下内网 grafana")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK || d.Fields["auth_type"] != "none" {
		t.Fatalf("default 应回填: %+v", d.Fields)
	}
}

// 安全红线（服务端强制）：LLM 违令产出 secret → 剥离 + Message 提示表单粘贴。
func TestCredentialNlDraftSecretStripped(t *testing.T) {
	svc := newCredNlSvc(t, &nlStubModel{reply: `{"type":"http_api","name":"gitlab-prod","fields":{"base_url":"https://git.example.com","auth_type":"bearer","token":"glpat-LEAKED"}}`})
	d, err := svc.NlDraft(context.Background(), "配 gitlab，token 是 glpat-LEAKED")
	if err != nil {
		t.Fatal(err)
	}
	if !d.OK {
		t.Fatalf("剥离后应 ok: %+v", d)
	}
	if _, leak := d.Fields["token"]; leak {
		t.Fatalf("secret 必须被剥离: %+v", d.Fields)
	}
	if !strings.Contains(d.Message, "表单") {
		t.Fatalf("应提示表单粘贴: %q", d.Message)
	}
}

// 自修轮：首稿编类型未过校验 → 清单喂回修正 → 修复稿过校验 ok=true。
func TestCredentialNlDraftSelfRepair(t *testing.T) {
	mdl := &nlSeqModel{replies: []string{
		`{"type":"ghost_api","name":"x","fields":{}}`,
		credNlOkJSON,
	}}
	svc := newCredNlSvc(t, mdl)
	d, err := svc.NlDraft(context.Background(), "配生产 gitlab")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 {
		t.Fatalf("首稿失败应触发自修轮（2 次 LLM 调用），实calls=%d", mdl.calls)
	}
	if !d.OK || d.Type != "http_api" {
		t.Fatalf("修复稿应 ok=true: %+v", d)
	}
}

// 自修轮仍失败：以修复轮清单回显（ok=false），话术标注已自动重试。
func TestCredentialNlDraftRepairStillBad(t *testing.T) {
	mdl := &nlSeqModel{replies: []string{
		`{"type":"ghost_api","name":"x","fields":{}}`,
		`{"type":"another_ghost","name":"x","fields":{}}`,
	}}
	svc := newCredNlSvc(t, mdl)
	d, err := svc.NlDraft(context.Background(), "配个凭证")
	if err != nil {
		t.Fatal(err)
	}
	if mdl.calls != 2 || d.OK || len(d.Issues) == 0 || !strings.Contains(d.Issues[0], "another_ghost") {
		t.Fatalf("修复稿仍坏应以修复轮清单回显: calls=%d %+v", mdl.calls, d)
	}
	if !strings.Contains(d.Message, "自动重试") {
		t.Fatalf("话术应标注已自动重试: %q", d.Message)
	}
}

// 同名前置查重：撞已有实例 → issues 显形（表单填完保存才 409 的提前量）。
func TestCredentialNlDraftDuplicate(t *testing.T) {
	svc := newCredNlSvc(t, &nlStubModel{reply: credNlOkJSON})
	ctx := context.Background()
	if _, err := svc.Create(ctx, "http_api", "gitlab-prod", map[string]string{"base_url": "https://x", "auth_type": "none"}, nil, "t", "", "", adminViewerOf()); err != nil {
		t.Fatal(err)
	}
	d, err := svc.NlDraft(ctx, "配生产 gitlab")
	if err != nil || d.OK || len(d.Issues) == 0 || !strings.Contains(d.Issues[0], "同名凭证实例已存在") {
		t.Fatalf("同名实例应前置显形: %+v err=%v", d, err)
	}
}

func TestCredentialNlDraftGuardrails(t *testing.T) {
	svc := newCredNlSvc(t, &nlStubModel{reply: "x"})
	// 未装配
	bare, _, _ := newCredSvc(t)
	if _, err := bare.NlDraft(context.Background(), "x"); err == nil || !strings.Contains(err.Error(), "未装配") {
		t.Fatalf("nil 路由应报未装配: %v", err)
	}
	svc.SetNlLLM(llm.NewStaticRouter(&nlStubModel{reply: "不是 json"}))
	if d, err := svc.NlDraft(context.Background(), "配个凭证"); err != nil || d.OK || len(d.Issues) == 0 {
		t.Fatalf("坏 JSON 应 issues 回显: %+v err=%v", d, err)
	}
	// 空入参 / 超长
	if _, err := svc.NlDraft(context.Background(), "  "); err == nil {
		t.Fatal("空入参应拒")
	}
	if _, err := svc.NlDraft(context.Background(), strings.Repeat("长", 1001)); err == nil {
		t.Fatal("超长应拒")
	}
	// 问句无配置意图 → type="" 引导话术
	svc2 := newCredNlSvc(t, &nlStubModel{reply: `{"type":"","name":"","fields":{}}`})
	d2, err := svc2.NlDraft(context.Background(), "什么是凭证")
	if err != nil || d2.OK || len(d2.Issues) == 0 || !strings.Contains(d2.Issues[0], "未识别") {
		t.Fatalf("无意图应引导话术: %+v err=%v", d2, err)
	}
}

type nlStubModel struct{ reply string }

func (m *nlStubModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil
}
func (m *nlStubModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.reply}, nil)
	sw.Close()
	return sr, nil
}

type nlSeqModel struct {
	replies []string
	calls   int
}

func (m *nlSeqModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	i := m.calls
	m.calls++
	if i >= len(m.replies) {
		i = len(m.replies) - 1
	}
	return &einoschema.Message{Role: einoschema.Assistant, Content: m.replies[i]}, nil
}

func (m *nlSeqModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	sr, sw := einoschema.Pipe[*einoschema.Message](1)
	sw.Send(&einoschema.Message{Role: einoschema.Assistant, Content: m.replies[0]}, nil)
	sw.Close()
	return sr, nil
}
