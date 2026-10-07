package credentials

import (
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
)

// APIVersion 凭证类型声明的契约版本（主版本升级=breaking，引擎拒绝加载）。
const APIVersion = "credential.bianque.io/v1"

// NameRe 实例名（=SSH 别名，与 session_svc hostRe 同源）；typeRe 类型名；
// envRe 注入环境变量名；fieldRe 类型字段名。
var (
	NameRe  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)
	typeRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	envRe   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	fieldRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// knownKinds 字段 kind 词表（v1 固定 6+1 种，控制台按此映射 antd 控件，spec §4.1）。
var knownKinds = map[string]bool{
	"string": true, "int": true, "bool": true, "enum": true,
	"secret": true, "secret_multiline": true, "credential_ref": true,
}

// RenderFunc 内建渲染器：为类型中「无 content_from」的那一个文件条目生成内容。
type RenderFunc func(instanceName string, fields map[string]string, stagingDir string) (string, error)

// TypeName 类型元数据（metadata 节）。
type TypeName struct {
	Name     string `yaml:"name"`
	Title    string `yaml:"title"`
	Maturity string `yaml:"maturity"` // 对齐领域包词表：experimental|stable|frozen|deprecated
	Category string `yaml:"category"` // 领域分组（控制台配置中心）：hosts|kubernetes|observability|knowledge|collab|itsm|storage；缺省空=未分组
}

// Category 分组（缺省空=未分组，控制台归入「其他」）。
func (t *CredentialType) Category() string {
	return t.Metadata.Category
}

// FieldDef 字段定义：控制台动态表单与引擎校验的单一事实源。
type FieldDef struct {
	Name        string   `yaml:"name"`
	Title       string   `yaml:"title"`
	Kind        string   `yaml:"kind"`
	Required    bool     `yaml:"required"`
	Default     string   `yaml:"default"`
	Options     []string `yaml:"options"` // kind=enum 必填
	Placeholder string   `yaml:"placeholder"`
	Help        string   `yaml:"help"`
	RefType     string   `yaml:"ref_type"` // kind=credential_ref 必填（v1 限同类型引用）
	Mask        string   `yaml:"mask"`     // hidden（缺省）| fingerprint
}

// HTTPTestSpec HTTP 探测型测试（集成平面 P2）：不依赖 MCP server，引擎直接探测。
type HTTPTestSpec struct {
	URL          string            `yaml:"url"`                  // ${name}/${field}/${staging_dir} 插值
	Method       string            `yaml:"method"`               // 缺省 GET；白名单 GET|HEAD（探测语义，写方法不进测试面）
	Headers      map[string]string `yaml:"headers"`              // ${name}/${field} 插值——鉴权探测（200=好/401=凭证坏）
	ExpectStatus string            `yaml:"expect_status"`        // 缺省 any=收到任意 HTTP 响应即可达；或逗号分隔如 "200,301"
	BodyContains string            `yaml:"body_contains"`        // 可选：响应体子串
	InsecureSkip bool              `yaml:"insecure_skip_verify"` // 自签证书场景
}

// QueryAuthSpec http_query 消费面声明式鉴权（批次二百零五）：包分发类型（gitlab/jira…）
// 在 def 里声明「查询时怎么带凭证」——此前 http_query 只对 http_api 泛型按 auth_type
// 代填，其余类型一律匿名调用（215 实弹：gitlab 类型查 membership 空+401 混报的根因）。
// Kind 词表 none|bearer|basic|header；Field/UserField 须为已声明字段（Validate 同
// content_from 同律）。
type QueryAuthSpec struct {
	Kind      string `yaml:"kind"`       // none|bearer|basic|header
	Name      string `yaml:"name"`       // header/bearer 头名（header 缺省 PRIVATE-TOKEN；bearer 缺省 Authorization）
	Field     string `yaml:"field"`      // 密钥字段（bearer/header=凭据值；basic=密码位）
	UserField string `yaml:"user_field"` // basic：用户名字段
}

