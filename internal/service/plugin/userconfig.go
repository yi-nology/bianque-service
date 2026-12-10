// 包级用户配置读写面（批598E，spec 2026-11-18-plugin-market-phase2-design §6）：
//
//	GetUserConfig/SetUserConfig  实际值的读/写（落盘 userConfigDir/<pack>/config.yaml）；
//	MaskedValues                 视图回显面（sensitive 值打码——真实值永不回显）；
//	UserConfigOf                 管理页/端点整页数据（schema × 打码值 × 完整性）；
//	ParseUserConfigValues        wire 字符串化值 → typed（handler 400 可读错误的来源）。
//
// # 落盘位置为什么不进包目录
//
// 包目录（experts/<pack>/）是内容单源面：seed-sync/升级会整目录替换，写进去的用户值
// 会被覆盖。故用户值落 **data 侧**（<dataDir>/plugins/<pack>/config.yaml），目录经
// SetUserConfigDir 注入（run.go 装配；service 不 import conf——同 SetReload/SetMarketSource
// 形态纪律）。文件 0600/目录 0700：sensitive 值明文落盘，权限收紧到属主。
//
// # Set 语义定案（批598E）
//
// values 是**整份新配置**（全量替换，不是 patch）：required 键缺席=拒绝（required 键
// 不能删到缺失；显式传 null 同拒）——半份 patch 语义会让「required 不可删」变成
// 「键不在 payload 里就当没看见」的静默缺口。未知键/类型不符一律拒绝（可读错误）。
// required 的 string 键**空串视同缺失**（写了等于没写——与诊断 config_incomplete
// 同一判据，两面对齐）。sensitive 键接受任意 string（无格式约束），但仍受
// required/空串判据约束；**打码占位回填**：sensitive 值传 __redacted__ 占位=「此键
// 未改」回填现值（无现值按缺失裁决）——整份替换语义下前端从打码回显原样传回，
// 占位字面量若当真值落盘会把真实值静默覆盖掉。
//
// 审计：plugin.config_set，detail 只记**键名集**（fields）——sensitive 值（以及所有
// 值）不进审计链（永久留存面，值不可撤回）。字段名刻意避开 "key" 字样（logredact
// 对键名含 "key" 的字段整值打码——见 SetUserConfig 内注释）。
package plugin

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/agents"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
	"git.enjoye.top/enjoydream/bianque/internal/service/audit"
)

// UserConfigRedacted sensitive 值的回显打码形态（真实值不回显；视图/端点统一此字面量）。
// ⚠️ 该字面量在 Set 面是**保留字**（fillRedactedPlaceholders：占位=「此键未改」回填
// 现值）——用它当 sensitive 项的真实值是配置错误（真实值会被当占位丢弃）。
const UserConfigRedacted = "__redacted__"

// ErrPluginNotFound 包未登记（bq_plugin 无行）/快照无此包——GET/SET 未知包的可判错误
// （handler 404 面）。
var ErrPluginNotFound = errors.New("插件未登记")

// errUserConfigNotAssembled 配置目录未注入（run.go 装配点缺席——单测直构/未装配部署）。
// 判据不可得 ⇒ 读写面明确报错，不静默假装「未配置」。
var errUserConfigNotAssembled = errors.New("包用户配置目录未装配（SetUserConfigDir 缺席）")

// PackUserConfigOption 包级用户配置项声明（facade 别名：biz/handler 映射 schema 面
// 用；类型单源在 internal/agents）。
type PackUserConfigOption = agents.PackUserConfigOption

// PluginUserConfigData 单包用户配置整页数据（管理页/GET 端点消费）。
type PluginUserConfigData struct {
	// Schema 包声明面（pack.yaml user_config；快照透出）。
	Schema []agents.PackUserConfigOption
	// Values 当前实际值（**sensitive 已打码**——真实值不回显）。
	Values map[string]any
	// Incomplete required 键缺失判定（诊断 config_incomplete 同一判据，单源）。
	Incomplete bool
	// MissingRequired 缺失的 required 键名（Incomplete=true 时非空；诊断 detail/端点面）。
	MissingRequired []string
}

