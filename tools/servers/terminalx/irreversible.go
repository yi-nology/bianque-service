// 不可逆命令的静态判定（批693）：接 oagentkit/tools/bashguard 的真 shell AST。
//
// # 补的是正则面的哪一段
//
// 本包的黑名单/high_risk 是 Python 对拍的正则（非锚定 re.search 语义，10 条原文
// 与上游逐字一致）——它只能覆盖**写法恰好命中原文**的原型：
//
//	rm -rf /            → 黑名单（硬拒）
//	rm -rf /data        → high_risk（要确认）
//
// 但同一破坏面换个写法就漏：
//
//	find /data -delete          正则不命中 → 此前按 low 直接执行
//	truncate -s 0 /var/log/x    同上
//	chmod -R 000 /etc           同上（正则只有 chmod 的 action 分级）
//	systemctl disable nginx     同上（正则只有 systemctl stop）
//	bash -c 'wipefs -a /dev/sdb' 同上（包装器里的内核命令正则看不见）
//	docker exec web find /app -delete  同上
//
// bashguard 不匹配文本，而是把命令解析成真 shell AST：剥包装器（bash -c /
// docker exec / sudo / xargs …）、展开全部调用（管道/子 shell/命令替换都可见）、
// 走**独立于只读表的不可逆表**（rm 递归 / dd of= / mkfs / wipefs / systemctl
// reboot|disable / chmod -R / kill -9 / find -delete / 写设备重定向 …）。
// 它回答的是「这条命令一旦跑就收不回来」——正是确认令牌该拦的那一档。
//
// # 处置口径（与既有层不重不漏）
//
//   - 硬拒（无可确认）只留给正则黑名单的灾难原型，语义不动；
//   - bashguard 命中不可逆 ⇒ 按 **high** 处置（签发确认令牌，确认后可执行）——
//     不升级为硬拒：`find /tmp/x -delete` 这类操作在受审变更面里是合法的，
//     拦死会把安全门变成功能故障；
//   - **未评估**（超长 >10KB / 解析失败）⇒ 同样 high（保守侧）：bashguard 的
//     契约写明「未评估 = 判不了」，不得当「已判安全」放行。超长路径它另有
//     头/尾窗 best-effort 扫描，窗口内命中的不可逆动作照常报 Destructive。
//
// # 归一化输入
//
// 传入的是 `normalizeForMatch` 之后的命令（与正则面同源）：Unicode 空白/数字
// 已折成 ASCII——对 AST 解析是**放宽**（NBSP 折成空格后 `rm\u00a0-rf /` 才会
// 被识别成 rm -rf），与正则面的 fail-open 闭合方向一致。
package terminalx

import (
	"github.com/oagentkit/tools/bashguard"
)

// irreversibleVerdict 静态不可逆判定（bashguard）。
//
// 返回 destructive（命中不可逆规则）、reason（人可读依据，审计/排障用）与
// unevaluated（未进 AST 判定：超长/解析失败）。nil 表 = 上游默认表。
func irreversibleVerdict(command string) (destructive bool, reason string, unevaluated bool) {
	d := bashguard.Analyze(command, nil)
	return d.Destructive, d.DestructiveReason, d.Unevaluated
}
