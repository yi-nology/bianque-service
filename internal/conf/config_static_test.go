package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestStaticCheckReportsAllUnknownKeys 静态校验要**报全部**未知键，不是首个即停。
//
// 为什么是「全部」：启动时严格模式是首个即拒（快速失败、错误聚焦），
// 但预检的价值恰恰是「一次告诉运维所有要改的地方」——只报第一个 → 运维改完
// 再跑一次又撞第二个 → 停机窗口里反复试错。
func TestStaticCheckReportsAllUnknownKeys(t *testing.T) {
	src := `
mode: standalone
mod: standalone
max_concurrent_sessions: 4
storage:
  mode: sqlite
  sqlite:
    pth: /tmp/x.db
`
	res := StaticCheck("test.yaml", []byte(src))
	if res.OK() {
		t.Fatal("有未知键应判未通过")
	}
	if len(res.Issues) != 3 {
		t.Fatalf("应报出全部 3 个未知键，实得 %d: %+v", len(res.Issues), res.Issues)
	}
	got := map[string]bool{}
	for _, is := range res.Issues {
		got[is.Path] = true
	}
	for _, want := range []string{"mod", "max_concurrent_sessions", "storage.sqlite.pth"} {
		if !got[want] {
			t.Fatalf("应报出未知键 %q，实得 %+v", want, res.Issues)
		}
	}
	// 错误信息要带合法键清单（运维据此知道该写什么）。
	if !strings.Contains(res.Issues[0].Msg, "合法键") {
		t.Fatalf("问题描述应带合法键清单: %q", res.Issues[0].Msg)
	}
}

// TestStaticCheckAcceptsValidConfig 合法配置应通过（不误报）。
func TestStaticCheckAcceptsValidConfig(t *testing.T) {
	src := `
mode: standalone
storage:
  mode: sqlite
  sqlite:
    path: /tmp/x.db
`
	res := StaticCheck("test.yaml", []byte(src))
	if !res.OK() {
		t.Fatalf("合法配置应通过: %+v", res.Issues)
	}
}

// TestStaticCheckSyntaxError 语法错误也要报（且不崩）。
//
// 形态：yaml 本身坏掉时拿不到键级信息，只能报原文——但**必须报**，
// 不能静默通过（静默通过 = 预检说 OK 而启动报错 = 预检白做）。
func TestStaticCheckSyntaxError(t *testing.T) {
	res := StaticCheck("bad.yaml", []byte("mode: standalone\n  bad indent: [\n"))
	if res.OK() {
		t.Fatal("语法错误应判未通过")
	}
	if !strings.Contains(res.Issues[0].Msg, "语法") {
		t.Fatalf("应报语法错误: %+v", res.Issues)
	}
}

// TestStaticCheckFileMissing 文件读不到也要报（不能静默通过）。
func TestStaticCheckFileMissing(t *testing.T) {
	res := StaticCheckFile(filepath.Join(t.TempDir(), "nope.yaml"))
	if res.OK() {
		t.Fatal("文件不存在应判未通过")
	}
	if !strings.Contains(res.Issues[0].Msg, "读取失败") {
		t.Fatalf("应报读取失败: %+v", res.Issues)
	}
}

// TestStaticCheckEtConfigs 仓内全部 etc/config*.yaml* 都应通过静态校验。
//
// 兜住「结构体与仓内配置已漂移」——严格模式落地时它抓出两处历史漂移
// （mcp.k8sgpt 误写、alert.chain_routes 残留），这个用例防同类回归再发生。
func TestStaticCheckEtConfigs(t *testing.T) {
	matches, err := filepath.Glob("../../etc/config*.yaml*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatal("未找到仓内配置")
	}
	for _, p := range matches {
		res := StaticCheckFile(p)
		if !res.OK() {
			t.Errorf("%s 静态校验未通过: %s", filepath.Base(p), res.String())
		}
	}
}

// TestStaticCheckIgnoresEnvOverrides 静态层**不读环境变量**。
//
// 形态：环境变量覆盖文件值（BQ_PG_DSN 等）。若静态层读了环境变量，
// 预检结果就依赖预检机器的环境——在运维机上跑和在客户现场跑结论不同，
// 预检就不可信。静态层只看文件。
func TestStaticCheckIgnoresEnvOverrides(t *testing.T) {
	t.Setenv("BQ_PG_DSN", "postgres://from-env")
	src := "mode: standalone\nstorage:\n  mode: sqlite\n"
	res := StaticCheck("test.yaml", []byte(src))
	if !res.OK() {
		t.Fatalf("静态层不应因环境变量判未通过: %+v", res.Issues)
	}
}

// TestStaticCheckMapDynamicKeysNotRejected map 的动态键不该被当未知键拒。
//
// 形态：mcp.servers.<名字>、step_timeout_overrides.<键> 的键名是运行时动态的。
func TestStaticCheckMapDynamicKeysNotRejected(t *testing.T) {
	src := `
mode: standalone
mcp:
  servers:
    k8sgpt:
      enabled: true
      command: ["/usr/bin/k8sgpt", "serve"]
`
	res := StaticCheck("test.yaml", []byte(src))
	if !res.OK() {
		t.Fatalf("map 动态键不应被拒: %+v", res.Issues)
	}
}

