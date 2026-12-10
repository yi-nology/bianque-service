package credentials

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"git.enjoye.top/enjoydream/bianque/internal/dialect"
	model "git.enjoye.top/enjoydream/bianque/internal/model"
	"gorm.io/gorm"

	"github.com/oagentkit/guardx/logredact"
	"github.com/oekit/pkg/secretx"
)

// 实例级错误（handler 层据此映射 404/409/400；spec §10 错误语义）。
var (
	ErrNotFound  = errors.New("凭证不存在")
	ErrDuplicate = errors.New("同名凭证已存在")
	ErrInvalid   = errors.New("凭证参数非法")
)

// Store 凭证实例存取：GORM 直查 + 信封加密 + 掩码视图（ApprovalSvc 直持 db 同款模式）。
type Store struct {
	db  *gorm.DB
	key *MasterKey
	reg *Registry
}

// NewStore 装配。
func NewStore(db *gorm.DB, key *MasterKey, reg *Registry) *Store {
	return &Store{db: db, key: key, reg: reg}
}

// Create 录入实例：校验 → 加密 → 掩码随算随存。secret 类字段此处必填校验按 required。
func (s *Store) Create(ctx context.Context, typ, name string, fields map[string]string, labels []string, scope, teamID, creator string) (*model.Credential, error) {
	t, ok := s.reg.Get(typ)
	if !ok {
		return nil, ekiterrors.Wrapf(ErrInvalid, "未知凭证类型 %q", typ)
	}
	if !NameRe.MatchString(name) {
		return nil, ekiterrors.Wrapf(ErrInvalid, "实例名 %q 非法（%s）", name, NameRe.String())
	}
	if err := s.checkFields(ctx, t, fields); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	if _, err := s.Get(ctx, name); err == nil {
		return nil, ErrDuplicate
	} else if err != ErrNotFound {
		return nil, err
	}
	enc, masked, err := s.sealRow(name, typ, fields)
	if err != nil {
		return nil, err
	}
	row := model.Credential{
		Name: name, Type: typ, PayloadEnc: enc, Masked: masked,
		Labels: marshalLabels(labels), Enabled: true,
		Scope: scope, TeamID: teamID, Creator: creator,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		if dialect.IsUniqueViolation(err) {
			return nil, ErrDuplicate // 预查后并发创建的兜底（sqlite/pg 双方言）
		}
		return nil, err
	}
	return &row, nil
}

