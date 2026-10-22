// eval_notfound_http_test.go — 评测域「资源不存在」的错误码**链路**判据（2026-10-22 215 生产实弹补）。
//
// # 与 team 域同族（同一个根因）
//
// `repo.GetEvalRun` / `repo.GetEvalSet` 返回**裸哨兵**
// （`repo.ErrEvalRunNotFound` / `repo.ErrEvalSetNotFound`，`errors.New` 构造，
// **不是** `*ekiterrors.BizError`）⇒ handler 的 `mw.Fail` 用
// `errors.As(err, &bizErr)` **匹配不上** ⇒ 落兜底 **500**（不是 404）。
//
// 同一个 service 里两套写法：`CancelRun` **显式包了** `NewNotFoundError` ⇒ 404 正常；
// `GetRun` / `GetSetCases` **直接透传** ⇒ 500。
//
// # 为什么判定面分两层
//
// ① **service 层**：错误是 `*ekiterrors.BizError` 且 `HTTPCode==404`，且**哨兵仍可判**
//    （`errors.Is` 能判出 `repo.ErrEvalRunNotFound` ⇒ repo 层契约不被破坏）；
// ② **链路层**：把①的错误喂给**真实的** `mw.Fail` ⇒ 状态码必须是 404（不是 500）。
//
// ②是真正的行为面——①对但链路断时 ②仍会红。

package eval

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

// TestGetRunNotFoundIsBizError404 「评测运行不存在」必须以 BizError(404) 出服务层。
func TestGetRunNotFoundIsBizError404(t *testing.T) {
	svc, _ := newEvalSvc(t)
	ctx := context.Background()

	_, _, err := svc.GetRun(ctx, 999999)
	if err == nil {
		t.Fatal("不存在的评测运行必须报错")
	}
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("「评测运行不存在」应以 *ekiterrors.BizError 出服务层（否则 mw.Fail 落兜底 500），"+
			"实际错误类型 %T：%v", err, err)
	}
	if be.HTTPCode != 404 {
		t.Fatalf("「评测运行不存在」HTTPCode 应为 404，实际 %d", be.HTTPCode)
	}
	if !strings.Contains(err.Error(), "评测运行不存在") {
		t.Fatalf("错误文案应含「评测运行不存在」，实际 %q", err.Error())
	}
	if !errors.Is(err, repo.ErrEvalRunNotFound) {
		t.Fatalf("翻译后的错误应仍能用 errors.Is 判出底层哨兵 repo.ErrEvalRunNotFound"+
			"（否则 repo 层哨兵契约被破坏），实际 %v", err)
	}
}

// TestGetRunNotFoundThroughMwFailLands404 链路判据：service 错误喂给真实 mw.Fail ⇒ 404。
func TestGetRunNotFoundThroughMwFailLands404(t *testing.T) {
	svc, _ := newEvalSvc(t)
	ctx := context.Background()

	_, _, err := svc.GetRun(ctx, 999999)
	if err == nil {
		t.Fatal("不存在的评测运行必须报错")
	}
	c := &app.RequestContext{}
	mw.Fail(ctx, c, err)
	if got := c.Response.StatusCode(); got != 404 {
		t.Fatalf("「评测运行不存在」经 mw.Fail 应落 404，实际 %d"+
			"（500 = 兜底路径：说明错误链上没有 *BizError，mw 匹配不上）", got)
	}
}

// TestGetSetCasesNotFoundIsBizError404 案例集面同款（当前该函数无调用点，
// 但它是**同款断链**——未来接线就会踩）。
func TestGetSetCasesNotFoundIsBizError404(t *testing.T) {
	svc, _ := newEvalSvc(t)
	ctx := context.Background()

	_, err := svc.GetSetCases(ctx, 999999)
	if err == nil {
		t.Fatal("不存在的案例集必须报错")
	}
	var be *ekiterrors.BizError
	if !errors.As(err, &be) {
		t.Fatalf("「评测案例集不存在」应以 *ekiterrors.BizError 出服务层，实际 %T：%v", err, err)
	}
	if be.HTTPCode != 404 {
		t.Fatalf("「评测案例集不存在」HTTPCode 应为 404，实际 %d", be.HTTPCode)
	}
	if !errors.Is(err, repo.ErrEvalSetNotFound) {
		t.Fatalf("翻译后的错误应仍能用 errors.Is 判出 repo.ErrEvalSetNotFound，实际 %v", err)
	}
}
