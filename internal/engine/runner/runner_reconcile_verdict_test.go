// loopReconcileVerdict 回归钉（批703）：对账裁决必须按**裸名**判变更类——
// 账本 Entry.Tool 是暴露名（生产 43 实录 ask-ops.xxx 形态），不剥前缀则
// IsMutatingTool 恒 false ⇒ 变更类恢复被放行重做（fail-open）。批745 同源教训。
package runner

import (
	"strings"
	"testing"

	"github.com/yi-nology/goagent-kernel/invocation"
)

func TestLoopReconcileVerdictExposedNameMutatingRejected(t *testing.T) {
	// 暴露名形态的变更类工具（生产账本实录形态）：必须被拒，绝不放行重做。
	e := invocation.Entry{Tool: "ask-ops.run_approved_command", State: invocation.StateUncertain}
	st, _, err := loopReconcileVerdict(e)
	if err == nil {
		t.Fatalf("暴露名变更类必须拒绝（不剥前缀会 fail-open 放行重做）: state=%s", st)
	}
	if !strings.Contains(err.Error(), "不猜") {
		t.Fatalf("拒绝原因应带红线文案: %v", err)
	}

	// 裸名形态的变更类工具同样拒绝。
	e2 := invocation.Entry{Tool: "run_approved_command", State: invocation.StateUncertain}
	if _, _, err := loopReconcileVerdict(e2); err == nil {
		t.Fatal("裸名变更类必须拒绝")
	}

	// 暴露名形态的只读工具：放行重做（未生效语义）。
	e3 := invocation.Entry{Tool: "ask-ops.get_performance_snapshot", State: invocation.StateUncertain}
	st3, _, err3 := loopReconcileVerdict(e3)
	if err3 != nil || st3 != invocation.StateExecuting {
		t.Fatalf("暴露名只读应放行重做（executing）: state=%s err=%v", st3, err3)
	}

	// 无 server 前缀的裸名只读：同样放行。
	e4 := invocation.Entry{Tool: "echo", State: invocation.StateExecuting}
	if st4, _, err4 := loopReconcileVerdict(e4); err4 != nil || st4 != invocation.StateExecuting {
		t.Fatalf("裸名只读应放行重做: state=%s err=%v", st4, err4)
	}
}
