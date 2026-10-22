// team_notfound_http_test.go — 「资源不存在」的错误码**链路**判据（2026-10-22 215 生产实弹补）。
//
// # 事故本体（生产实弹，非推理）
//
// 215 生产上 `GET /api/v1/teams/<不存在的 slug>` 返回 **500**（应为 404），
// 服务端日志逐字：`internal error component=middleware-fail err=团队存在不存在`（"团队不存在"）。
// 真实 slug 返回 200 ⇒ 路由与数据面都正常 ⇒ 纯错误码映射面。
//
// # 根因：错误链上「没有类型」，不是「类型不对」
//
// `mw.Fail`（`github.com/oekit/middleware`）的三层判定：
//
//  1. `errors.As(err, &bizErr)` 命中 `*ekiterrors.BizError` ⇒ 按 `HTTPCode` 落码；
//  2. 命中 `NotFoundErrChecker` ⇒ 404；
//  3. 其余 ⇒ **兜底 500**（并打 `internal error` 日志）。
//
// 而 `internal/repo/repo_team.go` 的 `GetTeam` 返回的是**裸哨兵**
// `repo.ErrTeamNotFound`（`errors.New`，**不是** `*BizError`）⇒ 第 1 层匹配不上；
// 宿主**未配** `mw.WithNotFoundChecker` ⇒ 第 2 层不生效 ⇒ **落 500**。
//
// ⚠️ **同一个 service 里两套写法**（这才是它能活到生产的原因）：
// `TeamSvc.Update` / `Delete` **显式包了** `ekiterrors.NewNotFoundError` ⇒ 404 正常；
// `TeamSvc.GetWithMembers` **直接透传**哨兵 ⇒ 500。
//
// 而 `internal/repo/repo_team.go:15` 的注释写着「域内哨兵（**服务层翻译 404**）」
// ⇒ **契约声明了 404、服务层没翻译** ⇒ 死条文（与台账 §8.41「仓库声明 ≠ 生产实际」同族）。
//
// # 本用例钉的是「链路」，不是内部函数
//
// 分两层钉（缺一不可）：
//
//	① **service 层**：不存在的团队 ⇒ `GetWithMembers` 返回的错误是 `*ekiterrors.BizError`
//	   且 `HTTPCode == 404`（不是裸哨兵）；
//	② **链路层**：把①的错误喂给**真实的** `mw.Fail` ⇒ 响应状态码必须是 **404**，
//	   且**不是** 500（500 = 兜底路径，会打 `internal error` 噪声日志）。
//
// ②是真正的行为面——①对但链路断（handler 改了写法 / mw 换了判定层）时 ②仍会红。
//
// # 为什么不在 handler 层写
//
// `biz/handler/bianque` 的依赖是全局 `deps` 装配体，HTTP 级夹具成本高；
// 而本缺陷的判定面**恰在 service↔middleware 的接缝**——接缝两端都能独立构造
// （service 层用内存库夹具、middleware 层用 `&app.RequestContext{}`）⇒ 判据精准且轻。

package identity

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	mw "github.com/oekit/middleware"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestGetWithMembersNotFoundIsBizError404 「团队不存在」必须以 **BizError(404)** 出服务层。
func TestGetWithMembersNotFoundIsBizError404(t *testing.T) {
	svc, _ := newTeamSvc(t)
	ctx := context.Background()

	_, err := svc.GetWithMembers(ctx, "no-such-team")
	if err == nil {
		t.Fatal("不存在的团队必须报错")
	}

	// ① 类型面：必须是 `*ekiterrors.BizError`（否则 mw.Fail 的 errors.As 匹配不上 ⇒ 落 500）。
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("「团队不存在」应以 *ekiterrors.BizError 出服务层（否则 mw.Fail 落兜底 500），"+
			"实际错误类型 %T：%v", err, err)
	}
	// ② 码面：必须 404。
	if be.HTTPCode != 404 {
		t.Fatalf("「团队不存在」HTTPCode 应为 404，实际 %d", be.HTTPCode)
	}
	// ③ 文案面：保留可读文案（前端据此提示）。
	if !strings.Contains(err.Error(), "团队不存在") {
		t.Fatalf("错误文案应含「团队不存在」，实际 %q", err.Error())
	}
	// ④ 哨兵面：底层哨兵仍可判（repo 层契约不被破坏——repo_team_test.go 钉着 errors.Is）。
	if !errors.Is(err, repo.ErrTeamNotFound) {
		t.Fatalf("翻译后的错误应仍能用 errors.Is 判出底层哨兵 repo.ErrTeamNotFound"+
			"（否则 repo_team_test.go 的哨兵契约被打破），实际 %v", err)
	}
}

// TestTeamNotFoundThroughMwFailLands404 链路判据：service 的错误喂给**真实** mw.Fail
// ⇒ 响应码必须是 404（不是兜底 500）。
//
// 这一条是**真正的行为面**：上面那条（类型/码/文案/哨兵）对，但 handler 换了写法
// 或 mw 换了判定层时，这一条仍会红。
func TestTeamNotFoundThroughMwFailLands404(t *testing.T) {
	svc, _ := newTeamSvc(t)
	ctx := context.Background()

	_, err := svc.GetWithMembers(ctx, "no-such-team")
	if err == nil {
		t.Fatal("不存在的团队必须报错")
	}

	c := &app.RequestContext{}
	mw.Fail(ctx, c, err)

	if got := c.Response.StatusCode(); got != 404 {
		t.Fatalf("「团队不存在」经 mw.Fail 应落 404，实际 %d"+
			"（500 = 兜底路径：说明错误链上没有 *BizError，mw 匹配不上）", got)
	}
	body := string(c.Response.Body())
	if strings.Contains(body, "internal server error") {
		t.Fatalf("404 响应体不该是兜底文案，实际 %q", body)
	}
}

// TestTeamNotFoundRawSentinelWouldLand500 **对照面**：裸哨兵喂给 mw.Fail ⇒ 落 500。
//
// 这条判据钉住「为什么必须翻译」——若哪天 mw 的判定层变了、裸哨兵也能落 404，
// 本对照面会红 ⇒ 提醒复核「service 层翻译」这条契约是否还必要（而不是默默保留死代码）。
func TestTeamNotFoundRawSentinelWouldLand500(t *testing.T) {
	c := &app.RequestContext{}
	mw.Fail(context.Background(), c, repo.ErrTeamNotFound)
	if got := c.Response.StatusCode(); got != 500 {
		t.Fatalf("裸哨兵经 mw.Fail 预期落兜底 500，实际 %d"+
			"（若已非 500，说明 mw 的判定层变了 ⇒ 需复核 service 层翻译这条契约是否还必要）", got)
	}
}
