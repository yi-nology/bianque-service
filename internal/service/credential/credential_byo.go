package credential

// 用户自带 LLM 端点凭证面（批次二百五十七，spec 2026-10-09-dialog-zcode-alignment §6
// 「端点/凭证归属」挂账清偿）：llm_api 类型凭证=一组自带 OpenAI 兼容端点（base_url/
// api_key/model），会话 model_profile 存 "cred:<实例名>" 引用之，执行期由 runner 经
// 组合根注入的解析缝（本文件 ResolveLLMCredential）现场装链（llm.BYOCache 键含更新
// 位点+字段摘要——轮换密钥重装）。
// 依赖方向：本面出 llm.RoleSpec（service→llm 既有方向，settings_llm 同例）；到
// runner.BYOSpec 的转换在组合根闭包（engine 不 import credentials 红线不破）。
// 三道闸：①存在/启用/类型（读面）；②使用作用域（CredentialUsageAllowed 单源，
// 会话归属经 repo 现查——同 http_query credUsageGate 语义）；③出站守卫复核
// （平台代发 LLM 请求的目标，写面已校验、执行期再拦一道=双保险同 alert 回调纪律）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"git.enjoye.top/enjoydream/bianque/internal/llm"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/identity"
	ekiterrors "github.com/oekit/pkg/errors"
	"github.com/yi-nology/agent-harness/netguard"
)

const llmAPIType = "llm_api"

// LLMCredTarget 解析产物：链装配档位 + 缓存键 + 展示模型名。
type LLMCredTarget struct {
	Name  string // 凭证实例名
	Model string // 端点下模型名（/models 清单展示）
	Key   string // BYOCache 键（实例名@更新位点@生效字段摘要）
	Spec  llm.RoleSpec
}

// llmCredFields 凭证字段→RoleSpec（base_url/api_key/model 必填，缺任一不可用）。
// context_window 可选（批三百零二，压力计按模型分档）：上下文窗口元数据——空/非正
// 整数=0 未设，压力计回落 conf 平台值（凭证路由此前窗口无来源）。
func llmCredFields(fields map[string]string) (llm.RoleSpec, error) {
	base := strings.TrimSpace(fields["base_url"])
	key := strings.TrimSpace(fields["api_key"])
	modelName := strings.TrimSpace(fields["model"])
	if base == "" || key == "" || modelName == "" {
		return llm.RoleSpec{}, ekiterrors.NewBadRequestError("llm_api 凭证字段不齐（base_url/api_key/model 必填）")
	}
	window := 0
	if v := strings.TrimSpace(fields["context_window"]); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			window = n
		}
	}
	return llm.RoleSpec{BaseURL: base, APIKey: key, Model: modelName, ContextTokens: window, Timeout: 0}, nil
}

func llmCredCacheKey(row *model.Credential, spec llm.RoleSpec) string {
	sum := sha256.Sum256([]byte(spec.BaseURL + "\n" + spec.Model))
	return fmt.Sprintf("%s@%d@%s", row.Name, row.UpdatedAt.UnixNano(), hex.EncodeToString(sum[:8]))
}

// ResolveLLMCredential 执行期解析（组合根闭包→runner BYOResolver）：存在/启用/类型
// →会话作用域闸→解密校验字段→出站守卫→缓存键。任一不过返回 error——调用侧保持
// 平台缺省链并留痕（悬空不炸轮次，252 同哲学）。
func (s *CredentialSvc) ResolveLLMCredential(ctx context.Context, credName, sessionID string) (LLMCredTarget, error) {
	row, err := s.store.Get(ctx, credName)
	if err != nil {
		return LLMCredTarget{}, fmt.Errorf("自带端点凭证 %q 不存在", credName)
	}
	if !row.Enabled || row.Type != llmAPIType {
		return LLMCredTarget{}, fmt.Errorf("凭证实例 %q 非启用的 llm_api 类型", credName)
	}
	if row.Scope != "" && row.Scope != model.CredentialScopeGlobal {
		if sessionID == "" {
			return LLMCredTarget{}, fmt.Errorf("凭证 %q 为 %s 作用域，仅限会话上下文使用", credName, row.Scope)
		}
		sess, serr := repo.GetSession(ctx, s.db, sessionID)
		if serr != nil {
			return LLMCredTarget{}, fmt.Errorf("凭证 %q 作用域校验失败（会话不可读）", credName)
		}
		if !CredentialUsageAllowed(row.Scope, row.TeamID, row.Creator, sess.TeamID, sess.Creator) {
			return LLMCredTarget{}, fmt.Errorf("凭证 %q 为 %s 作用域，本会话无权使用", credName, row.Scope)
		}
	}
	fields, derr := s.store.DecryptFields(ctx, row)
	if derr != nil {
		return LLMCredTarget{}, fmt.Errorf("凭证 %q 解密失败", credName)
	}
	spec, ferr := llmCredFields(fields)
	if ferr != nil {
		return LLMCredTarget{}, ferr
	}
	if gerr := netguard.CheckURLWith(spec.BaseURL, netguard.Allow{Private: true, Loopback: true}); gerr != nil {
		return LLMCredTarget{}, fmt.Errorf("自带端点 %s 出站守卫拒绝: %w", credName, gerr)
	}
	return LLMCredTarget{Name: row.Name, Model: spec.Model, Key: llmCredCacheKey(row, spec), Spec: spec}, nil
}