// Compose 按声明组装请求鉴权器（值取自解密字段；kind=none/未识别返回 nil=匿名）。
func (q *QueryAuthSpec) Compose(fields map[string]string) func(*http.Request) {
	switch q.Kind {
	case "bearer":
		name := q.Name
		if name == "" {
			name = "Authorization"
		}
		tok := fields[q.Field]
		return func(r *http.Request) { r.Header.Set(name, "Bearer "+tok) }
	case "header":
		name := q.Name
		if name == "" {
			name = "PRIVATE-TOKEN"
		}
		tok := fields[q.Field]
		return func(r *http.Request) { r.Header.Set(name, tok) }
	case "basic":
		user, pass := fields[q.UserField], fields[q.Field]
		return func(r *http.Request) { r.SetBasicAuth(user, pass) }
	}
	return nil
}

// TestSpec 连通性测试声明：MCP 工具委托（tool）或 HTTP 探测（http）二选一；
// When 可选前置守卫（同 files 的 "<field> != ”" 形态，字段为空=该实例不适用测试）。
type TestSpec struct {
	Server       string            `yaml:"server"`
	Tool         string            `yaml:"tool"`
	Args         map[string]string `yaml:"args"` // ${name}/${field} 插值
	SuccessPath  string            `yaml:"success_path"`
	SuccessValue string            `yaml:"success_value"`
	HTTP         *HTTPTestSpec     `yaml:"http"`
	When         string            `yaml:"when"`
}

// FileSpec staging 文件条目：ContentFrom 空=由 renderer 生成（每类型至多一个）。
type FileSpec struct {
	Path        string `yaml:"path"` // 相对 staging 根，${name} 插值；禁 .. 与绝对路径
	Mode        string `yaml:"mode"` // 0600|0644
	ContentFrom string `yaml:"content_from"`
	When        string `yaml:"when"` // v1 仅支持 "<field> != ''"
}

// EnvSpec 注入环境变量：值支持 ${name}/${field}/${staging_dir} 三种占位符。
type EnvSpec struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

// InjectSpec 注入声明（spec §4.2：YAML 只声明「什么」，内建 renderer 实现「怎么」）。
type InjectSpec struct {
	Renderer string     `yaml:"renderer"`
	Files    []FileSpec `yaml:"files"`
	Env      []EnvSpec  `yaml:"env"`
}

// TypeSpec spec 节。
type TypeSpec struct {
	Fields    []FieldDef     `yaml:"fields"`
	Test      *TestSpec      `yaml:"test"`
	Inject    InjectSpec     `yaml:"inject"`
	QueryAuth *QueryAuthSpec `yaml:"query_auth"` // http_query 消费面鉴权声明（批次二百零五；nil=匿名）
}

// CredentialType defs/*.yaml 的解析形态。
type CredentialType struct {
	APIVersion string   `yaml:"api_version"`
	Kind       string   `yaml:"kind"`
	Metadata   TypeName `yaml:"metadata"`
	Spec       TypeSpec `yaml:"spec"`
}

// Testable 是否声明了可执行的连通性测试（MCP 工具委托或 HTTP 探测任一）。
func (t *CredentialType) Testable() bool {
	ts := t.Spec.Test
	if ts == nil {
		return false
	}
	if ts.Server != "" && ts.Tool != "" {
		return true
	}
	return ts.HTTP != nil && ts.HTTP.URL != ""
}

