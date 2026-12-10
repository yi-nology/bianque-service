// 工作流版本面（M4-A，spec §6.1）：草稿保存/发布/回滚/漂移检测。
//
// 语义：
//   - SaveDraft：只写修订行，不动 template.Spec（运行时读取面保持稳定）；同内容哈希
//     幂等（不新增修订）。
//   - Publish：把目标修订写回 template.Spec + published_rev/live_hash（引擎读取面切换）；
//     旧 published 归档；同修订重复发布=幂等。
//   - Rollback：发布一个历史修订（同 publish 路径，审计 action 区分）。
//   - 漂移：template.Spec 当前哈希 ≠ 已发布修订哈希（legacy Update 直改/DB 手改都会显形）。
package chain

import (
	"context"
	"strings"
	"time"

	enc "github.com/oekit/pkg/encoding"
	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"github.com/yi-nology/goagent-kernel/eventbus"
)

// ChainRevisionView 修订视图（wire 映射在 handler）。
type ChainRevisionView struct {
	Rev       int       `json:"rev"`
	Hash      string    `json:"hash"`
	State     string    `json:"state"`
	Note      string    `json:"note,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// SpecYAML 该修订的 YAML 全文（#9 版本 diff：前端双选对比；只在版本面透出，
	// 列表/运行面不带——与 template.Spec 同一内容源，发布时整段写入）。
	SpecYAML string `json:"spec_yaml,omitempty"`
}

// ChainVersionInfo 版本总览（发布指针 + 漂移 + 修订清单）。
type ChainVersionInfo struct {
	ChainID       string              `json:"chain_id"`
	PublishedRev  int                 `json:"published_rev"`
	LiveHash      string              `json:"live_hash"`
	PublishedHash string              `json:"published_hash,omitempty"`
	Drifted       bool                `json:"drifted"`
	Revisions     []ChainRevisionView `json:"revisions"`
}

func revisionView(m *model.ChainRevision) ChainRevisionView {
	return ChainRevisionView{
		Rev: m.Rev, Hash: m.Hash, State: m.State, Note: m.Note,
		CreatedBy: m.CreatedBy, CreatedAt: m.CreatedAt,
		SpecYAML: string(m.Spec),
	}
}

// SaveDraft 保存草稿修订：同内容（哈希一致）幂等返回已有修订；否则 rev=最新+1。
// 不触碰 template.Spec——发布才切换运行时读取面。
func (s *ChainSvc) SaveDraft(ctx context.Context, id, specYAML, note, by string) (*model.ChainRevision, bool, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, false, err
	}
	if _, probs := s.ValidateSpec(tpl.Slug, []byte(specYAML)); len(blockingProbs(probs)) > 0 {
		return nil, false, ekiterrors.NewBadRequestError("链模板校验失败: " + strings.Join(blockingProbs(probs), "; "))
	}
	hash := enc.Sha256(specYAML)
	rev := 1
	latest, err := repo.LatestChainRevision(ctx, s.db, id)
	switch {
	case err == nil:
		if latest.Hash == hash {
			return latest, false, nil // 同内容不新增修订（幂等发布的前置）
		}
		rev = latest.Rev + 1
	case ekiterrors.Is(err, repo.ErrChainRevisionNotFound):
		// 首修订
	default:
		return nil, false, err
	}
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 512 {
		note = string([]rune(note)[:512])
	}
	row := &model.ChainRevision{
		ChainID: id, Rev: rev, Spec: []byte(specYAML), Hash: hash,
		State: model.ChainRevDraft, Note: note, CreatedBy: by,
	}
	if err := repo.CreateChainRevision(ctx, s.db, row); err != nil {
		return nil, false, err
	}
	s.emitAudit(ctx, eventbus.EventChainUpdated, tpl, map[string]any{
		"version_action": "save_draft", "rev": rev, "hash": hash, "by": by,
	})
	return row, true, nil
}

// PublishRevision 发布修订（rev=0 ⇒ 最新修订）。幂等：目标已是发布态且指针/内容一致时
// 不重复写。发布即切换 template.Spec（引擎快照刷新；运行中会话不受影响）。
func (s *ChainSvc) PublishRevision(ctx context.Context, id string, rev int, by string) (*ChainVersionInfo, error) {
	return s.publishRev(ctx, id, rev, by, "publish")
}

// RollbackRevision 回滚到历史修订（必须显式 rev>0；语义=发布旧修订）。
func (s *ChainSvc) RollbackRevision(ctx context.Context, id string, rev int, by string) (*ChainVersionInfo, error) {
	if rev <= 0 {
		return nil, ekiterrors.NewBadRequestError("回滚必须指定目标修订号")
	}
	return s.publishRev(ctx, id, rev, by, "rollback")
}

func (s *ChainSvc) publishRev(ctx context.Context, id string, rev int, by, action string) (*ChainVersionInfo, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	var target *model.ChainRevision
	if rev > 0 {
		target, err = repo.GetChainRevision(ctx, s.db, id, rev)
		if ekiterrors.Is(err, repo.ErrChainRevisionNotFound) {
			return nil, ekiterrors.NewBadRequestError("目标修订不存在")
		}
	} else {
		target, err = repo.LatestChainRevision(ctx, s.db, id)
		if ekiterrors.Is(err, repo.ErrChainRevisionNotFound) {
			return nil, ekiterrors.NewBadRequestError("没有可发布的修订（先保存草稿）")
		}
	}
	if err != nil {
		return nil, err
	}
	// 发布旧修订也可能引用已下线专家：显式校验，不把坏引用切进运行时。
	if _, probs := s.ValidateSpec(tpl.Slug, target.Spec); len(blockingProbs(probs)) > 0 {
		return nil, ekiterrors.NewBadRequestError("修订内容校验失败: " + strings.Join(blockingProbs(probs), "; "))
	}
	published, err := repo.GetPublishedChainRevision(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	liveHash := enc.Sha256(string(tpl.Spec))
	if published != nil && published.Rev == target.Rev && tpl.LiveHash == target.Hash && liveHash == target.Hash {
		return s.ChainVersions(ctx, id) // 幂等：同修订同内容重复发布
	}
	if err := repo.ArchivePublishedChainRevisions(ctx, s.db, id); err != nil {
		return nil, err
	}
	if err := repo.SetChainRevisionState(ctx, s.db, target.ID, model.ChainRevPublished); err != nil {
		return nil, err
	}
	if err := repo.UpdateChainPublishPoint(ctx, s.db, id, target.Rev, target.Spec, target.Hash); err != nil {
		return nil, err
	}
	fresh, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	if fresh.Enabled && s.refresher != nil {
		if err := s.refresher(); err != nil {
			s.warnf("链发布后刷新视图失败: slug=%s rev=%d err=%v", fresh.Slug, target.Rev, err)
		}
	}
	s.emitAudit(ctx, eventbus.EventChainUpdated, fresh, map[string]any{
		"version_action": action, "rev": target.Rev, "hash": target.Hash, "by": by,
	})
	return s.ChainVersions(ctx, id)
}

// ChainVersions 版本总览：发布指针、live 哈希、漂移判定与修订清单（rev 倒序）。
func (s *ChainSvc) ChainVersions(ctx context.Context, id string) (*ChainVersionInfo, error) {
	tpl, err := repo.GetChainTemplate(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	rows, err := repo.ListChainRevisions(ctx, s.db, id)
	if err != nil {
		return nil, err
	}
	info := &ChainVersionInfo{
		ChainID: id, PublishedRev: tpl.PublishedRev,
		LiveHash:  enc.Sha256(string(tpl.Spec)),
		Revisions: make([]ChainRevisionView, 0, len(rows)),
	}
	for i := range rows {
		info.Revisions = append(info.Revisions, revisionView(&rows[i]))
		if rows[i].State == model.ChainRevPublished {
			info.PublishedHash = rows[i].Hash
		}
	}
	// 漂移只在「曾发布」时有意义：live 与 published 哈希不等 ⇒ 运行时内容已脱离版本面。
	info.Drifted = info.PublishedHash != "" && info.PublishedHash != info.LiveHash
	return info, nil
}
