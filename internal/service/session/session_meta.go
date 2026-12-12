package session

// session_meta.go 会话属性与治理面：挂团队、案例报告读取、目标驻留（P3-1）、思考/
// 对话档位（P2-4/批次四十）、跨轮记忆（批次三十六）、终态删除、只读分享（token 制）。
// 自 session_svc.go 按域拆出（2026-10-04 收敛轮）——同包零行为变化。

import (
	"context"
	"fmt"
	"strings"

	"github.com/golang-jwt/jwt/v4"
	"github.com/oekit/gormx/tenant"
	mw "github.com/oekit/middleware/contrib"
	ekiterrors "github.com/oekit/pkg/errors"
	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/common"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	"github.com/oagentkit/textx/textutil"
	"github.com/oagentkit/toolgate/policy"
	"github.com/yi-nology/goagent-kernel/eventbus"
	"github.com/yi-nology/goagent-kernel/protocol"
)

// SetSessionTeam 会话挂团队（批次九十四）：属主或 admin 可挂；非 admin 须为团队成员；
// 团队须存在。空 teamSlug=摘除（回既有归属语义）。机创会话（告警/自动化/链）不挂团队
// ——团队语义只对人为创建的会话成立。
func (s *SessionSvc) SetSessionTeam(ctx context.Context, sessionID, teamSlug string, v identity.Viewer) error {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return err
	}
	if ok, _ := s.CanManage(ctx, sessionID, v); !ok {
		return ekiterrors.NewForbiddenError("仅属主或管理员可设置团队")
	}
	teamSlug = strings.TrimSpace(teamSlug)
	if teamSlug == "" {
		return repo.SetSessionTeamID(ctx, s.db, sessionID, "")
	}
	if _, err := repo.GetTeam(ctx, s.db, teamSlug); err != nil {
		return ekiterrors.NewBadRequestError(fmt.Sprintf("团队不存在: %s", teamSlug))
	}
	if !v.Admin() && !s.teams.IsMember(ctx, teamSlug, v.Identity) {
		return ekiterrors.NewForbiddenError(fmt.Sprintf("非团队成员不可挂团队 %s", teamSlug))
	}
	// 团队每日配额（批次一百二十）：admin 不限（公平闸不拦管理员）；当日挂团会话数达
	// 上限 429。摘团（teamSlug 空）不走此分支不计数；机创 stamp 路径不经本函数不闸。
	if s.teamSessionQuota > 0 && !v.Admin() {
		if n, err := repo.CountSessionsByTeamToday(ctx, s.db, teamSlug); err == nil && n >= int64(s.teamSessionQuota) {
			return ekiterrors.NewBizErrorWithStatus(429, 429,
				fmt.Sprintf("团队 %s 今日挂团会话已达上限（%d），明日再试或联系管理员", teamSlug, s.teamSessionQuota))
		}
	}
	return repo.SetSessionTeamID(ctx, s.db, sessionID, teamSlug)
}

// ReportByCase 案例最终报告（Markdown；view=summary 时服务端重渲染受众摘要档，批次一百四十三）。
// 摘要档只在协议投影（FinalReportJSON，批次一百三十七）在位时生效——文案轮/存量行无投影，
// 诚实回退完整档（宁可给全文，不造一份缺证据细节的假摘要）；投影损坏同回退不炸面。
func (s *SessionSvc) ReportByCase(ctx context.Context, caseID, view string) (string, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	var sess model.Session
	err := s.db.WithContext(ctx).Where("case_id = ?", caseID).First(&sess).Error
	if ekiterrors.Is(err, gorm.ErrRecordNotFound) {
		return "", ekiterrors.NewNotFoundError(fmt.Sprintf("案例 %s 不存在", caseID))
	}
	if err != nil {
		return "", err
	}
	if sess.FinalReport == "" {
		return "", ekiterrors.NewConflictError(fmt.Sprintf("报告尚未生成（status=%s）", sess.Status))
	}
	if view == string(protocol.ViewSummary) && strings.TrimSpace(sess.FinalReportJSON) != "" {
		if r, perr := protocol.ParseReport(sess.FinalReportJSON); perr == nil {
			return protocol.RenderView(r, protocol.ViewSummary), nil
		}
	}
	return sess.FinalReport, nil
}

// ── 会话目标驻留（P3-1）──

// SetGoal 绑定/替换会话目标：active 目标覆写 objective；终态目标重设=重新激活从零计轮。
func (s *SessionSvc) SetGoal(ctx context.Context, sessionID, objective string) (*model.SessionTarget, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return nil, ekiterrors.NewBadRequestError("objective 必填")
	}
	if len(objective) > MaxInputLen {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("objective 超长（>%d 字节）", MaxInputLen))
	}
	tgt, err := repo.SetSessionTarget(ctx, s.db, sessionID, objective)
	if err != nil {
		return nil, err
	}
	s.sched.Publish(sessionID, "", nil, eventbus.EventGoalSet, "info",
		map[string]any{"goal_id": tgt.ID, "iteration": tgt.Iteration, "objective": textutil.TruncEllipsis(objective, 200)})
	return tgt, nil
}

