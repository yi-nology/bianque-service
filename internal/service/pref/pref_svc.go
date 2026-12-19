// 助手个人偏好（0.20 LoopForge「AI 助手偏好」对齐）：新会话缺省值单点。
//
// 语义边界：偏好只影响**新建会话**的缺省档（会话设定/思考档/执行策略档），
// 会话内随时可改；显式请求压过偏好；策略档仍过 admitSessionPolicy 同一道闸。
package pref

import (
	"context"
	"strings"

	"github.com/oagentkit/toolgate/policy"
	"gorm.io/gorm"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

// MaxCustomRules 自定义规则限长（rune）：与会话设定同限（session.MaxCustomInstruction）——
// 偏好最终以会话设定形态落地，超限在保存时就拒绝，而不是创建会话时才炸。
// LoopForge「AI 助手设置 · 自定义规则」同为 4000，对齐该上限。
const MaxCustomRules = 4000

// Pref 归一后的个人偏好（新会话缺省值 + 会话内行为偏好）。
type Pref struct {
	CustomRules string
	Thinking    string
	PolicyMode  string
	// SteerOnSend 生成中发送：true=立即发送（引导/接管），false=排队（缺省）。
	SteerOnSend bool
}

// Svc 个人偏好服务（按登录身份存取）。
type Svc struct{ db *gorm.DB }

// New 构造个人偏好服务。
func New(db *gorm.DB) *Svc { return &Svc{db: db} }

// Get 读取个人偏好；无记录/空身份返回零值。
func (s *Svc) Get(ctx context.Context, username string) (Pref, error) {
	row, err := repo.GetUserPref(ctx, s.db, username)
	if err != nil || row == nil {
		return Pref{}, err
	}
	return Pref{CustomRules: row.CustomRules, Thinking: row.Thinking, PolicyMode: row.PolicyMode, SteerOnSend: row.SteerOnSend}, nil
}

// Save 校验并保存个人偏好；空串=清除该项偏好。
func (s *Svc) Save(ctx context.Context, username string, in Pref) (Pref, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return Pref{}, ekiterrors.NewForbiddenError("助手偏好需要登录态")
	}
	rules := strings.TrimSpace(in.CustomRules)
	if len([]rune(rules)) > MaxCustomRules {
		return Pref{}, ekiterrors.NewBadRequestError("自定义规则过长（≤4000 字）")
	}
	thinking := strings.TrimSpace(strings.ToLower(in.Thinking))
	switch thinking {
	case "", "auto", "on", "off":
	default:
		return Pref{}, ekiterrors.NewBadRequestError("思考档非法（auto|on|off）")
	}
	mode := strings.TrimSpace(strings.ToLower(in.PolicyMode))
	if mode != "" && !policy.ValidMode(mode) {
		return Pref{}, ekiterrors.NewBadRequestError("执行策略档非法（confirm|auto|plan|full）")
	}
	row := &model.UserPref{
		Username: username, CustomRules: rules, Thinking: thinking, PolicyMode: mode,
		SteerOnSend: in.SteerOnSend,
	}
	if err := repo.UpsertUserPref(ctx, s.db, row); err != nil {
		return Pref{}, err
	}
	return Pref{CustomRules: row.CustomRules, Thinking: row.Thinking, PolicyMode: row.PolicyMode, SteerOnSend: row.SteerOnSend}, nil
}
