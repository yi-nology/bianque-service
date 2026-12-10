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
//
// ⭐ 遍历骨架 = github.com/yi-nology/gopkg/privacy（gopkg#16 下沉自本文件，批次五
// 百七十三收编）：归属键注册表 + 导出字段剔除 + 分块删除原语 + 墓碑次序（先删表、
// 再落墓碑、最后匿名化）全在上游。本仓提供**注册表本身**（哪张表按哪个列归属、
// 导什么/删什么/怎么匿名化——纯产品语义）与三个既有导出面。
package repo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
	"github.com/yi-nology/gopkg/privacy"
)

// SessionIDsByCreator 用户名下全部会话 ID（导出/删除的级联锚）。
func SessionIDsByCreator(ctx context.Context, db *gorm.DB, username string) ([]string, error) {
	var ids []string
	err := db.WithContext(ctx).Model(&model.Session{}).
		Where("creator = ?", username).Pluck("session_id", &ids).Error
	return ids, err
}

// ExportUserData 用户数据主体导出（subject access）：按注册表收集全部个人数据面，
// 返回可直接 JSON 序列化的分组集合（元键口径与历史一致：exported_at + username）。
func ExportUserData(ctx context.Context, db *gorm.DB, username string) (map[string]any, error) {
	exp, err := privacy.NewSubjectExporter(privacy.ExporterConfig{Registry: userDataRegistry(db)})
	if err != nil {
		return nil, err
	}
	bundle, err := exp.Export(ctx, username)
	if err != nil {
		return nil, err
	}
	// 元键兼容：上游用 subject，本仓对外契约（导出 JSON 既有字段/前端与测试）是
	// username——这里只改名不复制，避免同一事实两个键。
	bundle["username"] = bundle[privacy.KeySubject]
	delete(bundle, privacy.KeySubject)
	return bundle, nil
}

// EraseReport 删除回执（表名→行数；审计与响应共用）。
type EraseReport map[string]int64

// EraseUserData 用户数据删除（right to erasure）：会话族级联硬删+按人键面清除+
// user 行匿名化保留（erased-<id>；审计 actor 追溯不指向真人）。事件删除按会话 ID
// 分块（上游 ChunkDelete：防长事务锁表）。豁免面见文件头注释。
// 返回删除回执与匿名化后的用户名。
func EraseUserData(ctx context.Context, db *gorm.DB, username string) (EraseReport, string, error) {
	// 存在性前置：不存在账号不得「先删掉零行、最后匿名化报错」留下半截动作。
	var u model.User
	if err := db.WithContext(ctx).Where("username = ?", username).First(&u).Error; err != nil {
		return nil, "", err
	}
	eraser, err := privacy.NewSubjectEraser(privacy.EraserConfig{
		Registry:   userDataRegistry(db),
		Tombstones: settingTombstoneStore{db: db},
	})
	if err != nil {
		return nil, "", err
	}
	rep, alias, err := eraser.Erase(ctx, username)
	if err != nil {
		return nil, "", err
	}
	// 邀请码 used_by 指向被删者：清指针留码行（码本身是管理资产）——非删行动作，
	// 不进回执（与历史口径一致）。
	if err := db.WithContext(ctx).Model(&model.InviteCode{}).
		Where("used_by = ?", username).Update("used_by", "").Error; err != nil {
		return nil, "", ekiterrors.Wrap(err, "erase invite used_by")
	}
	return EraseReport(rep), alias, nil
}

// settingTombstoneStore 墓碑名册的宿主持久化（bq_setting 单键 JSON——上游
// privacy.TombstoneStore 的 Load/Save 形态）。
type settingTombstoneStore struct{ db *gorm.DB }

func (s settingTombstoneStore) Load(ctx context.Context) ([]string, error) {
	return ErasedUsers(ctx, s.db)
}

func (s settingTombstoneStore) Save(ctx context.Context, names []string) error {
	buf, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return PutSetting(ctx, s.db, ErasedUsersSettingKey, string(buf))
}

