// settings_reject400_test.go — 写面校验拒绝的错误码**链路**判据（批次四百七十四，215 生产实弹补）。
//
// # 缺陷本体（215 生产实测）
//
// 治理写面校验（top_k=0 / semantic_min_score=1.5 / notify_channel 空串）拒绝时
// 返回**裸 fmt.Errorf** ⇒ handler 的 `mw.Fail` 用 `errors.As(err, &bizErr)`
// **匹配不上** ⇒ 落兜底 **500 internal server error**——裁决文本（唯一可诊断
// 信息：哪条规则拒了、允许区间是什么）被拍平成一句内部错误，违反仓内
// 「裁决文本是唯一可诊断信息 ⇒ 透出真因（400 + 原文）」纪律。
//
// # 与 eval 域同族（eval_notfound_http_test.go）
//
// 同一个 service 里两套写法：`CheckRolePolicy`/`UpdateModelPolicies` 显式包了
// `NewBadRequestError` ⇒ 400 正常；`UpdateGovernance`/`normalizeLLMProfiles`
// 全裸 `fmt.Errorf` ⇒ 500。用户输入校验拒绝一律该是 400。
//
// # 判定面分两层
//
// ① **service 层**：错误是 `*ekiterrors.BizError` 且 `HTTPCode==400`，
//    裁决文本在 `Message`（mw.Fail 的 400 响应体只写 bizErr.Message，不写 Error()）；
// ② **链路层**：把①的错误喂给**真实的** `mw.Fail` ⇒ 状态码 400 + 响应体含原文。
//    ②是真正的行为面——①对但链路断时 ②仍会红。
//
// egress 守卫两处（notify_url/websearch_base_url）用 WrapBizErrorWithStatus 保
// cause 链：errors.Unwrap 仍能拿到底层守卫错误（错误链优先纪律）。

package settings

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"
)

// 拒绝用例全集：每条都必须以 BizError(400) 出服务层，且裁决文本点名字段与允许区间。
var govRejectCases = []struct {
	name    string
	req     UpdateGovReq
	inText  string // 裁决文本必含
	wrapped bool   // egress 包裹：cause 链须保留
}{
	{"approval_timeout=0", UpdateGovReq{ApprovalTimeoutMinutes: pi(0)}, "approval_timeout_minutes", false},
	{"approval_timeout=1441", UpdateGovReq{ApprovalTimeoutMinutes: pi(1441)}, "[1,1440]", false},
	{"fast_track_timeout=0", UpdateGovReq{FastTrackTimeoutMinutes: pi(0)}, "fast_track_timeout_minutes", false},
	{"fast_track_max_risk=5", UpdateGovReq{FastTrackMaxRisk: pi(5)}, "[1,4]", false},
	{"websearch_top_k=0", UpdateGovReq{WebsearchTopK: pi(0)}, "websearch_top_k", false},
	{"websearch_top_k=21", UpdateGovReq{WebsearchTopK: pi(21)}, "[1,20]", false},
	{"semantic_min_score=1.5", UpdateGovReq{SemanticMinScore: pf(1.5)}, "semantic_min_score", false},
	{"semantic_min_score=-0.1", UpdateGovReq{SemanticMinScore: pf(-0.1)}, "[0,1)", false},
	{"notify_channel 空串", UpdateGovReq{NotifyChannel: ps("")}, "notify_channel", false},
	{"notify_channel 非枚举", UpdateGovReq{NotifyChannel: ps("telegram")}, "wecom|dingtalk|feishu|raw", false},
	// egress 恒拒段（链路本地/云元数据，与策略开关无关）：169.254.169.254。
	{"notify_url 出站守卫拒绝", UpdateGovReq{NotifyURL: ps("http://169.254.169.254/hook")}, "notify_url 被出站守卫拒绝", true},
	{"websearch_base_url 出站守卫拒绝", UpdateGovReq{WebsearchBaseURL: ps("http://169.254.169.254/search")}, "websearch_base_url 被出站守卫拒绝", true},
}