// SetUserConfigDir 注入用户配置落盘根目录（run.go 装配：<dataDir>/plugins）。
func (s *PluginSvc) SetUserConfigDir(dir string) { s.userConfigDir = strings.TrimSpace(dir) }

// userConfigPath 单包配置文件路径（<dir>/<pack>/config.yaml）。
func (s *PluginSvc) userConfigPath(pack string) string {
	return filepath.Join(s.userConfigDir, pack, "config.yaml")
}

// GetUserConfig 读包用户配置实际值（typed）。文件缺失=空 map（未配置不是错误）；
// 解析失败=错误（半坏文件不该被静默当成空配置——那会把「配坏了」伪装成「没配」）。
func (s *PluginSvc) GetUserConfig(_ context.Context, pack string) (map[string]any, error) {
	if s.userConfigDir == "" {
		return nil, errUserConfigNotAssembled
	}
	raw, err := os.ReadFile(s.userConfigPath(pack))
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]any{}, nil
		}
		return nil, ekiterrors.Wrapf(err, "读包 %s 用户配置失败", pack)
	}
	values := map[string]any{}
	if err := yaml.Unmarshal(raw, &values); err != nil {
		return nil, ekiterrors.Wrapf(err, "包 %s 用户配置解析失败", pack)
	}
	return values, nil
}

// SetUserConfig 写包用户配置（整份替换；校验语义见文件头「Set 语义定案」）。
// 原子写（tmp+rename 同目录）；成功后审计 plugin.config_set（只记键名集）。
func (s *PluginSvc) SetUserConfig(ctx context.Context, pack string, values map[string]any, operator string) error {
	if s.userConfigDir == "" {
		return errUserConfigNotAssembled
	}
	row, err := repo.GetPlugin(ctx, s.db, pack)
	if err != nil {
		return err
	}
	if row == nil {
		return fmt.Errorf("%w: %s", ErrPluginNotFound, pack)
	}
	schema := s.userConfigSchemaOf(pack)
	if len(schema) == 0 {
		return ekiterrors.Newf("包 %s 未声明 user_config（无可写配置项）", pack)
	}
	// sensitive 打码占位回填（批598E 定案）：视图回显的是 __redacted__ 占位，整份替换
	// 语义下前端会把它原样传回——占位字面量若被当真值落盘，真实值被**静默覆盖**成占位
	// 串（用户看不见的值坏了，比拒绝更贵）。占位=「此键未改」⇒ 回填现值；无现值 ⇒
	// 剔除该键交 required 判据裁决（required 缺失照拒）。
	if err := s.fillRedactedPlaceholders(pack, schema, values); err != nil {
		return err
	}
	if err := validateUserConfigValues(schema, values); err != nil {
		return err
	}
	if err := s.writeUserConfig(pack, values); err != nil {
		return err
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s.audit.Record(audit.AuditEntry{Actor: operator, Action: audit.AuditPluginConfigSet,
		ResourceType: "plugin", ResourceID: pack,
		// 只记键名集：sensitive 值（以及全部值）不进审计链（永久留存面，值不可撤回）。
		// 字段名用 `fields` 而非 `keys`——审计链的 logredact 值模式对**键名含
		// "key"** 的字段整值打码（实测 keys/keys_set/key_names 全中），叫 keys 会让
		// 键名清单整段变 "****"，审计就只剩「有人改过」没有「改了什么」。
		Detail: map[string]any{"fields": keys}})
	return nil
}

// MaskedValues 读 + 打码（sensitive 声明的键→UserConfigRedacted）。视图回显专用；
// 诊断判 required 缺失走 GetUserConfig 真值（打码面判不了「在不在」——值在不在与
// 值可不可见是两件事）。
func (s *PluginSvc) MaskedValues(ctx context.Context, pack string) (map[string]any, error) {
	values, err := s.GetUserConfig(ctx, pack)
	if err != nil {
		return nil, err
	}
	schema := s.userConfigSchemaOf(pack)
	sensitive := map[string]bool{}
	for _, o := range schema {
		if o.Sensitive {
			sensitive[o.Key] = true
		}
	}
	if len(sensitive) == 0 {
		return values, nil
	}
	out := make(map[string]any, len(values))
	for k, v := range values {
		if sensitive[k] && v != nil {
			out[k] = UserConfigRedacted
			continue
		}
		out[k] = v
	}
	return out, nil
}

// UserConfigOf 单包整页数据（GET 端点/管理视图装配；未登记/快照无此包=ErrPluginNotFound）。
func (s *PluginSvc) UserConfigOf(ctx context.Context, pack string) (*PluginUserConfigData, error) {
	row, err := repo.GetPlugin(ctx, s.db, pack)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("%w: %s", ErrPluginNotFound, pack)
	}
	schema := s.userConfigSchemaOf(pack)
	values, err := s.MaskedValues(ctx, pack)
	if err != nil {
		return nil, err
	}
	missing := s.missingRequiredUserConfig(pack)
	return &PluginUserConfigData{Schema: schema, Values: values,
		Incomplete: len(missing) > 0, MissingRequired: missing}, nil
}

