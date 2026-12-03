// requirement_guard_test.go — 需求域 by-ID 404 归一（M2c 走查实弹）：
// 已删/不存在的需求 id 此前经 failCoded 落 500 INTERNAL_ERROR（repo 哨兵是普通
// errors.New，未命中 coded/biz 分支）；failRequirement 把 ErrRequirementNotFound
// 翻成 404「需求不存在或无权访问」（缺失与不可见同答，防枚举），其余错误照旧。
package bianque

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

func TestFailRequirementNotFound404(t *testing.T) {
	c := &app.RequestContext{}
	failRequirement(context.Background(), c, repo.ErrRequirementNotFound)
	if got := c.Response.StatusCode(); got != 404 {
		t.Fatalf("HTTP status = %d, want 404", got)
	}
	env := decodeEnvelope(t, c.Response.Body())
	if env["message"] != "需求不存在或无权访问" {
		t.Fatalf("message = %v, want 需求不存在或无权访问", env["message"])
	}
	if env["code"] != float64(404) {
		t.Fatalf("envelope code = %v, want 404", env["code"])
	}
}

// 非哨兵错误不受影响：仍按未知内部错误落 500（不误把普通错误吞成 404）。
func TestFailRequirementUnknownStill500(t *testing.T) {
	c := &app.RequestContext{}
	failRequirement(context.Background(), c, errors.New("db boom"))
	if got := c.Response.StatusCode(); got != 500 {
		t.Fatalf("HTTP status = %d, want 500", got)
	}
}