// ① service 层：写面校验拒绝必须是 *BizError(400) 且 Message 含裁决文本。
func TestGovWriteFaceRejectIsBizError400(t *testing.T) {
	for _, tc := range govRejectCases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newGovSettingsSvc(t, nil)
			_, err := svc.UpdateGovernance(context.Background(), tc.req)
			if err == nil {
				t.Fatalf("应拒绝 %s", tc.name)
			}
			var be *ekiterrors.BizError
			if !errors.As(err, &be) {
				t.Fatalf("写面校验拒绝应以 *ekiterrors.BizError 出服务层（否则 mw.Fail 落兜底 500），"+
					"实际错误类型 %T：%v", err, err)
			}
			if be.HTTPCode != 400 {
				t.Fatalf("HTTPCode 应为 400，实际 %d", be.HTTPCode)
			}
			// mw.Fail 的 400 响应体只写 bizErr.Message——裁决文本必须在 Message 里。
			if !strings.Contains(be.Message, tc.inText) {
				t.Fatalf("Message 应含 %q，实际 %q", tc.inText, be.Message)
			}
			if tc.wrapped && errors.Unwrap(err) == nil {
				t.Fatalf("egress 守卫拒绝应保留 cause 链（errors.Unwrap 可达底层守卫错误），实际断链")
			}
		})
	}
}

// ② 链路层：service 拒绝错误喂真实 mw.Fail ⇒ 400（不是 500）+ 响应体含原文。
//
//	三条 = 215 生产实测的三个载荷（websearch_top_k=0 / semantic_min_score=1.5 /
//	notify_channel 空串），正对着实弹症状钉。
func TestGovWriteFaceRejectThroughMwFailLands400(t *testing.T) {
	for _, tc := range []struct {
		req    UpdateGovReq
		inText string
	}{
		{UpdateGovReq{WebsearchTopK: pi(0)}, "websearch_top_k"},
		{UpdateGovReq{SemanticMinScore: pf(1.5)}, "semantic_min_score"},
		{UpdateGovReq{NotifyChannel: ps("")}, "notify_channel"},
	} {
		svc := newGovSettingsSvc(t, nil)
		_, err := svc.UpdateGovernance(context.Background(), tc.req)
		if err == nil {
			t.Fatal("应拒绝")
		}
		c := &app.RequestContext{}
		mw.Fail(context.Background(), c, err)
		if got := c.Response.StatusCode(); got != 400 {
			t.Fatalf("经 mw.Fail 应落 400，实际 %d"+
				"（500 = 兜底路径：错误链上没有 *BizError，裁决文本被拍平）", got)
		}
		if body := string(c.Response.Body()); !strings.Contains(body, tc.inText) {
			t.Fatalf("400 响应体应含裁决文本 %q，实际 %q", tc.inText, body)
		}
	}
}

// ③ LLM 写面同族（settings_llm.go 的用户输入校验拒绝）：同样必须是 BizError(400)。
func TestLLMWriteFaceRejectIsBizError400(t *testing.T) {
	cases := []struct {
		name   string
		req    UpdateLLMReq
		inText string
	}{
		{"空档案集", UpdateLLMReq{}, "至少保留一个模型档案"},
		{"档案名重复", UpdateLLMReq{
			Profiles: []UpdateProfileReq{baseProfile("default", "", "k1"), baseProfile("default", "", "k2")},
			Roles:    LLMRoles{Fast: "default"},
		}, "模型档案名重复"},
		{"角色指向不存在的档案", UpdateLLMReq{
			Profiles: []UpdateProfileReq{baseProfile("default", "", "k1")},
			Roles:    LLMRoles{Fast: "ghost"},
		}, "指向不存在的档案"},
		{"base_url 出站守卫拒绝", UpdateLLMReq{
			Profiles: []UpdateProfileReq{baseProfile("default", "", "k1")},
			Roles:    LLMRoles{Fast: "default"},
		}, "出站守卫拒绝"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "base_url 出站守卫拒绝" {
				tc.req.Profiles[0].BaseURL = "http://169.254.169.254/v1"
			}
			svc := newLLMSettingsSvc(t)
			_, err := svc.UpdateLLM(context.Background(), tc.req)
			if err == nil {
				t.Fatalf("应拒绝 %s", tc.name)
			}
			var be *ekiterrors.BizError
			if !errors.As(err, &be) {
				t.Fatalf("写面校验拒绝应以 *ekiterrors.BizError 出服务层，实际错误类型 %T：%v", err, err)
			}
			if be.HTTPCode != 400 {
				t.Fatalf("HTTPCode 应为 400，实际 %d", be.HTTPCode)
			}
			if !strings.Contains(be.Message, tc.inText) {
				t.Fatalf("Message 应含 %q，实际 %q", tc.inText, be.Message)
			}
		})
	}
}
