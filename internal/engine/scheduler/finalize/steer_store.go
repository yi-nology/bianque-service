package finalize

// steer_store.go -- kernel steer.Run integration (M1d, spec section 4.5 /
// m0-verdicts #6): takeover finalization migrates from the hand-written path
// (report-before-migrate: the losing arm could clobber the winner's final
// report) onto kernel steer.Run, which enforces the issue #205 write-order
// discipline (arbitrate first, report only on hit) and the queue-aware Decide
// (empty queue -> fail arm instead of an empty turn).
//
// Text stays in the host: Header / FailReport are host-injected; SetReport is
// host storage. Only the mechanism is upstreamed.

import (
	"context"
	"encoding/json"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/engine/scheduler/contract"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/protocol"
	ksteer "github.com/yi-nology/goagent-kernel/steer"
)

// steerStore kernel steer.Store adapter over host repo (session-closed).
type steerStore struct {
	db  *gorm.DB
	sid string
	f   *Finalizer
}

// ReadSteps done-steps listing for kernel BuildSummary. The succeeded-only
// filter and truncation live in kernel Caps; malformed report JSON = empty
// summary, never blocks finalize (same tolerance as the hand-written path).
func (s *steerStore) ReadSteps(ctx context.Context) ([]ksteer.DoneStep, error) {
	rows, err := repo.ListStepsBySession(ctx, s.db, s.sid)
	if err != nil {
		return nil, err
	}
	out := make([]ksteer.DoneStep, 0, len(rows))
	for _, st := range rows {
		var rep protocol.Report
		_ = json.Unmarshal(st.ReportJSON, &rep)
		out = append(out, ksteer.DoneStep{
			Slug:    st.AgentSlug,
			Summary: strings.TrimSpace(rep.Summary),
			Status:  st.Status,
		})
	}
	return out, nil
}

// HasQueue pending (admitted) queue entries exist? Read failure = no-queue
// (conservative side: no empty turn) -- kernel Decide semantics.
func (s *steerStore) HasQueue(ctx context.Context) (bool, error) {
	rows, err := repo.ListAdmittedInputs(ctx, s.db, s.sid)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// SetReport overwrite the final report. Only called after Migrate hit (kernel
// issue #205 discipline). Host appends the unfinished-steps note uniformly
// (relevant in both arms).
func (s *steerStore) SetReport(ctx context.Context, text string) error {
	note := s.f.Queue().InterruptedStepsNote(ctx, s.db, s.sid, false)
	return repo.SetSessionFinal(ctx, s.db, s.sid, text+note, nil)
}

// Migrate atomic conditional migration running -> to (created|failed).
// ok=false = 0 rows (another path took over) -- kernel folds to a silent loser.
func (s *steerStore) Migrate(ctx context.Context, from []string, to string) (bool, error) {
	if len(from) != 1 {
		return false, ekiterrors.Newf("steer migrate: kernel passes single from-state, got %v", from)
	}
	return repo.UpdateSessionStatus(ctx, s.db, s.sid, from[0], to)
}

// steerCapFromContract host cap single-source -> kernel Caps.
func steerCaps() ksteer.Caps {
	return ksteer.Caps{StepSummary: contract.CapSteerStepSummary, Report: contract.CapSteerReport}
}