// userDataRegistry 归属键注册表（本仓的产品语义单源）：每行=「哪张表、按哪个列
// 归属、导出取什么 / 删除删什么 / 匿名化做什么」。
//
// 命名口径：**导出键沿用历史**（sessions/events/feedback…人读友好），删除回执键
// 用**物理表名**（bq_*，审计对账口径）——同一张表因此可能出现两次（不同策略位），
// 这是刻意保留的对外契约，不是重复登记。
//
// 删除次序 = 登记次序：会话子表 → 会话行 → 按人键面（外键式级联靠这个顺序兜住）。
func userDataRegistry(db *gorm.DB) *privacy.Registry {
	reg := privacy.NewRegistry()
	must := func(t privacy.Table) { reg.MustRegister(t) }

	// ── 导出面（Export）──
	must(privacy.Table{
		Name: "user", OwnerColumn: "username", Policy: privacy.Export | privacy.Anonymize,
		Collect: func(ctx context.Context, username string) (any, error) {
			var u model.User
			if err := db.WithContext(ctx).Where("username = ?", username).First(&u).Error; err != nil {
				return nil, err
			}
			return map[string]any{
				"username": u.Username, "role": u.Role,
				"oidc_linked": u.OidcSub != nil, "disabled_at": u.DisabledAt,
				"last_login_at": u.LastLoginAt, "created_at": u.CreatedAt,
			}, nil
		},
		Anonymize: func(ctx context.Context, username string) (string, error) {
			var u model.User
			if err := db.WithContext(ctx).Where("username = ?", username).First(&u).Error; err != nil {
				return "", err
			}
			alias := fmt.Sprintf("erased-%d", u.ID)
			// 不可登录哨兵（bcrypt 永不匹配）+ 断开 OIDC 绑定 + 停用；审计 actor
			// 字符串仍可追溯（指向别名而非真人）。
			err := db.WithContext(ctx).Model(&model.User{}).Where("id = ?", u.ID).Updates(map[string]any{
				"username":    alias,
				"pwd_hash":    "!",
				"oidc_sub":    nil,
				"disabled_at": time.Now(),
			}).Error
			return alias, err
		},
	})
	must(privacy.Table{
		Name: "session_ids", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			return SessionIDsByCreator(ctx, db, username)
		},
	})
	must(privacy.Table{
		Name: "sessions", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var sessions []model.Session
			err := db.WithContext(ctx).Where("creator = ?", username).Find(&sessions).Error
			return sessions, err
		},
	})
	must(privacy.Table{
		Name: "events", OwnerColumn: "session_id", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return []model.Event{}, err
			}
			var events []model.Event
			err = db.WithContext(ctx).Where("session_id IN ?", ids).Order("id ASC").Find(&events).Error
			return events, err
		},
	})
	must(privacy.Table{
		Name: "feedback", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.Feedback
			err := db.WithContext(ctx).Where("creator = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "im_bindings", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.ImBinding
			err := db.WithContext(ctx).Where("creator = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "attachments", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.Attachment
			err := db.WithContext(ctx).Where("creator = ?", username).Find(&rows).Error
			return rows, err // Path 列 json:"-" 不外露（磁盘路径非主体数据）
		},
	})
	must(privacy.Table{
		Name: "access_log_recent", OwnerColumn: "identity", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.AccessLog
			err := db.WithContext(ctx).Where("identity = ?", username).
				Order("id DESC").Limit(5000).Find(&rows).Error
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "quota_usage", OwnerColumn: "identity", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.QuotaUsage
			err := db.WithContext(ctx).Where("identity = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "team_memberships", OwnerColumn: "username", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.TeamMember
			err := db.WithContext(ctx).Where("username = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	// 个人可用面配置（批 680）：用户数据，导出可见、删除必清（同名账号重建不得继承）。
	must(privacy.Table{
		Name: "user_asset_toggles", OwnerColumn: "username", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.UserAssetToggle
			err := db.WithContext(ctx).Where("username = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	// 助手个人偏好（0.20）：用户数据，导出可见、删除必清（同名账号重建不得继承规则/档位）。
	must(privacy.Table{
		Name: "user_prefs", OwnerColumn: "username", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.UserPref
			err := db.WithContext(ctx).Where("username = ?", username).Find(&rows).Error
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "credentials_user_scope", OwnerColumn: "creator", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			var rows []model.Credential
			err := db.WithContext(ctx).Where("creator = ? AND scope = ?", username, "user").Find(&rows).Error
			for i := range rows {
				rows[i].PayloadEnc = "" // 密文载荷不导出（列本身 json:"-"，双保险清空）
			}
			return rows, err
		},
	})
	must(privacy.Table{
		Name: "memory_atoms_derived", OwnerColumn: "source_session_id", Policy: privacy.Export,
		Collect: func(ctx context.Context, username string) (any, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return []model.MemoryAtom{}, err
			}
			var rows []model.MemoryAtom
			err = db.WithContext(ctx).Where("source_session_id IN ?", ids).Find(&rows).Error
			return rows, err
		},
	})

	// ── 删除面（Erase；次序=登记次序）──
	// 事件按会话 ID 分块删（ChunkDelete：单批 400，防长事务）。
	must(privacy.Table{
		Name: "bq_event", OwnerColumn: "session_id", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, batch int) (int64, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return 0, err
			}
			return privacy.ChunkDelete(ctx, ids, batch, func(ctx context.Context, part []string) (int64, error) {
				res := db.WithContext(ctx).Where("session_id IN ?", part).Delete(&model.Event{})
				return res.RowsAffected, res.Error
			})
		},
	})
	for _, t := range []struct {
		name  string
		model any
		col   string
	}{
		{"bq_case_step", &model.CaseStep{}, "session_id"},
		{"bq_session_input", &model.SessionInput{}, "session_id"},
		{"bq_session_target", &model.SessionTarget{}, "session_id"},
		{"bq_session_compact", &model.SessionCompact{}, "session_id"},
		{"bq_session_todo", &model.SessionTodo{}, "session_id"},
		{"bq_session_grant", &model.SessionGrant{}, "session_id"},
		{"bq_session_share", &model.SessionShare{}, "session_id"},
		{"bq_chain_node_result", &model.ChainNodeResult{}, "session_id"},
		{"bq_chain_artifact_decl", &model.ChainArtifactDecl{}, "session_id"},
		{"bq_memory_atom", &model.MemoryAtom{}, "source_session_id"}, // 会话衍生记忆
	} {
		mdl, col := t.model, t.col
		must(privacy.Table{
			Name: t.name, OwnerColumn: col, Policy: privacy.Erase,
			Erase: func(ctx context.Context, username string, _ int) (int64, error) {
				ids, err := SessionIDsByCreator(ctx, db, username)
				if err != nil || len(ids) == 0 {
					return 0, err
				}
				res := db.WithContext(ctx).Where(col+" IN ?", ids).Delete(mdl)
				return res.RowsAffected, res.Error
			},
		})
	}
	// 副作用闸（批694）：工具**结果载荷**可能含主体数据（模型可读的任意工具输出）。
	// 动作行的 key = 调用 ID ⇒ 经 bq_invocation 的 base_session_id 圈定——本表必须
	// **先于** bq_invocation 登记（后者一删，调用 ID 就取不到了）。资源行无载荷，
	// 只有「会话#环节/工具」串，按前缀清（会话 ID 是生成格式，不含 LIKE 元字符）。
	// 知识审核流候选（M5-D）：内容由用户/专家提交，按提交人清除。
	must(privacy.Table{
		Name: "bq_knowledge_review", OwnerColumn: "submitted_by", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			res := db.WithContext(ctx).Where("submitted_by = ?", username).Delete(&model.KnowledgeReview{})
			return res.RowsAffected, res.Error
		},
	})
	must(privacy.Table{
		Name: "bq_effect_action", OwnerColumn: "key", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return 0, err
			}
			var callIDs []string
			if err := db.WithContext(ctx).Model(&model.Invocation{}).
				Where("base_session_id IN ?", ids).Pluck("call_id", &callIDs).Error; err != nil {
				return 0, err
			}
			if len(callIDs) == 0 {
				return 0, nil
			}
			res := db.WithContext(ctx).Where("key IN ?", callIDs).Delete(&model.EffectAction{})
			return res.RowsAffected, res.Error
		},
	})
	must(privacy.Table{
		Name: "bq_effect_resource", OwnerColumn: "resource", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return 0, err
			}
			var n int64
			for _, id := range ids {
				res := db.WithContext(ctx).
					Where("resource = ? OR resource LIKE ?", id, id+"#step:%").
					Delete(&model.EffectResource{})
				if res.Error != nil {
					return n, res.Error
				}
				n += res.RowsAffected
			}
			return n, nil
		},
	})
	// 工具调用账本（批691）：作用域是「会话#环节」（session_id 列不是裸会话 ID，
	// 直接按它 IN 删不掉），删除面按**基会话列**等值删——该列由同一作用域剥壳
	// 落库（model.InvocationBaseSession），不是另起一份真相。
	//
	// 导出面不单列：工具调用及其结果已经以事件形态进 bq_event（events 分组已导出），
	// 账本是同一批数据的执行轴投影——重复导出只会让「导出包里有两份」。
	must(privacy.Table{
		Name: "bq_invocation", OwnerColumn: "base_session_id", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			ids, err := SessionIDsByCreator(ctx, db, username)
			if err != nil || len(ids) == 0 {
				return 0, err
			}
			res := db.WithContext(ctx).Where("base_session_id IN ?", ids).Delete(&model.Invocation{})
			return res.RowsAffected, res.Error
		},
	})
	must(privacy.Table{
		Name: "bq_session", OwnerColumn: "creator", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			res := db.WithContext(ctx).Where("creator = ?", username).Delete(&model.Session{})
			return res.RowsAffected, res.Error
		},
	})
	for _, t := range []struct {
		name  string
		col   string
		where string
		model any
	}{
		{"bq_feedback", "creator", "creator = ?", &model.Feedback{}},
		{"bq_im_binding", "creator", "creator = ?", &model.ImBinding{}},
		{"bq_attachment", "creator", "creator = ?", &model.Attachment{}},
		{"bq_access_log", "identity", "identity = ?", &model.AccessLog{}},
		{"bq_quota_usage", "identity", "identity = ?", &model.QuotaUsage{}},
		{"bq_team_member", "username", "username = ?", &model.TeamMember{}},
		{"bq_invite_code", "created_by", "created_by = ?", &model.InviteCode{}},
		// 个人可用面配置（批 680）：按 username 直删（两层同表；delete 不区分 layer）。
		{"bq_user_asset_toggle", "username", "username = ?", &model.UserAssetToggle{}},
		// 助手个人偏好（0.20）：按 username 直删。
		{"bq_user_pref", "username", "username = ?", &model.UserPref{}},
	} {
		where, mdl := t.where, t.model
		must(privacy.Table{
			Name: t.name, OwnerColumn: t.col, Policy: privacy.Erase,
			Erase: func(ctx context.Context, username string, _ int) (int64, error) {
				res := db.WithContext(ctx).Where(where, username).Delete(mdl)
				return res.RowsAffected, res.Error
			},
		})
	}
	must(privacy.Table{
		Name: "bq_credential", OwnerColumn: "creator", Policy: privacy.Erase,
		Erase: func(ctx context.Context, username string, _ int) (int64, error) {
			// user 档凭证（team/global 共享资产不随人走）。
			res := db.WithContext(ctx).Where("creator = ? AND scope = ?", username, "user").Delete(&model.Credential{})
			return res.RowsAffected, res.Error
		},
	})
	return reg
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
//
// 追加实现单源 = gopkg/privacy.AppendTombstone（批次五百七十三收编）：幂等判重与
// 读改写次序归上游，本仓只提供 setting 持久化（见 settingTombstoneStore）。

// ErasedUsersSettingKey 墓碑名册的 bq_setting 键。
const ErasedUsersSettingKey = "auth.erased_users"

// AppendErasedUser 落墓碑名（EraseUserData 在改名前行调用；幂等追加）。
func AppendErasedUser(ctx context.Context, db *gorm.DB, username string) error {
	return privacy.AppendTombstone(ctx, settingTombstoneStore{db: db}, username)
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
