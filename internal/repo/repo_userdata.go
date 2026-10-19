// repo_userdata 用户数据主体权利面（批次二百六十八，企业级 P0 数据生命周期）：
// GDPR 式导出（subject access）与删除（right to erasure）的数据层单源。
//
// 归属键事实（models.go 勘探）：会话族按 creator=用户名（Session.Creator 登录名兼
// 归属键）；会话子表按 session_id 级联；反馈/IM 绑定/附件按 creator；访问日志与
// 配额按 identity；邀请码按 created_by/used_by；团队成员按 username；凭证仅
// scope=user 且 creator=本人（team/global 档是共享资产不随人走）；记忆原子按
// source_session_id（会话衍生物，本体锚定 host/cluster 不锚定人）。
//
// 删除豁免面（法定/运营留存优先，GDPR Art.17(3)(b) 语义，runbook 成文）：
// bq_audit_log 与 bq_approval 决策记录不删——审计链哈希衔接不可挖行（挖行=断链），
// 审批决策是安全追责依据；user 行匿名化保留同理（审计 actor 字符串保持可追溯但
// 不再指向真人）。
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// SessionIDsByCreator 用户名下全部会话 ID（导出/删除的级联锚）。
func SessionIDsByCreator(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("creator = ?", username).Pluck("session_id", &ids).Error
	return ids, err
}

// ExportUserData 用户数据主体导出（subject access）：按归属键收集全部个人数据面，
// 返回可直接 JSON 序列化的分组集合。user 行剔除口令哈希（凭证类数据不属于
// 「关于主体的信息」，导出无意义且是泄漏面）。
func ExportUserData(ctx context.Context, db *gorm.DB, username string) (map[string]any, error) {
	out := map[string]any{"exported_at": time.Now().UTC().Format(time.RFC3339), "username": username}

	var u model.User
	if err := db.WithContext(ctx).Where("username = ?", username).First(&u).Error; err != nil {
		return nil, err
	}
	out["user"] = map[string]any{
		"username": u.Username, "role": u.Role,
		"oidc_linked": u.OidcSub != nil, "disabled_at": u.DisabledAt,
		"last_login_at": u.LastLoginAt, "created_at": u.CreatedAt,
	}

	sessIDs, err := SessionIDsByCreator(ctx, db, username)
	if err != nil {
		return nil, err
	}
	out["session_ids"] = sessIDs

	var sessions []model.Session
	if err := db.WithContext(ctx).Where("creator = ?", username).Find(&sessions).Error; err != nil {
		return nil, err
	}
	out["sessions"] = sessions

	if len(sessIDs) > 0 {
		var events []model.Event
		if err := db.WithContext(ctx).Where("session_id IN ?", sessIDs).
			Order("id ASC").Find(&events).Error; err != nil {
			return nil, err
		}
		out["events"] = events
	}

	var feedback []model.Feedback
	if err := db.WithContext(ctx).Where("creator = ?", username).Find(&feedback).Error; err != nil {
		return nil, err
	}
	out["feedback"] = feedback

	var bindings []model.ImBinding
	if err := db.WithContext(ctx).Where("creator = ?", username).Find(&bindings).Error; err != nil {
		return nil, err
	}
	out["im_bindings"] = bindings

	var atts []model.Attachment
	if err := db.WithContext(ctx).Where("creator = ?", username).Find(&atts).Error; err != nil {
		return nil, err
	}
	out["attachments"] = atts // Path 列 json:"-" 不外露（磁盘路径非主体数据）

	var logs []model.AccessLog
	if err := db.WithContext(ctx).Where("identity = ?", username).
		Order("id DESC").Limit(5000).Find(&logs).Error; err != nil {
		return nil, err
	}
	out["access_log_recent"] = logs

	var quotas []model.QuotaUsage
	if err := db.WithContext(ctx).Where("identity = ?", username).Find(&quotas).Error; err != nil {
		return nil, err
	}
	out["quota_usage"] = quotas

	var memberships []model.TeamMember
	if err := db.WithContext(ctx).Where("username = ?", username).Find(&memberships).Error; err != nil {
		return nil, err
	}
	out["team_memberships"] = memberships

	var creds []model.Credential
	if err := db.WithContext(ctx).Where("creator = ? AND scope = ?", username, "user").
		Find(&creds).Error; err != nil {
		return nil, err
	}
	for i := range creds {
		creds[i].PayloadEnc = "" // 密文载荷不导出（列本身 json:"-"，双保险清空）
	}
	out["credentials_user_scope"] = creds

	if len(sessIDs) > 0 {
		var atoms []model.MemoryAtom
		if err := db.WithContext(ctx).Where("source_session_id IN ?", sessIDs).
			Find(&atoms).Error; err != nil {
			return nil, err
		}
		out["memory_atoms_derived"] = atoms
	}
	return out, nil
}

// EraseReport 删除回执（表名→行数；审计与响应共用）。
type EraseReport map[string]int64

