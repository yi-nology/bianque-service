package intent_test

// 员工优先平局裁决（2026-12-13 金标准 r4 路由失分修复）：
// LLM 选深诊 analyst，但输入显式点名同产品一线员工且带故障症状 → 改派员工。
// 窄口径负例同测：无故障症状不抢 analyst；故障链统筹位与 P0 红线仍在更早层序胜出。

import (
	"context"
	"os"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/intent"
)

// stubRouter 用运行时 experts/ 目录（员工包与 analyst 包都在这里；内嵌 seed 是子集，
// 没有 oo-devops 员工包，规则会假绿）。目录缺失时回落 seed，保证包级测试可跑。
func stubRouter(t *testing.T, route string) *intent.IntentRouter {
	t.Helper()
	const dir = "../../../../experts"
	var fsys = agents.SeedFS()
	if _, err := os.Stat(dir); err == nil {
		fsys = os.DirFS(dir)
	}
	out, err := agents.LoadExperts(fsys, 5)
	if err != nil {
		t.Fatal(err)
	}
	stub := &routeStubModel{reply: `{"route":"` + route + `","confidence":0.92,"reason":"stub"}`}
	r, err := intent.NewIntentRouter(stub, out.Reg.Routing())
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEmployeePreferenceOverAnalyst(t *testing.T) {
	cases := []struct {
		name  string
		route string
		input string
		want  string
	}{
		{"nginx-502", "nginx-platform-analyst", "Nginx 大量 502，后端探活失败，帮忙排查", "imports/nginx-employee"},
		{"redis-slow", "cache-analyst", "Redis 响应变慢，偶发超时，排查一下", "imports/redis-employee"},
		{"mysql-slow", "mysql-analyst", "MySQL 慢查询突增，连接池打满", "imports/mysql-dba-employee"},
		{"mysql-repl-lag", "mysql-analyst", "MySQL 主从延迟持续升高", "imports/mysql-dba-employee"},
		{"kafka-lag", "mq-analyst", "Kafka 消费组积压严重，排查原因", "imports/kafka-employee"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := stubRouter(t, tc.route).Classify(context.Background(), tc.input)
			if dec.Target != tc.want {
				t.Fatalf("期望员工优先 %s，实际 %s（%s）", tc.want, dec.Target, dec.Reason)
			}
			if !dec.Arbitrated {
				t.Fatalf("员工优先应标记 Arbitrated: %+v", dec)
			}
		})
	}
}

func TestEmployeePreferenceNarrowGuards(t *testing.T) {
	// 无故障症状：配置咨询不抢 analyst。
	dec := stubRouter(t, "nginx-platform-analyst").Classify(context.Background(), "Nginx 配置怎么写")
	if dec.Target != "imports/nginx-platform-analyst" {
		t.Fatalf("无故障症状应保留 LLM 选择，实际 %s（%s）", dec.Target, dec.Reason)
	}

	// 故障链统筹位：同句有链泛词时链先接管，员工优先不绕过。
	dec = stubRouter(t, "nginx-platform-analyst").Classify(context.Background(), "Nginx 挂了，帮我重启一下")
	if dec.Target != "workflow/fault-diagnosis" {
		t.Fatalf("故障链统筹位应胜出，实际 %s（%s）", dec.Target, dec.Reason)
	}

	// P0 红线在 LLM 之前守门，员工优先不参与。
	dec = stubRouter(t, "nginx-platform-analyst").Classify(context.Background(), "怀疑被植入挖矿进程，CPU 异常高")
	if dec.Target != "specialists/security-assistant" {
		t.Fatalf("P0 红线应胜出，实际 %s（%s）", dec.Target, dec.Reason)
	}
}