// CancelGoal 取消会话目标（active→cancelled 条件迁移；paused 目标亦可经此关闭）。
func (s *SessionSvc) CancelGoal(ctx context.Context, sessionID string) (bool, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	tgt, err := repo.GetActiveTarget(ctx, s.db, sessionID)
	if err != nil || tgt == nil {
		return false, err
	}
	return repo.TransitionSessionTarget(ctx, s.db, tgt.ID, repo.TargetActive, repo.TargetCancelled, 0, "", "")
}

// GetGoal 会话当前 active 目标（无则 nil）。
func (s *SessionSvc) GetGoal(ctx context.Context, sessionID string) (*model.SessionTarget, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return repo.GetActiveTarget(ctx, s.db, sessionID)
}

// ── 会话级思考档位（P2-4）──

// setSessionEnum 会话单列枚举档位设置的公共骨架：归一（TrimSpace+小写，空=auto）→
// 枚举校验 → 会话存在性 → 单列写 → 回读。思考档位/对话模式共用，第三个同类档位
// （如 effort）直接复用，不再复制 14 行。
func (s *SessionSvc) setSessionEnum(ctx context.Context, sessionID, mode, allowed string,
	apply func(ctx context.Context, sessionID, mode string) error) (*model.Session, error) {
	mode = strings.TrimSpace(strings.ToLower(mode))
	if mode == "" {
		mode = "auto"
	}
	if !strings.Contains(":"+allowed+":", ":"+mode+":") {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("mode 非法: %q（%s）", mode, strings.ReplaceAll(allowed, ":", "|")))
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	if err := apply(ctx, sessionID, mode); err != nil {
		return nil, err
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// SetThinking 设置会话思考档位：auto|on|off（空=auto）。下一轮编排生效（本轮进行中的
// 调用按已读取档位跑完）。
func (s *SessionSvc) SetThinking(ctx context.Context, sessionID, mode string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return s.setSessionEnum(ctx, sessionID, mode, "auto:on:off", func(c context.Context, sid, m string) error {
		return repo.SetSessionThinking(c, s.db, sid, m)
	})
}

// Rename 会话标题重命名（任意状态；标题列单写——首条 user_input 事件原文不动，历史不丢）。
func (s *SessionSvc) Rename(ctx context.Context, sessionID, title string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, ekiterrors.NewBadRequestError("标题不能为空")
	}
	if len([]rune(title)) > 120 {
		return nil, ekiterrors.NewBadRequestError("标题过长（≤120 字）")
	}
	if err := repo.UpdateSessionTitle(ctx, s.db, sessionID, title); err != nil {
		return nil, err
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// ── 跨轮记忆面（批次三十六）──

// SessionMemory 会话压缩面行（详情页记忆面下发；无折叠行=nil）。
func (s *SessionSvc) SessionMemory(ctx context.Context, sessionID string) (*model.SessionCompact, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return repo.GetSessionCompact(ctx, s.db, sessionID)
}

// CompactSession 手动压缩（页面「立即压缩」，对标 ZCode /compact）：调度器 CompactNow
// 无视压力阈值强制折叠一轮；running/waiting_approval 由调度器拒绝。
func (s *SessionSvc) CompactSession(ctx context.Context, sessionID string) (bool, string, int, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	if s.sched == nil {
		return false, "", 0, ekiterrors.NewBadRequestError("调度器未装配")
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return false, "", 0, err
	}
	return s.sched.CompactNow(ctx, s.db, sessionID)
}

// ── 会话对话模式（批次四十，对标 ZCode runtime_mode）──

// SetSessionMode 设置对话模式：auto|quick|deep|general|explore（空=auto；general/explore
// 为批次二百零五双轨扩档，spec §6）。下一轮编排生效（进行中的轮按已读模式跑完）。
// 模式只改流程选择，审批闸门/执行策略不受影响。
func (s *SessionSvc) SetSessionMode(ctx context.Context, sessionID, mode string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return s.setSessionEnum(ctx, sessionID, mode, "auto:quick:deep:general:explore", func(c context.Context, sid, m string) error {
		return repo.SetSessionConvMode(c, s.db, sid, m)
	})
}

// SetSessionInstruction 会话级自定义设定（批次二百三十五「灵魂设定」）：自由文本非枚举，
// 不走 setSessionEnum 骨架——归一（TrimSpace）+限长校验+存在性+单列写+回读。空串=清除。
// 下一轮编排生效（进行中的环节按已组装提示跑完）。
func (s *SessionSvc) SetSessionInstruction(ctx context.Context, sessionID, instruction string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	instruction, err := normalizeCustomInstruction(instruction)
	if err != nil {
		return nil, err
	}
	if _, err := repo.GetSession(ctx, s.db, sessionID); err != nil {
		return nil, err
	}
	if err := repo.SetSessionCustomInstruction(ctx, s.db, sessionID, instruction); err != nil {
		return nil, err
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// SetPolicyMode 运行中切换执行策略模式：confirm|auto|plan|full（批次二百五十，
// spec 2026-10-09-dialog-zcode-alignment §1）。下一轮生效（进行中的轮按已读档位跑完，
// thinking 同纪律）。切换恒为人的操作——审批分离开关开启（require_separate_approver）
// 时切 auto|full 拒绝：admitSessionPolicy 把人为创建钳在 confirm，切换面开口等于把
// 同一道闸从创建侧绕回（自提自批从决策面挪到切换面）；plan/confirm 为从严或中性档
// （plan 批准不执行，无自提自批放行动作）不受钳。L4/灾难命令黑名单任何模式不豁免为
// 既有法律，本方法不改裁决矩阵。
func (s *SessionSvc) SetPolicyMode(ctx context.Context, sessionID, mode string) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	mode = strings.TrimSpace(strings.ToLower(mode))
	if !policy.ValidMode(mode) {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("policy_mode 非法: %q（confirm|auto|plan|full）", mode))
	}
	if s.enforceHumanConfirm && (mode == string(policy.ModeAuto) || mode == string(policy.ModeFull)) {
		return nil, ekiterrors.NewForbiddenError("审批分离开关已开启：拒绝切换 auto|full（创建面同法钳制；plan/confirm 不触放行可切，或请管理员关闭分离开关）")
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	from := sess.PolicyMode
	if err := repo.SetSessionPolicyMode(ctx, s.db, sessionID, mode); err != nil {
		return nil, err
	}
	if s.sched != nil {
		level := "info"
		if mode == string(policy.ModeFull) {
			level = "warn" // 「配置齐即激活须显性化」纪律：全免档切换必须醒目留痕
		}
		s.sched.Publish(sessionID, sess.CaseID, nil, eventbus.EventOperationAudited, level, map[string]any{
			"op_type": "policy_mode_switch", "from": from, "to": mode,
		})
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// SetModel 会话级选模（批次二百五十二，spec dialog-zcode-alignment §3 全量开放）：
// profile=档案名（已装配链单源校验）或空串=清除回落平台角色路由；下一轮生效（进行
// 中的轮按已读档案跑完，thinking 同纪律）。校验经 modelProbe 注入缝——service 不
// import llm 链实现（写面校验与路由器快照同源，handler 不复制判据）。档案悬空
// （保存后被删/停用/摘密钥）在 SetModel 当场 400 拒写；存量会话悬空由调度侧
// model_fallback 事件显形回落，不清列（保留意图痕迹供档案恢复）。
// cred: 前缀（批次二百五十七 用户自带端点）：探针分支判 llm_api 凭证存在/启用/
// 对操作者可见（凭证可见性判据单源）；执行期使用作用域另有逐轮闸（resolver）。
//
// tenant:iso 会话归属隔离在 handler manageGuard（属主或 admin）＋匿名强制缺省
// 拒写——本函数按 session_id 定点改会话，不按 team_id 过滤读面。
func (s *SessionSvc) SetModel(ctx context.Context, sessionID, profile string, v identity.Viewer) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	profile = strings.TrimSpace(profile)
	if profile != "" && s.modelProbe != nil && !s.modelProbe(ctx, profile, v) {
		return nil, ekiterrors.NewBadRequestError(fmt.Sprintf("模型档案 %q 不可用（不存在/已停用/密钥未配/无权可见）；可选清单见 /api/v1/models，或置空回落平台缺省", profile))
	}
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	from := sess.ModelProfile
	if err := repo.SetSessionModelProfile(ctx, s.db, sessionID, profile); err != nil {
		return nil, err
	}
	if s.sched != nil {
		s.sched.Publish(sessionID, sess.CaseID, nil, eventbus.EventOperationAudited, "info", map[string]any{
			"op_type": "model_profile_switch", "from": from, "to": profile,
		})
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// WithModelProbe 注入选模档案存在性/可见性校验（批次二百五十二；组合根以路由器快照
// HasProfile 装配，批次二百五十七扩 cred: 凭证分支——校验面与装配面单源，档案热删
// 即时生效；签名带 ctx/viewer 供凭证可见性判定）。
func (s *SessionSvc) WithModelProbe(fn func(ctx context.Context, name string, v identity.Viewer) bool) *SessionSvc {
	s.modelProbe = fn
	return s
}

// SetSessionPinned 运行中钉/解钉专家（批次二百五十五，spec dialog-zcode-alignment §5
// 拆批——@提及通道）：slug 空=解钉回落自动路由；非空复用创建面两道校验缝单源
// （ValidateExpertSlugFor=存在性+团队派发闸，机器豁免键=会话 creator 而非操作者——
// 钉扎动作是人发起的，v 传操作者 Viewer，creator 传会话 Creator 保持与创建面同语义）。
// 写列走既有 SetPinnedExpert 通道（粘性锚点），下一轮生效（进行中轮按已读锚点跑完）；
// 审计留痕 operation_audited pinned_expert_switch。
//
// tenant:iso 会话归属隔离在 handler manageGuard（属主或 admin）——本函数按
// session_id 定点改会话，不按 team_id 过滤读面。
func (s *SessionSvc) SetSessionPinned(ctx context.Context, sessionID, slug string, v identity.Viewer) (*model.Session, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	slug = strings.TrimSpace(slug)
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if slug != "" {
		if err := s.ValidateExpertSlugFor(slug, v, sess.Creator); err != nil {
			return nil, err
		}
	}
	from := sess.PinnedExpert
	if err := repo.SetSessionPinned(ctx, s.db, sessionID, slug); err != nil {
		return nil, err
	}
	if s.sched != nil {
		s.sched.Publish(sessionID, sess.CaseID, nil, eventbus.EventOperationAudited, "info", map[string]any{
			"op_type": "pinned_expert_switch", "from": from, "to": slug,
		})
	}
	return repo.GetSession(ctx, s.db, sessionID)
}

// Delete 终态会话硬删（级联清事件/环节/审批）。运行中/等待审批/created 不可删——
// 先取消收敛到终态再删；列表清理语义，不做软删（会话非审计主体，审计事件在 audit 面）。
func (s *SessionSvc) Delete(ctx context.Context, sessionID string) error {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return err
	}
	if !model.IsSessionTerminal(sess.Status) {
		return ekiterrors.NewConflictError("仅终态会话可删除（succeeded/failed/cancelled/timed_out）；运行中请先停止")
	}
	// 附件级联（批次八十三）：库行与盘上文件一并清（失败不阻断会话删除——清扫面兜底）。
	if s.atts != nil {
		_ = s.atts.DeleteForSession(ctx, sessionID)
	}
	return repo.DeleteSessionCascade(ctx, s.db, sessionID)
}

// ── 只读分享（token 制，可撤销）：链接 = /console#/share/<token>；查看走普通会话
// 详情/事件接口（查看者与控制台同权），撤销即失效。同一会话至多一条活跃分享，
// 重复分享复用同 token（链接稳定），撤销后再次分享换新 token。
func (s *SessionSvc) Share(ctx context.Context, sessionID, operator string) (*model.SessionShare, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	sess, err := repo.GetSession(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	row, err := repo.UpsertActiveSessionShare(ctx, s.db, sess.SessionID, common.RandChars(24), operator)
	if err != nil {
		return nil, err
	}
	return row, nil
}

// RevokeShare 撤销会话分享（幂等；撤销后旧链接 404）。
func (s *SessionSvc) RevokeShare(ctx context.Context, sessionID string) error {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	return repo.RevokeSessionShare(ctx, s.db, sessionID)
}

// ResolveShare 解析活跃分享 → 会话 ID + 只读分享 JWT（撤销/不存在返回 not found 语义错误）。
// share JWT（role=anonymous + share_session claim）：auth.enabled=true 后匿名持有者
// 无法通过 Bearer 中间件，resolve 放行了、会话详情/事件仍全 401——分享页永远转圈
// （2026-09-22 生产开鉴权首日实弹）。权限边界：该 token 仅在 canView 的活跃分享豁免
// 下可读对应会话，撤销分享即失效；role=anonymous 不得管理面，提问走匿名配额。
func (s *SessionSvc) ResolveShare(ctx context.Context, token string) (string, string, error) {
	ctx = tenant.WithoutScope(ctx) // 团队共享面逃生（见文件头注）
	row, err := repo.GetSessionShareByToken(ctx, s.db, token)
	if err != nil {
		if ekiterrors.Is(err, gorm.ErrRecordNotFound) {
			return "", "", ekiterrors.NewNotFoundError("分享不存在或已撤销")
		}
		return "", "", err
	}
	sid := row.SessionID
	shareJWT, err := mw.JWTGenerateToken(jwt.MapClaims{
		"sub": "share-reader", "role": "anonymous", "share_session": sid,
	})
	if err != nil {
		return "", "", err
	}
	return sid, shareJWT, nil
}