// ParseUserConfigValues wire 字符串化值 → typed（按声明类型逐键解析回 bool/number；
// string 直通——sensitive 键接受任意字符串，无格式约束）。未知键/解析失败=可读错误
// （handler 400 面）。键存在而值为 null（显式清值）在 SetUserConfig 的 required 校验
// 统一裁决，此处只做类型解析。
func ParseUserConfigValues(schema []agents.PackUserConfigOption, raw map[string]string) (map[string]any, error) {
	byKey := make(map[string]agents.PackUserConfigOption, len(schema))
	for _, o := range schema {
		byKey[o.Key] = o
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		o, ok := byKey[k]
		if !ok {
			return nil, ekiterrors.Newf("未知配置键 %q（包未声明此项）", k)
		}
		tv, err := typedUserConfigValue(o, v)
		if err != nil {
			return nil, err
		}
		out[k] = tv
	}
	return out, nil
}

// typedUserConfigValue 单键字符串化值 → typed（string|bool|number）。
func typedUserConfigValue(o agents.PackUserConfigOption, raw string) (any, error) {
	switch o.Type {
	case "string":
		return raw, nil
	case "bool":
		b, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err != nil {
			return nil, ekiterrors.Newf("配置键 %s: %q 不是合法 bool（true/false）", o.Key, raw)
		}
		return b, nil
	case "number":
		t := strings.TrimSpace(raw)
		if i, err := strconv.ParseInt(t, 10, 64); err == nil {
			return int(i), nil
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return nil, ekiterrors.Newf("配置键 %s: %q 不是合法 number", o.Key, raw)
		}
		return f, nil
	}
	return nil, ekiterrors.Newf("配置键 %s: 类型 %q 不在词表（string|bool|number）", o.Key, o.Type)
}

// validateUserConfigValues typed 值的整份校验：未知键拒；类型匹配（sensitive 同样走
// 类型面——「接受任意 string」指无格式约束，不是免类型）；required 缺席拒（含显式
// nil——required 键不能删到缺失，Set 语义定案见文件头）。
func validateUserConfigValues(schema []agents.PackUserConfigOption, values map[string]any) error {
	byKey := make(map[string]agents.PackUserConfigOption, len(schema))
	for _, o := range schema {
		byKey[o.Key] = o
	}
	for k, v := range values {
		o, ok := byKey[k]
		if !ok {
			return ekiterrors.Newf("未知配置键 %q（包未声明此项）", k)
		}
		if v == nil {
			if o.Required {
				return ekiterrors.Newf("配置键 %s 为必填项，不能删除或置空", k)
			}
			continue
		}
		if !userConfigValueMatches(o.Type, v) {
			return ekiterrors.Newf("配置键 %s: 值类型与声明 %q 不匹配", k, o.Type)
		}
	}
	for _, o := range schema {
		if !o.Required {
			continue
		}
		v, ok := values[o.Key]
		if !ok || v == nil || (o.Type == "string" && v == "") {
			return ekiterrors.Newf("配置键 %s 为必填项，不能缺失", o.Key)
		}
	}
	return nil
}

