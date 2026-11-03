// asset_nl_reject_test.go — nl-draft 错误码**链路**判据（批次四百七十五，批次四百七十四同族收口）。
//
// # 缺陷本体（215 生产实弹 + 四域全捞）
//
// nl-draft 四域（asset/chain/credential/automation）的入参校验/未装配/LLM 失败
// 全落**裸 fmt.Errorf** ⇒ handler 的 `mw.Fail` 匹配不上 *BizError ⇒ 一律拍平
// **500 internal server error**——裁决文本（哪条规则拒了 / 未装配 / LLM 真因）只活
// 在 docker logs 里，前端（web/src/api/*.ts 的 `body.message ?? GENERIC_ERROR`）
// 只看到五个字。215 实测：配额耗尽的真因（quota exhausted）在 HTTP 面完全不可见。
//
// # 分类契约（三类三码，与 settings 域同范式）
//
//   - 用户输入校验拒绝（空/超长/类型非法/缺 session_id）⇒ **400** + 裁决文本；
//   - 配置面未装配/名册为空 ⇒ **503** + 真因（未装配是部署配置问题不是坏请求）；
//   - LLM 调用失败 ⇒ **500** + 真因，且**保 cause 链**（errors.Is 可达底层 LLM
//     错误，错误链优先纪律）。
//
// # 判定面分两层（同 settings_reject400_test.go）
//
// ① service 层：*ekiterrors.BizError 且 HTTPCode 对号，裁决文本在 Message
//    （mw.Fail 的响应体只写 bizErr.Message，不写 Error()）；
// ② 链路层：错误喂**真实的** mw.Fail ⇒ 状态码对号 + 响应体含原文。②才是行为面。

package asset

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
)

// assetErrModel 恒失败的桩模型（500 保链面专用）。
type assetErrModel struct{ err error }

func (m *assetErrModel) Generate(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.Message, error) {
	return nil, m.err
}

func (m *assetErrModel) Stream(_ context.Context, _ []*einoschema.Message, _ ...einomodel.Option) (*einoschema.StreamReader[*einoschema.Message], error) {
	return nil, m.err
}

// assertNlErrSurface 两层断言：① service 层 BizError 对号 + Message 含裁决文本
// （+ 可选 cause 链）；② 真实 mw.Fail 链路层状态码对号 + 响应体含裁决文本。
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

// TestAssetNlErrSurface 资产 nl-draft 错误面全集：400 校验拒绝 / 503 未装配 /
// 500 LLM 真因保链，每例过两层判定面。
func TestAssetNlErrSurface(t *testing.T) {
	errLLM := errors.New("llm provider down")
	long := strings.Repeat("字", maxIntentRunes+1)
	for _, tc := range []struct {
		name       string
		call       func() (AssetNlDraft, error)
		wantStatus int
		inText     string
		wantCause  error
	}{
		{"空描述=400", func() (AssetNlDraft, error) {
			return NewAssetSvc("").NlDraft(context.Background(), "  ", TypeSkill, "")
		}, 400, "请输入一段话描述要创建的资产", nil},
		{"超长描述=400", func() (AssetNlDraft, error) {
			return NewAssetSvc("").NlDraft(context.Background(), long, TypeSkill, "")
		}, 400, "描述过长", nil},
		{"缺资产类型=400", func() (AssetNlDraft, error) {
			return NewAssetSvc("").NlDraft(context.Background(), "建个技能", "", "")
		}, 400, "请指定资产类型", nil},
		{"未知资产类型=400", func() (AssetNlDraft, error) {
			return NewAssetSvc("").NlDraft(context.Background(), "建个技能", "bogus", "")
		}, 400, "未知资产类型", nil},
		{"未装配=503", func() (AssetNlDraft, error) {
			return NewAssetSvc("").NlDraft(context.Background(), "建个技能", TypeSkill, "")
		}, 503, "自然语言创建未装配", nil},
		{"链草稿未装配=503", func() (AssetNlDraft, error) {
			return newAssetSvc(t, &assetStubModel{reply: "x"}, "").
				NlDraft(context.Background(), "建个巡检链", TypeChain, "")
		}, 503, "工作流草稿未装配", nil},
		{"LLM 调用失败=500 保链", func() (AssetNlDraft, error) {
			return newAssetSvc(t, &assetErrModel{err: errLLM}, "").
				NlDraft(context.Background(), "建个技能", TypeSkill, "")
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