// TestStaticCheckParityWithStartupRejection 判据面一致性（**这个工具的命门**）。
//
// 静态预检与启动拒载必须对同一份配置给出**相同结论**——否则预检说 OK 而启动
// 仍拒载（预检白做、反而误导运维），或反之。
//
// 这条断言不是「看着像」——它逐份配置对比 `yaml.Unmarshal`（启动时走的路径）
// 与 `StaticCheck`（预检走的路径）的通过/拒绝结论。任何一边改了判据而另一边
// 没跟上，这里立刻红。
//
// 覆盖的判据边界（与 config_strict.go 的递归边界同款）：
//   - 顶层未知键 / 嵌套未知键 → 两侧都拒
//   - map 动态键（mcp.servers.<名字>）→ 两侧都放行
//   - merge key（<<）/ alias 节点（*anchor）→ 两侧都放行
//   - 自带 Unmarshaler 的类型（MCPServer.concurrency 非法）→ 两侧都拒
//   - 自带 Unmarshaler 的类型（Duration 格式错）→ 两侧都拒
func TestStaticCheckParityWithStartupRejection(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"顶层未知键", "mode: standalone\nbogus: 1\n"},
		{"嵌套未知键", "mode: standalone\nstorage:\n  mode: sqlite\n  sqlite:\n    pth: /tmp/x\n"},
		{"map动态键", "mode: standalone\nmcp:\n  servers:\n    foo:\n      enabled: true\n"},
		{"别名节点", "mode: standalone\nstorage: &s\n  mode: sqlite\n"},
		{"自带Unmarshaler的非法枚举", "mode: standalone\nmcp:\n  servers:\n    foo:\n      concurrency: bogus\n"},
		{"自带Unmarshaler的非法时长", "mode: standalone\nscheduler:\n  drain_timeout: bogus\n"},
		{"合法配置", "mode: standalone\nstorage:\n  mode: sqlite\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var c Config
			startErr := yaml.Unmarshal([]byte(tc.src), &c)
			startOK := startErr == nil
			res := StaticCheck("t.yaml", []byte(tc.src))
			if res.OK() != startOK {
				t.Fatalf("判据面不一致：启动=%v（err=%v） 静态=%v（issues=%+v）",
					startOK, startErr, res.OK(), res.Issues)
			}
		})
	}
}

// TestStaticCheckParityCoversCustomUnmarshalerTypes 归因层面的 parity 覆盖。
//
// 上一条只比对「通过/拒绝」二元结论——**盲区在此**：静态层若不跳过自带
// Unmarshaler 的类型（MCPServer/MCPAuth/Duration），它会**递归进**这些类型
// 的内部字段，而启动路径是整段跳过的（保留它们自己的专门错误文案）。二元
// 结论此时仍一致（都拒），**但归因不同**：静态层会把「MCPServer 的 bogus_key」
// 报成通用「未知配置键」，而启动报的是「mcp.servers: 未知配置键 …」——
// 预检说的事和启动说的事不是一回事，运维照预检改可能改错地方。
//
// 故本条直接比对**归因**：静态层对自带 Unmarshaler 的类型，必须**不产出**
// 通用未知键问题（那类问题由该类型自己的错误文案承担）。
func TestStaticCheckParityCoversCustomUnmarshalerTypes(t *testing.T) {
	cases := []struct{ name, src string }{
		// MCPServer 自带 Unmarshaler：它自己报「mcp.servers: 未知配置键」。
		{"MCPServer未知键", "mode: standalone\nmcp:\n  servers:\n    foo:\n      enabled: true\n      bogus_key: 1\n"},
		// MCPAuth 同理（嵌在 servers.auth 下）。
		{"MCPAuth未知键", "mode: standalone\nmcp:\n  servers:\n    foo:\n      auth:\n        type: oauth2\n        bogus: 1\n"},
		// Duration：非法值由它自己的 Unmarshaler 报。
		{"Duration非法值", "mode: standalone\nscheduler:\n  drain_timeout: bogus\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := StaticCheck("t.yaml", []byte(tc.src))
			if res.OK() {
				t.Fatalf("应判未通过")
			}
			// 静态层不该对自带 Unmarshaler 的类型产出**通用**未知键问题——
			// 那类问题由该类型自己的错误文案承担（否则归因与启动不一致）。
			//
			// 判据用**文案特征**区分两路：通用层产出的是
			// 「未知配置键（该键在当前版本已不存在或拼写有误…）」，
			// 而 MCPServer/MCPAuth 自己产出的是
			// 「mcp.servers: 未知配置键 "xxx"（合法键: …）」——**不帶**那句解释。
			for _, is := range res.Issues {
				if strings.Contains(is.Msg, "该键在当前版本已不存在或拼写有误") {
					t.Fatalf("自带 Unmarshaler 的类型不该由通用层报未知键（归因与启动不一致）: %+v", is)
				}
			}
		})
	}
}

// TestStaticCheckFileReadsRealFile 静态校验走真实文件读取路径。
func TestStaticCheckFileReadsRealFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(p, []byte("mode: standalone\nbogus_key: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := StaticCheckFile(p)
	if res.OK() {
		t.Fatal("应判未通过")
	}
	if res.Path != p {
		t.Fatalf("结果应带文件路径: %q", res.Path)
	}
}
