package agents

import (
	"strings"
	"testing"
	"testing/fstest"
)

func testChangeDef() *ChangeDef {
	return &ChangeDef{
		APIVersion:  1,
		Slug:        "pg-kill-idle-backend",
		Title:       "终止 idle in transaction 后端",
		RequestType: "kill",
		Risk:        2,
		Rollback:    "连接级动作，无需回滚",
		VerifyReadonly: []string{
			"sudo -u postgres psql -c \"SELECT count(*) FROM pg_stat_activity WHERE state = 'idle in transaction'\"",
		},
		Params: []ChangeParam{
			{Name: "pids", Kind: ChangeParamStringList, Required: true},
			{Name: "reason", Kind: ChangeParamString, Required: false},
		},
		Commands: []string{
			"sudo -u postgres psql -c \"SELECT pg_terminate_backend({{pids}})\" --note {{reason}}",
		},
	}
}

func TestChangeRenderStringListExpansion(t *testing.T) {
	def := testChangeDef()
	cmds, err := def.Render(map[string]string{"pids": "123, 456 ,789", "reason": "idle>10m"})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if len(cmds) != 3 {
		t.Fatalf("string_list 应展开 3 行, got %d: %v", len(cmds), cmds)
	}
	for i, want := range []string{"123", "456", "789"} {
		if !strings.Contains(cmds[i], "pg_terminate_backend("+want+")") {
			t.Fatalf("第 %d 行未代入 pid %s: %s", i, want, cmds[i])
		}
		if !strings.Contains(cmds[i], "--note idle>10m") {
			t.Fatalf("第 %d 行未代入 string 参数: %s", i, cmds[i])
		}
	}
}

func TestChangeRenderValidation(t *testing.T) {
	def := testChangeDef()
	// 必填缺失
	if _, err := def.Render(map[string]string{}); err == nil || !strings.Contains(err.Error(), "必填") {
		t.Fatalf("必填缺失应拒, got %v", err)
	}
	// 清单全空白
	if _, err := def.Render(map[string]string{"pids": " , "}); err == nil || !strings.Contains(err.Error(), "为空") {
		t.Fatalf("清单空值应拒, got %v", err)
	}
	// 渲染产物带命令替换 → 拒（参数值本身带 $( ）
	if _, err := def.Render(map[string]string{"pids": "1", "reason": "x $(rm -rf /tmp) y"}); err == nil ||
		!strings.Contains(err.Error(), "substitution") {
		t.Fatalf("命令替换应拒, got %v", err)
	}
	// 无命令模板
	empty := &ChangeDef{Slug: "s", RequestType: "tune", Risk: 2}
	if _, err := empty.Render(nil); err == nil {
		t.Fatalf("空模板应拒")
	}
}

func TestChangeRenderNoParams(t *testing.T) {
	def := &ChangeDef{Slug: "s", RequestType: "tune", Risk: 2,
		Commands: []string{"echo 'net.core.somaxconn = 4096' > /etc/sysctl.d/99-bq-tune.conf"}}
	cmds, err := def.Render(nil)
	if err != nil || len(cmds) != 1 {
		t.Fatalf("无参模板应原样通过: %v %v", cmds, err)
	}
	if !strings.Contains(cmds[0], "> /etc/sysctl.d/") {
		t.Fatalf("重定向属审批文本合法组成: %s", cmds[0])
	}
}

func TestChangeTainted(t *testing.T) {
	bad := []string{"echo `id`", "echo $(id)", "echo \"$(id)\"", "foo\nbar", "echo 'x"}
	for _, s := range bad {
		if changeTainted(s) == "" {
			t.Errorf("changeTainted(%q) 应拒", s)
		}
	}
	if changeTainted("echo 'a `literal` ok'") != "" {
		t.Errorf("单引号内反引号是字面量，应放行")
	}
	if changeTainted("echo x > /etc/sysctl.d/99.conf") != "" {
		t.Errorf("重定向应放行（审批文本）")
	}
}

func TestLoadPackChanges(t *testing.T) {
	fsys := fstest.MapFS{
		"db-ops/changes/pg-kill-idle-backend.yaml": &fstest.MapFile{Data: []byte(`
api_version: 1
slug: pg-kill-idle-backend
title: 终止 idle in transaction 后端
request_type: kill
risk: 2
rollback: 连接级动作
commands:
  - "sudo -u postgres psql -c \"SELECT pg_terminate_backend({{pids}})\""
params:
  - {name: pids, kind: string_list, required: true}
`)},
	}
	defs, err := loadPackChanges(fsys, "db-ops")
	if err != nil {
		t.Fatalf("loadPackChanges: %v", err)
	}
	if len(defs) != 1 || defs[0].Slug != "pg-kill-idle-backend" || defs[0].Pack != "db-ops" {
		t.Fatalf("装载不符: %+v", defs)
	}
	// api_version 门
	fsys2 := fstest.MapFS{"db-ops/changes/bad.yaml": &fstest.MapFile{Data: []byte("api_version: 9\nslug: b\nrequest_type: kill\nrisk: 2\ncommands: [a]\n")}}
	if _, err := loadPackChanges(fsys2, "db-ops"); err == nil {
		t.Fatalf("api_version 门应拒")
	}
	// 模板引用未声明参数 → 装载期拒（编目与调用双向闭包）
	fsys3 := fstest.MapFS{"db-ops/changes/dangling.yaml": &fstest.MapFile{Data: []byte("api_version: 1\nslug: d\nrequest_type: kill\nrisk: 2\ncommands: [\"kill {{nope}}\"]\n")}}
	if _, err := loadPackChanges(fsys3, "db-ops"); err == nil || !strings.Contains(err.Error(), "未声明参数") {
		t.Fatalf("未声明参数应拒, got %v", err)
	}
	// 最小契约缺失
	fsys4 := fstest.MapFS{"db-ops/changes/minimal.yaml": &fstest.MapFile{Data: []byte("api_version: 1\nslug: m\nrisk: 2\ncommands: [a]\n")}}
	if _, err := loadPackChanges(fsys4, "db-ops"); err == nil || !strings.Contains(err.Error(), "request_type") {
		t.Fatalf("缺 request_type 应拒, got %v", err)
	}
	// 缺目录=零编目
	if defs, err := loadPackChanges(fsys, "no-such-pack"); err != nil || defs != nil {
		t.Fatalf("缺目录应零编目: %v %v", defs, err)
	}
}
