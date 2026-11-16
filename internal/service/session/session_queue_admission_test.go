package session

// 排队准入判据（批次五百八十五）：判定面收编 kernel scheduling.Policy，
// 拒绝原因用**机器可判词表**（queue_full），与 spawn 容量闸的 in_flight_full 同族。

import (
	"testing"

	"github.com/yi-nology/goagent-kernel/scheduling"

	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// TestQueueAdmissionBoundary 边界：队列深度 < 上限一律放行，等于上限即拒（queue_full）。
//
// 语义与旧实现逐字一致（旧判据 `len(rows) >= QueueMaxItems`）；变的是**判定面**：
// 现在给的是带原因的 Decision，拒绝会被指标按 reason 分档。
func TestQueueAdmissionBoundary(t *testing.T) {
	for queued := 0; queued < repo.QueueMaxItems; queued++ {
		if d := queueAdmission(queued); !d.Admit {
			t.Fatalf("queued=%d（< 上限 %d）应放行，实际拒因 %q", queued, repo.QueueMaxItems, d.Reason)
		}
	}
	d := queueAdmission(repo.QueueMaxItems)
	if d.Admit {
		t.Fatalf("queued=%d（= 上限）应拒", repo.QueueMaxItems)
	}
	if d.Reason != scheduling.ReasonQueueFull {
		t.Fatalf("拒绝原因必须是 %q（机器可判词表），实际 %q", scheduling.ReasonQueueFull, d.Reason)
	}
}