// userConfigValueMatches typed 值类型匹配（写入面：bool=bool；number=整型/浮点；
// string=字符串——sensitive 键无额外格式约束）。
func userConfigValueMatches(typ string, v any) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "bool":
		_, ok := v.(bool)
		return ok
	case "number":
		switch v.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			return true
		}
		return false
	}
	return false
}

// writeUserConfig 原子写（同目录 tmp + rename；文件 0600、目录 0700——sensitive 明文
// 落盘，权限收紧到属主）。tmp 命名带进程内唯一后缀，失败清理不留痕。
func (s *PluginSvc) writeUserConfig(pack string, values map[string]any) error {
	dir := filepath.Join(s.userConfigDir, pack)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return ekiterrors.Wrapf(err, "创建包 %s 用户配置目录失败", pack)
	}
	data, err := yaml.Marshal(values)
	if err != nil {
		return ekiterrors.Wrapf(err, "包 %s 用户配置序列化失败", pack)
	}
	dst := s.userConfigPath(pack)
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return ekiterrors.Wrapf(err, "写包 %s 用户配置失败", pack)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return ekiterrors.Wrapf(err, "落盘包 %s 用户配置失败", pack)
	}
	return nil
}

// fillRedactedPlaceholders 占位回填（Set 面专用；语义见 SetUserConfig 内注释）。
// 命中占位且有现值 → 回填；命中占位而无现值 → 剔键（required 缺失照拒，optional 随
// 全量替换语义消失）。无占位 ⇒ 零动作（不读盘）。
func (s *PluginSvc) fillRedactedPlaceholders(pack string, schema []agents.PackUserConfigOption, values map[string]any) error {
	hasPlaceholder := false
	for _, o := range schema {
		if !o.Sensitive {
			continue
		}
		if v, ok := values[o.Key].(string); ok && v == UserConfigRedacted {
			hasPlaceholder = true
			break
		}
	}
	if !hasPlaceholder {
		return nil
	}
	current, err := s.GetUserConfig(context.Background(), pack)
	if err != nil {
		return err
	}
	for _, o := range schema {
		if !o.Sensitive {
			continue
		}
		if v, ok := values[o.Key].(string); !ok || v != UserConfigRedacted {
			continue
		}
		if cur, exists := current[o.Key]; exists && cur != nil {
			values[o.Key] = cur
			continue
		}
		delete(values, o.Key)
	}
	return nil
}

// userConfigSchemaOf 从快照取包的 user_config 声明（快照未就绪/包不在快照=nil）。
func (s *PluginSvc) userConfigSchemaOf(pack string) []agents.PackUserConfigOption {
	snap := s.store.Load()
	if snap == nil {
		return nil
	}
	for _, m := range snap.Metas {
		if m.Name == pack {
			return m.UserConfig
		}
	}
	return nil
}

// missingRequiredUserConfig required 键缺失判据（诊断 config_incomplete 与
// PluginUserConfigData.Incomplete 同一单源）：无 required 声明=永不缺；配置目录
// 未装配/读面故障=判据不可得 ⇒ 不误报（错误会从读写 API 冒出，诊断面不编造状态）。
func (s *PluginSvc) missingRequiredUserConfig(pack string) []string {
	if s.userConfigDir == "" {
		return nil
	}
	schema := s.userConfigSchemaOf(pack)
	var required []agents.PackUserConfigOption
	for _, o := range schema {
		if o.Required {
			required = append(required, o)
		}
	}
	if len(required) == 0 {
		return nil
	}
	values, err := s.GetUserConfig(context.Background(), pack)
	if err != nil {
		return nil
	}
	var missing []string
	for _, o := range required {
		v, ok := values[o.Key]
		if !ok || v == nil || (o.Type == "string" && v == "") {
			missing = append(missing, o.Key)
		}
	}
	sort.Strings(missing)
	return missing
}
