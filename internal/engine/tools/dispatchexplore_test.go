// dispatch_explore 测试（批次一百九十二 R4/B2 一期）：命题规整笼子（cap 3/去重/去空）
// 与工具参数面（空 aspects/缺会话归属拒执行；执行缝参数透传）。
package tools

import (
	"context"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/engine/runner"
	"git.enjoye.top/enjoydream/bianque/internal/mcpclient"
)

func TestNormalizeAspects(t *testing.T) {
	out, dropped := runner.NormalizeAspects([]string{" a ", "", "b", "a", "c", "d"})
	if len(out) != 3 || out[0] != "a" || out[1] != "b" || out[2] != "c" {
		t.Fatalf("规整结果不符: %v", out)
	}
	if dropped != 1 {
		t.Fatalf("超限截断应记 1: %d", dropped)
	}
	out, dropped = runner.NormalizeAspects(nil)
	if len(out) != 0 || dropped != 0 {
		t.Fatalf("空入参应零值: %v %d", out, dropped)
	}
}

// mkMetaCtx 请求侧 ctx（session 归属来源——与 Run 装配同键）。
func mkMetaCtx(sessionID string) context.Context {
	return mcpclient.WithRequestMeta(context.Background(), map[string]any{
		mcpclient.MetaSessionID: sessionID,
	})
}

func TestDispatchExploreTool(t *testing.T) {
	tl, err := NewDispatchExplore(func(ctx context.Context, sessionID, host, cluster string, aspects []string) (string, error) {
		if sessionID != "sess-x" || host != "h1" || len(aspects) != 2 {
			t.Fatalf("执行缝参数不符: %s %s %v", sessionID, host, aspects)
		}
		return "并行勘探完成（2 路）", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// 缺会话归属拒执行
	out, err := tl.InvokableRun(context.Background(), `{"aspects":["a"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "无法归属会话") {
		t.Fatalf("缺 session 应拒执行: %s", out)
	}
	// 空 aspects 拒执行
	out, err = tl.InvokableRun(mkMetaCtx("sess-x"), `{"aspects":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "aspects 不能为空") {
		t.Fatalf("空 aspects 应拒: %s", out)
	}
	// 正常路径透传
	out, err = tl.InvokableRun(mkMetaCtx("sess-x"), `{"aspects":["a","b"],"host":"h1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "并行勘探完成") {
		t.Fatalf("执行结果不符: %s", out)
	}
}