// EraseUserData 用户数据删除（right to erasure）：会话族级联硬删+按人键面清除+
// user 行匿名化保留（erased-<id>；审计 actor 追溯不指向真人）。事件删除按会话 ID
// 分块（PruneOldEvents 同款纪律：防长事务锁表）。豁免面见文件头注释。
// 返回删除回执与匿名化后的用户名。
func EraseUserData(ctx context.Context, db *gorm.DB, username string) (EraseReport, string, error) {
	rep := EraseReport{}
	var u model.User
	if err := db.WithContext(ctx).Where("username = ?", username).First(&u).Error; err != nil {
		return nil, "", err
	}
	sessIDs, err := SessionIDsByCreator(ctx, db, username)
	if err != nil {
		return nil, "", err
	}

	count := func(table string, res *gorm.DB) error {
		if res.Error != nil {
			return fmt.Errorf("erase %s: %w", table, res.Error)
		}
		rep[table] = res.RowsAffected
		return nil
	}

	if len(sessIDs) > 0 {
		const chunk = 400
		for i := 0; i < len(sessIDs); i += chunk {
			end := min(i+chunk, len(sessIDs))
			batch := sessIDs[i:end]
			if err := count("bq_event", db.WithContext(ctx).
				Where("session_id IN ?", batch).Delete(&model.Event{})); err != nil {
				return nil, "", err
			}
		}
		// 会话子表族（session_id 级联）。
		for _, t := range []struct {
			name  string
			model any
		}{
			{"bq_case_step", &model.CaseStep{}},
			{"bq_session_input", &model.SessionInput{}},
			{"bq_session_target", &model.SessionTarget{}},
			{"bq_session_compact", &model.SessionCompact{}},
			{"bq_session_todo", &model.SessionTodo{}},
			{"bq_session_grant", &model.SessionGrant{}},
			{"bq_session_share", &model.SessionShare{}},
			{"bq_memory_atom", &model.MemoryAtom{}}, // 会话衍生记忆（source_session_id 键）
		} {
			col := "session_id"
			if t.name == "bq_memory_atom" {
				col = "source_session_id"
			}
			if err := count(t.name, db.WithContext(ctx).
				Where(col+" IN ?", sessIDs).Delete(t.model)); err != nil {
				return nil, "", err
			}
		}
		if err := count("bq_session", db.WithContext(ctx).
			Where("creator = ?", username).Delete(&model.Session{})); err != nil {
			return nil, "", err
		}
	}

	// 按人键面。
	for _, t := range []struct {
		name  string
		where string
		model any
	}{
		{"bq_feedback", "creator = ?", &model.Feedback{}},
		{"bq_im_binding", "creator = ?", &model.ImBinding{}},
		{"bq_attachment", "creator = ?", &model.Attachment{}},
		{"bq_access_log", "identity = ?", &model.AccessLog{}},
		{"bq_quota_usage", "identity = ?", &model.QuotaUsage{}},
		{"bq_team_member", "username = ?", &model.TeamMember{}},
		{"bq_invite_code", "created_by = ?", &model.InviteCode{}},
	} {
		if err := count(t.name, db.WithContext(ctx).
			Where(t.where, username).Delete(t.model)); err != nil {
			return nil, "", err
		}
	}
	// user 档凭证（team/global 共享资产不随人走）。
	if err := count("bq_credential", db.WithContext(ctx).
		Where("creator = ? AND scope = ?", username, "user").
		Delete(&model.Credential{})); err != nil {
		return nil, "", err
	}
	// 邀请码 used_by 指向被删者：清指针留码行（码本身是管理资产）。
	if err := db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("used_by = ?", username).Update("used_by", "").Error; err != nil {
		return nil, "", fmt.Errorf("erase invite used_by: %w", err)
	}

	// erased 墓名墓碑先落（批272追加一）：改名后旧名查无此人，墓碑让 ResolveRole
	// 精确收敛 anonymous（而非 fail-open）——旧 token 即刻失效闭环。
	if err := AppendErasedUser(ctx, db, username); err != nil {
		return nil, "", fmt.Errorf("erased tombstone: %w", err)
	}
	// user 行匿名化保留（审计/台账 actor 字符串可追溯但不指向真人；不可登录）。
	anonymized := fmt.Sprintf("erased-%d", u.ID)
	if err := db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).Updates(map[string]any{
		"username":    anonymized,
		"pwd_hash":    "!", // 不可登录哨兵（bcrypt 永不匹配）
		"oidc_sub":    nil,
		"disabled_at": time.Now(),
	}).Error; err != nil {
		return nil, "", fmt.Errorf("anonymize user: %w", err)
	}
	rep["bq_user_anonymized"] = 1
	return rep, anonymized, nil
}

// AttachmentPathsByCreator 待删附件的磁盘相对路径（服务侧 best-effort 删文件；
// 行删除在 EraseUserData 内，本函数须在其**前**调用）。
func AttachmentPathsByCreator(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	var paths []string
	err := db.WithContext(ctx).Model(&model.Attachment{}).
		Where("creator = ?", username).Pluck("path", &paths).Error
	return paths, err
}

// ── erased 墓名墓碑（批272追加一）：ResolveRole 的「查无此人」需精确区分
// 「被删除改名（erased 匿名化）」与「从未有行（CLI -mint 签发的运维 token）」——
// 前者旧 token 即刻收敛 anonymous（删除权闭环），后者按 claim fail-open（运维面
// 不被误杀）。墓碑=bq_setting 单键 JSON 名册，ErasedUserData 落名，ResolveRole 查。

// ErasedUsersSettingKey 墓碑名册的 bq_setting 键。
const ErasedUsersSettingKey = "auth.erased_users"

// AppendErasedUser 落墓碑名（EraseUserData 在改名前行调用；幂等追加）。
func AppendErasedUser(ctx context.Context, db *gorm.DB, username string) error {
	names, err := ErasedUsers(ctx, db)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n == username {
			return nil
		}
	}
	names = append(names, username)
	buf, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return PutSetting(ctx, db, ErasedUsersSettingKey, string(buf))
}

// ErasedUsers 墓名名册（空=无；损坏容错为空册——墓碑是增强不是依赖）。
func ErasedUsers(ctx context.Context, db *gorm.DB) ([]string, error) {
	raw, err := GetSetting(ctx, db, ErasedUsersSettingKey)
	if err != nil || raw == "" {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return nil, nil
	}
	return names, nil
}