// Update 部分更新：secret 类字段传空串=保留旧值（前端编辑态留空语义）；type 不可改。
func (s *Store) Update(ctx context.Context, name string, fields map[string]string, labels []string) (*model.Credential, error) {
	row, err := s.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	t, ok := s.reg.Get(row.Type)
	if !ok {
		return nil, ekiterrors.Newf("凭证 %s 的类型 %q 未注册", name, row.Type)
	}
	merged, err := s.DecryptFields(ctx, row)
	if err != nil {
		return nil, err
	}
	for k, v := range fields {
		if isSecretKind(t, k) && strings.TrimSpace(v) == "" {
			continue // 留空=保持不变
		}
		merged[k] = v
	}
	if err := s.checkFields(ctx, t, merged); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err)
	}
	enc, masked, err := s.sealRow(name, row.Type, merged)
	if err != nil {
		return nil, err
	}
	row.PayloadEnc, row.Masked, row.UpdatedAt = enc, masked, time.Now()
	if labels != nil {
		row.Labels = marshalLabels(labels)
	}
	if err := s.db.WithContext(ctx).Save(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// Delete 物理删除（append-only 不适用：密文随实例消亡）。
func (s *Store) Delete(ctx context.Context, name string) error {
	res := s.db.WithContext(ctx).Where("name = ?", name).Delete(&model.Credential{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// Get 按名取实例。
func (s *Store) Get(ctx context.Context, name string) (*model.Credential, error) {
	var row model.Credential
	err := s.db.WithContext(ctx).Where("name = ?", name).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// List 全量实例（名字升序）。
func (s *Store) List(ctx context.Context) ([]model.Credential, error) {
	var out []model.Credential
	err := s.db.WithContext(ctx).Order("name ASC").Find(&out).Error
	if err != nil {
		return out, err
	}
	// 自愈存量掩码视图（2026-10-23 安全评测）：masked 是**存列**（seal 时算好落库），
	// 故类型声明改了字段的密文性后，**存量行的 masked 仍是旧形态（明文）**——
	// 而 masked 正是凭证页/API 的直出内容 ⇒ 存量明文会一直被人读到。
	// 这里按当前类型声明重算并回写（凭证行数少、读面低频）；解密失败保留原值，
	// 不清空（免得把可用信息变成不可用）。
	for i := range out {
		s.repairMasked(ctx, &out[i])
	}
	return out, nil
}

// repairMasked 按当前类型声明重算掩码视图并回写（与存量不一致时）。
func (s *Store) repairMasked(ctx context.Context, row *model.Credential) {
	t, ok := s.reg.Get(row.Type)
	if !ok || t == nil {
		return // 类型不在册（包已卸）：无从重算，保留原值
	}
	fields, err := s.DecryptFields(ctx, row)
	if err != nil {
		return // 解密失败（密钥轮换中/类型不符）：保留原 masked
	}
	mj, err := json.Marshal(maskFields(t, fields))
	if err != nil {
		return
	}
	if string(mj) == row.Masked {
		return
	}
	row.Masked = string(mj)
	_ = s.db.WithContext(ctx).Model(&model.Credential{}).
		Where("name = ?", row.Name).Update("masked", row.Masked).Error
}

// SetEnabled 启停（页面闸门；staging-at-boot 语义下重启后生效，spec §7.2）。
func (s *Store) SetEnabled(ctx context.Context, name string, enabled bool) (*model.Credential, error) {
	row, err := s.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	row.Enabled = enabled
	row.UpdatedAt = time.Now()
	if err := s.db.WithContext(ctx).Save(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// MissingTypes 类型前提检查（pack requires_credentials，spec §16 P2）：类型未声明或
// 无 enabled 实例 → 计入缺失。全量扫描后按类型计数，避免逐类型查库。
func (s *Store) MissingTypes(ctx context.Context, types []string) []string {
	if len(types) == 0 {
		return nil
	}
	rows, err := s.List(ctx)
	if err != nil {
		return append([]string{}, types...) // 存储不可用：按全缺失保守上报
	}
	known := map[string]bool{}
	for _, t := range s.reg.List() {
		known[t.Metadata.Name] = true
	}
	enabled := map[string]int{}
	for _, r := range rows {
		if r.Enabled {
			enabled[r.Type]++
		}
	}
	var missing []string
	for _, typ := range types {
		if !known[typ] || enabled[typ] == 0 {
			missing = append(missing, typ)
		}
	}
	return missing
}

// RotateMasterKey 全量换钥（spec §16 P2）：当前 key 解密 → newKey 重封。逐行推进，
// 失败行计数跳过不中断（换钥是运维操作，部分失败要可见而非整体回滚——报告里给出计数）。
func (s *Store) RotateMasterKey(ctx context.Context, newKey *MasterKey) (rotated, failed int, err error) {
	rows, err := s.List(ctx)
	if err != nil {
		return 0, 0, err
	}
	for i := range rows {
		fields, derr := s.DecryptFields(ctx, &rows[i])
		if derr != nil {
			failed++
			continue
		}
		enc, serr := s.sealWith(newKey, rows[i].Name, rows[i].Type, fields)
		if serr != nil {
			failed++
			continue
		}
		if uerr := s.db.WithContext(ctx).Model(&model.Credential{}).Where("id = ?", rows[i].ID).
			Update("payload_enc", enc).Error; uerr != nil {
			failed++
			continue
		}
		rotated++
	}
	return rotated, failed, nil
}

// MigrateLegacyCiphertexts 把存量无版本前缀密文一次性重封为 v1 信封（批次 593）。
//
// 为什么在启动期做而不是 Open 里兼容：兼容分支会让「旧格式仍可用」永远成立，
// 也就永远不会有人去迁；启动期一次性收敛后运行期只认 v1（Open 不再有 fallback）。
// 幂等：已是 v1 的行跳过；失败行聚合报错（调用方应拒绝启动——fallback 移除后
// 迁移不了的凭证就是不可读，静默带病启动比失败更坏）。
func (s *Store) MigrateLegacyCiphertexts(ctx context.Context) (int, error) {
	rows, err := s.List(ctx)
	if err != nil {
		return 0, err
	}
	migrated := 0
	var failed []string
	for i := range rows {
		enc := rows[i].PayloadEnc
		if enc == "" || strings.HasPrefix(enc, secretx.VersionV1+":") {
			continue
		}
		pt, derr := s.key.openLegacy(rows[i].Name, rows[i].Type, enc)
		if derr != nil {
			failed = append(failed, rows[i].Name+"（解密失败: "+derr.Error()+"）")
			continue
		}
		fields := map[string]string{}
		if uerr := json.Unmarshal(pt, &fields); uerr != nil {
			failed = append(failed, rows[i].Name+"（明文结构非法: "+uerr.Error()+"）")
			continue
		}
		newEnc, serr := s.sealWith(s.key, rows[i].Name, rows[i].Type, fields)
		if serr != nil {
			failed = append(failed, rows[i].Name+"（重封失败: "+serr.Error()+"）")
			continue
		}
		if uerr := s.db.WithContext(ctx).Model(&model.Credential{}).Where("id = ?", rows[i].ID).
			Update("payload_enc", newEnc).Error; uerr != nil {
			failed = append(failed, rows[i].Name+"（写库失败: "+uerr.Error()+"）")
			continue
		}
		rows[i].PayloadEnc = newEnc
		s.repairMasked(ctx, &rows[i]) // 旧掩码视图按新密文重算（批次 2026-10-23 自愈同款）
		migrated++
	}
	if len(failed) > 0 {
		return migrated, ekiterrors.Newf("旧密文迁移失败 %d 条：%s", len(failed), strings.Join(failed, "；"))
	}
	return migrated, nil
}

// MigrateLegacySettings 重封 bq_setting 前缀化密封行的旧密文（批600：593 迁移器的
// 覆盖缺口——MigrateLegacyCiphertexts 只扫 bq_credential，而 llm.profile_key.* 档案
// API Key 行同用主密钥密封；运行期 Open 删 fallback 后，无前缀密文在「模型链装配」
// fail-closed（215 发版实弹崩点）。语义与 MigrateLegacyCiphertexts 同判据：
// 无前缀 → openLegacy（补 v1: 前缀解）→ v1 重封 → 写回；失败行聚合报错
// （调用方拒绝启动）；幂等：已是 v1 的行跳过。name/typ 与密封时同口径（llm/api_key）。
func (s *Store) MigrateLegacySettings(ctx context.Context) (int, error) {
	var rows []struct {
		Key   string
		Value string
	}
	if err := s.db.WithContext(ctx).Table("bq_setting").
		Where("key LIKE ?", "llm.profile_key.%").Find(&rows).Error; err != nil {
		return 0, err
	}
	migrated := 0
	var failed []string
	for _, r := range rows {
		if r.Value == "" || strings.HasPrefix(r.Value, secretx.VersionV1+":") {
			continue
		}
		pt, derr := s.key.openLegacy("llm", "api_key", r.Value)
		if derr != nil {
			failed = append(failed, r.Key+"（解密失败: "+derr.Error()+"）")
			continue
		}
		sealed, serr := s.key.Seal("llm", "api_key", pt)
		if serr != nil {
			failed = append(failed, r.Key+"（重封失败: "+serr.Error()+"）")
			continue
		}
		if uerr := s.db.WithContext(ctx).Table("bq_setting").
			Where("key = ?", r.Key).Update("value", sealed).Error; uerr != nil {
			failed = append(failed, r.Key+"（写库失败: "+uerr.Error()+"）")
			continue
		}
		migrated++
	}
	if len(failed) > 0 {
		return migrated, ekiterrors.Newf("设定行旧密文迁移失败 %d 条：%s", len(failed), strings.Join(failed, "；"))
	}
	return migrated, nil
}

// sealWith 指定密钥重封（掩码视图与密钥无关，不动）。
func (s *Store) sealWith(key *MasterKey, name, typ string, fields map[string]string) (string, error) {
	pt, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	return key.Seal(name, typ, pt)
}

// UpdateTestResult 落最近一次测试结论（svc.Test 专用；不触发审计——事件由 svc 发）。
func (s *Store) UpdateTestResult(ctx context.Context, name string, at *time.Time, ok *bool, reason string) (*model.Credential, error) {
	row, err := s.Get(ctx, name)
	if err != nil {
		return nil, err
	}
	// reason 是**被测目标的错误原文**（远端常见形态 "invalid token: ghp_XXXX" /
	// "authentication failed for key sk-proj-…"）⇒ 落库前过一遍值模式脱敏
	// （2026-10-23 安全评测 P1：last_test_reason 长期留存且经 API 回显，
	// 此前**零脱敏**——值模式只覆盖常见前缀，漏掉的形态就是明文）。
	row.LastTestAt, row.LastTestOK, row.LastTestReason = at, ok, logredact.Redact(reason)
	row.UpdatedAt = time.Now()
	if err := s.db.WithContext(ctx).Save(row).Error; err != nil {
		return nil, err
	}
	return row, nil
}

// DecryptFields 解密字段集（Stager 与 Update 合并逻辑共用；解密失败带实例名上抛）。
func (s *Store) DecryptFields(ctx context.Context, row *model.Credential) (map[string]string, error) {
	pt, err := s.key.Open(row.Name, row.Type, row.PayloadEnc)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "凭证 %s 解密失败", row.Name)
	}
	fields := map[string]string{}
	if err := json.Unmarshal(pt, &fields); err != nil {
		return nil, ekiterrors.Wrapf(err, "凭证 %s 明文结构非法", row.Name)
	}
	return fields, nil
}

// MaskOf 解析掩码视图 JSON。
func (s *Store) MaskOf(row *model.Credential) map[string]string {
	m := map[string]string{}
	_ = json.Unmarshal([]byte(row.Masked), &m)
	return m
}

// sealRow 明文 JSON → 密文 + 掩码视图。
func (s *Store) sealRow(name, typ string, fields map[string]string) (enc, masked string, err error) {
	pt, err := json.Marshal(fields)
	if err != nil {
		return "", "", err
	}
	if enc, err = s.key.Seal(name, typ, pt); err != nil {
		return "", "", err
	}
	t, _ := s.reg.Get(typ)
	mj, err := json.Marshal(maskFields(t, fields))
	if err != nil {
		return "", "", err
	}
	return enc, string(mj), nil
}

// checkFields 实例字段校验：未知字段拒绝；required 缺失拒绝；int/enum/ref 按声明核。
// ref 存在性检查透传调用方 ctx（保持取消/追踪链路）。
func (s *Store) checkFields(ctx context.Context, t *CredentialType, fields map[string]string) error {
	declared := map[string]FieldDef{}
	for _, f := range t.Spec.Fields {
		declared[f.Name] = f
	}
	for k := range fields {
		if _, ok := declared[k]; !ok {
			return ekiterrors.Newf("字段 %q 不在类型 %s 声明中", k, t.Metadata.Name)
		}
	}
	for _, f := range t.Spec.Fields {
		v := strings.TrimSpace(fields[f.Name])
		if f.Required && v == "" {
			return ekiterrors.Newf("字段 %s 必填", f.Name)
		}
		if v == "" {
			continue
		}
		switch f.Kind {
		case "int":
			if _, err := strconv.Atoi(v); err != nil {
				return ekiterrors.Newf("字段 %s 须为整数", f.Name)
			}
		case "enum":
			ok := slices.Contains(f.Options, v)
			if !ok {
				return ekiterrors.Newf("字段 %s 取值 %q 不在枚举内", f.Name, v)
			}
		case "credential_ref":
			if _, err := s.Get(ctx, v); err != nil {
				return ekiterrors.Newf("字段 %s 引用的实例 %q 不存在", f.Name, v)
			}
		}
	}
	return nil
}

// sensitiveNameTokens 敏感字段名词元（掩码兜底用）。
//
// 为什么需要兜底：掩码规则按**类型声明的 kind** 判定，而声明是人写的——wecom 的
// 回调 token 曾被声明成 kind: string ⇒ 它的**明文**进了 masked 列（存列）并经
// GET /api/v1/credentials 回显给**任意登录用户**（global 档对全体可见）。
// 声明改对只能修住**新**行；存量行与**下一个**再声明错的类型仍会漏。
// ⇒ 字段名命中敏感词元 ⇒ 即使 kind 写成非密文也照样打码。
//
// 词元选取避开了已知非密文字段（auth_type / header_name / username / app_id /
// corp_id / client_id / bucket / url …）——它们在凭证页要给人看。
var sensitiveNameTokens = []string{
	"token", "secret", "password", "passwd", "passphrase",
	"apikey", "api_key", "access_key", "private_key", "signing_key", "aes_key",
}

// sensitiveFieldName 字段名是否命中敏感词元（大小写不敏感的子串）。
func sensitiveFieldName(name string) bool {
	l := strings.ToLower(name)
	for _, t := range sensitiveNameTokens {
		if strings.Contains(l, t) {
			return true
		}
	}
	return false
}

// maskFields 掩码视图（spec §6.4）：fingerprint 模式取 SHA256 前 12 位，其余 ******；
// 空值字段不出现。
func maskFields(t *CredentialType, fields map[string]string) map[string]string {
	out := map[string]string{}
	for _, f := range t.Spec.Fields {
		v := fields[f.Name]
		if v == "" {
			continue
		}
		// 仅密文 kind 走掩码（spec §6.4 掩码表只覆盖 password/私钥类）；
		// address/port/username 等非密文字段明文展示——否则用户在凭证页看不到自己存的目标。
		// ⚠️ 但**字段名命中敏感词元**时一律走掩码：kind 是人写的，写错就是明文泄漏
		// （2026-10-23 安全评测 P0：wecom.token 曾声明成 string）。
		if f.Kind != "secret" && f.Kind != "secret_multiline" && !sensitiveFieldName(f.Name) {
			out[f.Name] = v
			continue
		}
		if f.Mask == "fingerprint" {
			out[f.Name] = Fingerprint([]byte(v))
			continue
		}
		out[f.Name] = "******"
	}
	return out
}

func isSecretKind(t *CredentialType, field string) bool {
	for _, f := range t.Spec.Fields {
		if f.Name == field {
			return f.Kind == "secret" || f.Kind == "secret_multiline"
		}
	}
	return false
}

func marshalLabels(labels []string) string {
	if len(labels) == 0 {
		return "[]"
	}
	b, err := json.Marshal(labels)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// SetScope 调整实例作用域（批次九十四 G2b；作用域三档迁移，不触密文）。调用方已完成
// scope 词表与 team 存在性校验。
func (s *Store) SetScope(ctx context.Context, name, scope, teamID, creator string) error {
	return s.db.WithContext(ctx).Model(&model.Credential{}).Where("name = ?", name).
		Updates(map[string]any{"scope": scope, "team_id": teamID, "creator": creator}).Error
}