// Validate 校验矩阵（spec §4.3）。allNames=已解析类型名全集（ref 引用检查，Registry 两轮加载后传入）；
// renderers=内建渲染器名集。返回逐条错误清单（空=合法）。
func (t *CredentialType) Validate(allNames map[string]bool, renderers map[string]bool) []string {
	var errs []string
	errf := func(format string, a ...any) {
		errs = append(errs, fmt.Sprintf("%s: %s", t.Metadata.Name, fmt.Sprintf(format, a...)))
	}
	if t.APIVersion != APIVersion {
		errf("api_version %q 不识别（期望 %s）", t.APIVersion, APIVersion)
	}
	if t.Kind != "CredentialType" {
		errf("kind %q 非法", t.Kind)
	}
	if !typeRe.MatchString(t.Metadata.Name) {
		errf("类型名 %q 非法（%s）", t.Metadata.Name, typeRe.String())
	}
	if t.Metadata.Title == "" {
		errf("缺 title")
	}
	fields := map[string]bool{}
	rendererFiles := 0
	for _, f := range t.Spec.Fields {
		if !fieldRe.MatchString(f.Name) {
			errf("字段名 %q 非法", f.Name)
		}
		if fields[f.Name] {
			errf("字段 %q 重复", f.Name)
		}
		fields[f.Name] = true
		if !knownKinds[f.Kind] {
			errf("字段 %s kind %q 不在词表", f.Name, f.Kind)
		}
		if f.Kind == "enum" && len(f.Options) == 0 {
			errf("字段 %s kind=enum 缺 options", f.Name)
		}
		if f.Kind == "credential_ref" {
			if f.RefType == "" {
				errf("字段 %s kind=credential_ref 缺 ref_type", f.Name)
			} else if allNames != nil && !allNames[f.RefType] {
				errf("字段 %s ref_type %q 引用未声明类型", f.Name, f.RefType)
			}
		}
		if f.Mask != "" && f.Mask != "hidden" && f.Mask != "fingerprint" {
			errf("字段 %s mask %q 非法", f.Name, f.Mask)
		}
	}
	for _, f := range t.Spec.Inject.Files {
		if f.Path == "" || isUnsafePath(f.Path) {
			errf("文件路径 %q 非法（相对 staging 根，禁 .. 与绝对路径）", f.Path)
		}
		if f.Mode != "0600" && f.Mode != "0644" {
			errf("文件 %s mode %q 非白名单", f.Path, f.Mode)
		}
		if f.ContentFrom == "" {
			rendererFiles++
		} else if !fields[f.ContentFrom] {
			errf("文件 %s content_from %q 不是已声明字段", f.Path, f.ContentFrom)
		}
	}
	if rendererFiles > 1 {
		errf("无 content_from 的文件条目 %d 个（每类型至多 1 个，由 renderer 生成）", rendererFiles)
	}
	if rendererFiles == 1 && (t.Spec.Inject.Renderer == "" || !renderers[t.Spec.Inject.Renderer]) {
		errf("renderer %q 不在内建注册表", t.Spec.Inject.Renderer)
	}
	for _, e := range t.Spec.Inject.Env {
		if !envRe.MatchString(e.Name) {
			errf("env 名 %q 非法", e.Name)
		}
	}
	if ts := t.Spec.Test; ts != nil {
		toolForm := ts.Server != "" && ts.Tool != ""
		httpForm := ts.HTTP != nil && ts.HTTP.URL != ""
		if !toolForm && !httpForm {
			errf("test 需声明 server/tool（委托）或 http.url（探测）二者之一")
		}
		if toolForm && ts.SuccessPath == "" {
			errf("tool 型 test 缺 success_path")
		}
		if ts.HTTP != nil {
			switch strings.ToUpper(ts.HTTP.Method) {
			case "", "GET", "HEAD":
			default:
				errf("test http.method %q 非白名单（仅 GET|HEAD，缺省 GET）", ts.HTTP.Method)
			}
		}
		if ts.When != "" && !strings.Contains(ts.When, " != ") {
			errf("test when 非法（仅支持 \"<field> != ''\"）")
		}
	}
	if qa := t.Spec.QueryAuth; qa != nil {
		switch qa.Kind {
		case "none", "bearer", "header":
			if qa.Field == "" || !fields[qa.Field] {
				errf("query_auth.field %q 须为已声明字段", qa.Field)
			}
		case "basic":
			if qa.Field == "" || !fields[qa.Field] {
				errf("query_auth.field %q 须为已声明字段", qa.Field)
			}
			if qa.UserField == "" || !fields[qa.UserField] {
				errf("basic 型 query_auth.user_field %q 须为已声明字段", qa.UserField)
			}
		default:
			errf("query_auth.kind %q 不在词表（none|bearer|basic|header）", qa.Kind)
		}
	}
	return errs
}

// isUnsafePath 拒绝绝对路径与 ..
func isUnsafePath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	clean := filepath.Clean(p)
	return clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator))
}
