// credential_nl_reject_test.go — 凭据 nl-draft 错误码链路判据（批次四百七十五，批次四百七十四同族收口）。
// 分类契约与两层判定面同 asset_nl_reject_test.go：
// 校验拒绝=400 / 未装配+类型名册空=503 / LLM 失败=500 保 cause 链。
package credential

import (
	"context"
	"errors"
	"strings"
	"testing"

	einomodel "github.com/cloudwego/eino/components/model"
	einoschema "github.com/cloudwego/eino/schema"
	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/llm"
)

// nlErrModel 恒失败的桩模型（500 保链面专用）。
type nlErrModel struct{ err error }

func (m *nlErrModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	return nil, m.err
}

func (m *nlErrModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	return nil, m.err
}

// assertNlErrSurface 两层断言（同 asset 侧，包内独立副本）。
func assertNlErrSurface(t *testing.T, err error, wantStatus int, inText string, wantCause error) {
	t.Helper()
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("应以 *ekiterrors.BizError 出服务层（否则 mw.Fail 落兜底 500 拍平），实际 %T：%v", err, err)
	}
	if be.HTTPCode != wantStatus {
		t.Fatalf("HTTPCode 应为 %d，实际 %d（Message=%q）", wantStatus, be.HTTPCode, be.Message)
	}
	if !strings.Contains(be.Message, inText) {
		t.Fatalf("Message 应含 %q，实际 %q", inText, be.Message)
	}
	if wantCause != nil && !errors.Is(err, wantCause) {
		t.Fatalf("LLM 失败应保 cause 链（errors.Is 可达底层错误），实际断链：%v", err)
	}
	c := &app.RequestContext{}
	mw.Fail(context.Background(), c, err)
	if got := c.Response.StatusCode(); got != wantStatus {
		t.Fatalf("经 mw.Fail 应落 %d，实际 %d（500 = 兜底拍平路径）", wantStatus, got)
	}
	if body := string(c.Response.Body()); !strings.Contains(body, inText) {
		t.Fatalf("%d 响应体应含裁决文本 %q，实际 %q", wantStatus, inText, body)
	}
}

// TestCredentialNlErrSurface 凭据 nl-draft 错误面全集。
func TestCredentialNlErrSurface(t *testing.T) {
	errLLM := errors.New("llm provider down")
	long := strings.Repeat("字", 1001)
	for _, tc := range []struct {
		name       string
		call       func() (CredentialNlDraft, error)
		wantStatus int
		inText     string
		wantCause  error
	}{
		{"空描述=400", func() (CredentialNlDraft, error) {
			return (&CredentialSvc{}).NlDraft(context.Background(), "  ")
		}, 400, "请输入一段话描述要配置的服务凭证", nil},
		{"超长描述=400", func() (CredentialNlDraft, error) {
			return (&CredentialSvc{}).NlDraft(context.Background(), long)
		}, 400, "描述过长", nil},
		{"未装配=503", func() (CredentialNlDraft, error) {
			return (&CredentialSvc{}).NlDraft(context.Background(), "配置 GitLab 凭证")
		}, 503, "自然语言配置未装配", nil},
		{"凭证类型名册为空=503", func() (CredentialNlDraft, error) {
			svc := &CredentialSvc{reg: &credentials.Registry{}}
			svc.SetNlLLM(llm.NewStaticRouter(&nlErrModel{err: errLLM}))
			return svc.NlDraft(context.Background(), "配置 GitLab 凭证")
		}, 503, "凭证类型名册为空", nil},
		{"LLM 调用失败=500 保链", func() (CredentialNlDraft, error) {
			return newCredNlSvc(t, &nlErrModel{err: errLLM}).
				NlDraft(context.Background(), "配置 GitLab 凭证")
		}, 500, "生成失败（LLM 调用）", errLLM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.call()
			if err == nil {
				t.Fatalf("应报错：%s", tc.name)
			}
			assertNlErrSurface(t, err, tc.wantStatus, tc.inText, tc.wantCause)
		})
	}
}