// LLMCredentialVisibleTo 写面校验（SetModel 的 credProbe）：存在/启用/类型 +
// 凭证作用域可见（CredentialVisibleTo 单源——admin 全见/本队/本人，匿名仅 global）。
func (s *CredentialSvc) LLMCredentialVisibleTo(ctx context.Context, credName string, v identity.Viewer) bool {
	row, err := s.store.Get(ctx, credName)
	if err != nil || !row.Enabled || row.Type != llmAPIType {
		return false
	}
	if v.Admin() { // admin 全见（与 CredentialSvc.List/测试面同口径）
		return true
	}
	mine := map[string]bool{}
	if v.LoggedIn() && s.teams != nil {
		for _, slug := range s.teams.SlugsOf(ctx, v.Identity) {
			mine[slug] = true
		}
	}
	return CredentialVisibleTo(row, v, mine)
}

// LLMCredentialExists 运行期探针（scheduler ModelProbe 的 cred 分支）：存在+启用+
// 类型即 known——使用作用域在执行期 resolver 逐轮校（写面 viewer 收口+执行闸双段，
// 探针无 viewer 上下文不复制判据）。
func (s *CredentialSvc) LLMCredentialExists(ctx context.Context, credName string) bool {
	row, err := s.store.Get(ctx, credName)
	return err == nil && row.Enabled && row.Type == llmAPIType
}

// LLMCredentialOption 用户面清单条目（凭证形态：名带 cred: 前缀与平台档案区隔）。
type LLMCredentialOption struct {
	Name  string // "cred:<实例名>"（会话 model_profile 存的就是它）
	Model string
}

// LLMCredentialOptions /models 合并源：启用的 llm_api 凭证按 viewer 可见性过滤
// （global+本人 user+本队 team——CredentialVisibleTo 单源）。字段摘要走 Masked
// （明文零外露）：model 字段非 secret 明文在掩码视图里。
func (s *CredentialSvc) LLMCredentialOptions(ctx context.Context, v identity.Viewer) []LLMCredentialOption {
	rows, err := s.store.List(ctx)
	if err != nil {
		return nil
	}
	mine := map[string]bool{}
	if v.LoggedIn() && !v.Admin() && s.teams != nil {
		for _, slug := range s.teams.SlugsOf(ctx, v.Identity) {
			mine[slug] = true
		}
	}
	out := make([]LLMCredentialOption, 0, len(rows))
	for i := range rows {
		r := rows[i]
		if r.Type != llmAPIType || !r.Enabled {
			continue
		}
		if !v.Admin() && !CredentialVisibleTo(&r, v, mine) {
			continue
		}
		m := s.store.MaskOf(&r)
		out = append(out, LLMCredentialOption{Name: llm.CredProfilePrefix + r.Name, Model: m["model"]})
	}
	// 稳定顺序（store.List 无契约序；/models 面 UI 列表要稳）
	sortCredentialOptions(out)
	return out
}

func sortCredentialOptions(o []LLMCredentialOption) {
	for i := 1; i < len(o); i++ {
		for j := i; j > 0 && o[j].Name < o[j-1].Name; j-- {
			o[j], o[j-1] = o[j-1], o[j]
		}
	}
}
