package sshx

import (
	"strings"
	"testing"
)

// 定界符**不得出现在脚本文本里**（2026-10-20 实弹修复）。
//
// # 缺陷机制
//
// 脚本经 `session.Run(script)` 作为 SSH exec 的**命令文本**执行 → 它的 argv
// 里含定界符 → 而采集面恰好有 `ps -eo ... cmd`（top_cpu_procs / top_mem_procs）
// → ps 把**批处理脚本自身的命令行**打印进 stdout → 该 stdout 含定界符 →
// 切分判定「段数 > n+1」→ **整批结果丢弃**。
//
// 失效形态极隐蔽：不是采集不到，而是**采集到别的**——同一批里其他命令的
// 正常结果被一起丢掉，只留一句 collision 错误。实测（Docker 容器诊断）：
// 3 次跑 3 次中。
//
// 修法：定界符走**环境变量**，脚本正文只引用变量名。
// `ps -eo cmd` 只打印 argv，**不打印环境变量** → 自观测看不到定界符。
func TestBatchScriptEnvModeKeepsDelimiterOutOfScriptText(t *testing.T) {
	delim := "__AIOPS_BATCH_DELIM_abc123__"
	cmds := []string{"cat /proc/loadavg", "ps -eo pid,cmd"}

	// 走**生产决策点**（batchScriptFor），不是辅助函数——
	// 否则「把 envOK 传成 false」这种变异照样全绿，用例钉不住任何东西。
	script := batchScriptFor(cmds, delim, true)
	if strings.Contains(script, delim) {
		t.Fatalf("env 模式下真实定界符不得出现在脚本文本里（否则 ps 自观测会撞）:\n%s", script)
	}
	// 但脚本必须仍能产出定界符（靠环境变量引用）。
	if !strings.Contains(script, `"$`+delimEnvName+`"`) {
		t.Fatalf("env 模式下脚本应引用环境变量 %s:\n%s", delimEnvName, script)
	}
	// 每条命令后仍要有一个定界符输出（否则切不出段）。
	if got := strings.Count(script, `"$`+delimEnvName+`"`); got != len(cmds) {
		t.Fatalf("应每条命令后各一个定界符标记，实得 %d（命令数 %d）", got, len(cmds))
	}
}

// 降级路径（env 不可用时）仍要把定界符写进脚本——否则切不出段。
func TestBatchScriptTextModePutsDelimiterInScript(t *testing.T) {
	delim := "__AIOPS_BATCH_DELIM_abc123__"
	cmds := []string{"cat /proc/loadavg"}

	script := batchScriptFor(cmds, delim, false)
	if !strings.Contains(script, delim) {
		t.Fatalf("脚本文本模式必须含真实定界符（否则切不出段）:\n%s", script)
	}
}

// env 模式与文本模式的**命令正文必须逐字相同**——
// 差别只在定界符标记的写法，不在命令本身。
// 这条钉住「换实现不改行为」。
func TestBatchScriptEnvModeKeepsCommandsIdentical(t *testing.T) {
	cmds := []string{"cat /proc/loadavg", "free -h", "df -h"}
	textMode := buildBatchScript(cmds, "D")
	envMode := buildBatchScriptWith(cmds, "D", true)

	strip := func(s string) []string {
		out := make([]string, 0)
		for _, line := range strings.Split(s, "\n") {
			if line == "echo D" || line == `echo "$AIOPS_BATCH_DELIM"` {
				continue
			}
			out = append(out, line)
		}
		return out
	}
	a, b := strip(textMode), strip(envMode)
	if len(a) != len(b) {
		t.Fatalf("命令行数应相同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("第 %d 行命令应逐字相同:\n  text=%q\n  env =%q", i, a[i], b[i])
		}
	}
}
