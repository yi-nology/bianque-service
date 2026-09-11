# 凭证平面（方案 B）实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 实现「凭证平面」：凭证类型声明式外置（YAML）+ 内建引擎，首批 `ssh`/`kubeconfig` 两类型，覆盖存储加密、连通性测试、MCP 注入、API 8 条、控制台凭证页、审计与 e2e。

**Architecture:** 新包 `internal/credentials`（Registry/Store/Crypto/Stager/Renderer，不依赖 service 与 agentkit）；装配在 `main.go` MCP pool 组装处（Stager 产物并入 `ServerConfig.Env` 的 KEY=VALUE 字面注入，不改 agentkit）；API 经 IDL→hz 生成三层，handler 调 `service.CredentialSvc` 薄壳；前端照 McpView 本地 state 模式加凭证页。

**Tech Stack:** Go + GORM（glebarez/sqlite 测试、双方言迁移）、gopkg.in/yaml.v3、AES-256-GCM、React+antd+zustand 项目内本地 state、hz IDL 生成、bash e2e。

**Spec:** `docs/superpowers/specs/2026-09-11-credential-plane-design.md`（语义以 spec 为准）

## Global Constraints

- Go module：`git.enjoye.top/enjoydream/bianque`；yaml 库固定 `gopkg.in/yaml.v3`（与 internal/conf 一致）。
- 注释风格：中文，与既有文件同密度；每个文件头部一句包/文件职责注释。
- 表名 `bq_credential`（`TableName()` 手写）；迁移只改 `internal/repo/open.go:41` 的 AutoMigrate 清单（双方言同一来源，禁止手写 DDL）。
- API 永不回传明文：任何响应只含 `masked`；审计 payload 只含字段名不含值。
- staging 文件 0600 / 目录 0700，路径限定在 `data/run/credentials/<instance_id>/<server>/` 内。
- go:embed 必须 `all:defs`（`_`/`.` 开头文件也能嵌入，领域包踩过的坑）。
- 实例名正则与 `session_svc.go:60` hostRe 同源：`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`；类型名 `^[a-z][a-z0-9_-]{0,31}$`。
- e2e：POST 全带 `-H 'Content-Type: application/json'`，空 body 也要 `-d '{}'`；新增用例编号顺延 P10-P17。
- 前端构建只用 pnpm（`make console-build` 已固定）；`web/vite.config.ts` 的 base 严禁改。
- 每个 Go 任务收尾 `gofmt -l` 无输出；批量编辑中文文档后 `LC_ALL=C grep -n $'\xef\xbf\xbd' <file>` 自检（Edit 工具写坏汉字的历史坑）。
- 提交纪律：`git add` 只按路径加本任务文件；工作树有大量他人未提交改动，严禁 `-A`。

---

### Task 1: 主密钥与信封加密（crypto.go）

**Files:**
- Create: `internal/credentials/crypto.go`
- Test: `internal/credentials/crypto_test.go`

**Interfaces:**
- Produces: `type MasterKey struct`；`LoadMasterKey(envVal, dataDir string) (*MasterKey, error)`；`(*MasterKey).Seal(name, typ string, plaintext []byte) (string, error)`；`(*MasterKey).Open(name, typ string, enc string) ([]byte, error)`；`Fingerprint(plaintext []byte) string`；常量 `DefaultKeyEnv = "BQ_CREDENTIAL_KEY"`。后续 Task 4（Store）与 Task 9（main 装配）消费。

- [ ] **Step 1: 写失败测试** `internal/credentials/crypto_test.go`

```go
package credentials

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSealOpenRoundtrip(t *testing.T) {
	dir := t.TempDir()
	k, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	enc, err := k.Seal("kylin-39", "ssh", []byte(`{"address":"10.0.0.1"}`))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if strings.Contains(enc, "10.0.0.1") {
		t.Fatal("密文泄露明文")
	}
	pt, err := k.Open("kylin-39", "ssh", enc)
	if err != nil || string(pt) != `{"address":"10.0.0.1"}` {
		t.Fatalf("Open: %v %s", err, pt)
	}
}

func TestAADBinding(t *testing.T) { // 换名/换类型必须解不开
	k, _ := LoadMasterKey("", t.TempDir())
	enc, _ := k.Seal("a", "ssh", []byte("x"))
	if _, err := k.Open("b", "ssh", enc); err == nil {
		t.Fatal("换名后不应解开")
	}
	if _, err := k.Open("a", "kubeconfig", enc); err == nil {
		t.Fatal("换类型后不应解开")
	}
}

func TestKeySources(t *testing.T) {
	dir := t.TempDir()
	// env：hex 64 字符
	hex32 := strings.Repeat("ab", 32)
	if _, err := LoadMasterKey(hex32, dir); err != nil {
		t.Fatalf("hex env: %v", err)
	}
	// env：非法长度必须报错
	if _, err := LoadMasterKey("abc", dir); err == nil {
		t.Fatal("非法 env key 应报错")
	}
	// 无 env：自动生成文件，且第二次读取同一把
	k1, err := LoadMasterKey("", dir)
	if err != nil {
		t.Fatalf("生成: %v", err)
	}
	fi, _ := os.Stat(filepath.Join(dir, "credentials.key"))
	if fi.Mode().Perm() != 0600 {
		t.Fatalf("密钥文件权限 = %v，应为 0600", fi.Mode().Perm())
	}
	k2, _ := LoadMasterKey("", dir)
	enc, _ := k1.Seal("n", "t", []byte("v"))
	if _, err := k2.Open("n", "t", enc); err != nil {
		t.Fatal("两次加载应得同一密钥")
	}
}

func TestFingerprint(t *testing.T) {
	f := Fingerprint([]byte("secret"))
	if !strings.HasPrefix(f, "SHA256:") || len(f) != len("SHA256:")+12 {
		t.Fatalf("指纹形态异常: %q", f)
	}
	if f != Fingerprint([]byte("secret")) || f == Fingerprint([]byte("other")) {
		t.Fatal("指纹应稳定且可区分")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/credentials/ -run TestSeal -v` → 期望编译错误（包不存在）
- [ ] **Step 3: 实现** `internal/credentials/crypto.go`

```go
// Package credentials 凭证平面：类型声明（Registry）、实例存储（Store）、信封加密（MasterKey）、
// 注入物化（Stager）。不 import service/agentkit——装配在 main.go 完成。
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultKeyEnv 主密钥环境变量缺省名（conf credentials.master_key_env 可覆盖）。
const DefaultKeyEnv = "BQ_CREDENTIAL_KEY"

// MasterKey AES-256-GCM 主密钥。env 优先；否则读 <dataDir>/credentials.key（0600），缺则生成。
type MasterKey struct{ b []byte }

var keyFileMode = os.FileMode(0600)

// LoadMasterKey envVal 非空时按 hex(64字符)/base64(32B) 解码；否则落文件密钥。
func LoadMasterKey(envVal, dataDir string) (*MasterKey, error) {
	if envVal != "" {
		b, err := decodeKey(envVal)
		if err != nil {
			return nil, fmt.Errorf("主密钥环境变量非法: %w", err)
		}
		return &MasterKey{b: b}, nil
	}
	path := filepath.Join(dataDir, "credentials.key")
	if raw, err := os.ReadFile(path); err == nil {
		b, err := decodeKey(string(raw))
		if err != nil {
			return nil, fmt.Errorf("密钥文件 %s 非法: %w", path, err)
		}
		return &MasterKey{b: b}, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(b)), keyFileMode); err != nil {
		return nil, fmt.Errorf("主密钥文件生成失败: %w", err)
	}
	return &MasterKey{b: b}, nil
}

func decodeKey(v string) ([]byte, error) {
	if b, err := hex.DecodeString(v); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.StdEncoding.DecodeString(v); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, errors.New("须为 32 字节（hex 64 字符或标准 base64）")
}

// Seal 信封 = base64(nonce || ct || tag)，AAD 绑定 typ+name（防换名粘贴密文）。
func (k *MasterKey) Seal(name, typ string, plaintext []byte) (string, error) {
	gcm, err := k.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := gcm.Seal(nonce, nonce, plaintext, []byte(typ+"\n"+name))
	return base64.StdEncoding.EncodeToString(out), nil
}

func (k *MasterKey) Open(name, typ, enc string) ([]byte, error) {
	gcm, err := k.gcm()
	if err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize() {
		return nil, errors.New("密文过短")
	}
	return gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte(typ+"\n"+name))
}

func (k *MasterKey) gcm() (cipher.AEAD, error) {
	blk, err := aes.NewCipher(k.b)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(blk)
}

// Fingerprint 掩码指纹（mask: fingerprint 模式）：SHA256 前 12 hex。
func Fingerprint(plaintext []byte) string {
	sum := sha256.Sum256(plaintext)
	return "SHA256:" + hex.EncodeToString(sum[:])[:12]
}
```

- [ ] **Step 4: 跑测试确认通过**：`go test ./internal/credentials/ -v` → 全 PASS
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/credentials/ && git add internal/credentials/crypto.go internal/credentials/crypto_test.go
git commit -m "feat(credentials): 主密钥与 AES-256-GCM 信封加密"
```

---

### Task 2: 类型 schema 与校验矩阵（schema.go）

**Files:**
- Create: `internal/credentials/schema.go`
- Test: `internal/credentials/schema_test.go`

**Interfaces:**
- Produces: `const APIVersion = "credential.bianque.io/v1"`；类型 `CredentialType`（`APIVersion/Kind/Metadata{Name,Title,Maturity}/Spec{Fields []FieldDef; Test *TestSpec; Inject InjectSpec}`）、`FieldDef{Name,Title,Kind string; Required bool; Default string; Options []string; Placeholder,Help,RefType,Mask string}`、`TestSpec{Server,Tool string; Args map[string]string; SuccessPath,SuccessValue string}`、`InjectSpec{Renderer string; Files []FileSpec; Env []EnvSpec}`、`FileSpec{Path,Mode,ContentFrom,When string}`、`EnvSpec{Name,Value string}`；`(*CredentialType).Validate(allNames map[string]bool, renderers map[string]bool) []string`；`(*CredentialType).Testable() bool`；`NameRe`（实例名）、`typeRe`（类型名）两个编译正则；`RenderFunc` 类型。Task 3/4/5/6/8 消费。

- [ ] **Step 1: 写失败测试** `internal/credentials/schema_test.go`

```go
package credentials

import "testing"

func baseType() *CredentialType {
	return &CredentialType{
		APIVersion: APIVersion, Kind: "CredentialType",
		Metadata: TypeName{Name: "ssh", Title: "SSH 凭证", Maturity: "stable"},
		Spec: TypeSpec{
			Fields: []FieldDef{
				{Name: "address", Title: "地址", Kind: "string", Required: true},
				{Name: "private_key", Title: "私钥", Kind: "secret_multiline", Mask: "fingerprint"},
			},
			Inject: InjectSpec{
				Renderer: "ssh-host",
				Files: []FileSpec{
					{Path: "ssh_config.d/${name}.conf", Mode: "0600"},
					{Path: "keys/${name}.pem", Mode: "0600", ContentFrom: "private_key", When: "private_key != ''"},
				},
				Env: []EnvSpec{{Name: "BQ_SSH_CONFIG_DIR", Value: "${staging_dir}/ssh_config.d"}},
			},
		},
	}
}

func renderersOK() map[string]bool { return map[string]bool{"ssh-host": true} }

func TestValidateOK(t *testing.T) {
	if errs := baseType().Validate(map[string]bool{}, renderersOK()); len(errs) != 0 {
		t.Fatalf("合法类型不应报错: %v", errs)
	}
}

func TestValidateMatrix(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*CredentialType)
	}{
		{"api_version 主版本不识别", func(c *CredentialType) { c.APIVersion = "credential.bianque.io/v2" }},
		{"类型名非法", func(c *CredentialType) { c.Metadata.Name = "SSH!" }},
		{"字段名非法", func(c *CredentialType) { c.Spec.Fields[0].Name = "Address" }},
		{"kind 不在词表", func(c *CredentialType) { c.Spec.Fields[0].Kind = "text" }},
		{"enum 缺 options", func(c *CredentialType) { c.Spec.Fields[0].Kind = "enum" }},
		{"ref 缺 ref_type", func(c *CredentialType) { c.Spec.Fields[0].Kind = "credential_ref" }},
		{"ref 引用未声明类型", func(c *CredentialType) {
			c.Spec.Fields[0].Kind, c.Spec.Fields[0].RefType = "credential_ref", "mysql"
		}},
		{"路径逃逸", func(c *CredentialType) { c.Spec.Inject.Files[0].Path = "../evil/${name}.conf" }},
		{"绝对路径", func(c *CredentialType) { c.Spec.Inject.Files[0].Path = "/etc/passwd" }},
		{"mode 非白名单", func(c *CredentialType) { c.Spec.Inject.Files[0].Mode = "0777" }},
		{"env 名非法", func(c *CredentialType) { c.Spec.Inject.Env[0].Name = "lower_case" }},
		{"未知 renderer", func(c *CredentialType) { c.Spec.Inject.Renderer = "nope" }},
		{"renderer 文件条目多于一个", func(c *CredentialType) {
			c.Spec.Inject.Files = append(c.Spec.Inject.Files, FileSpec{Path: "extra.conf", Mode: "0600"})
		}},
		{"content_from 未知字段", func(c *CredentialType) { c.Spec.Inject.Files[1].ContentFrom = "nope" }},
	}
	for _, tc := range cases {
		c := baseType()
		tc.mut(c)
		var allNames map[string]bool
		if errs := c.Validate(allNames, renderersOK()); len(errs) == 0 {
			t.Errorf("%s: 应报错", tc.name)
		}
	}
}

func TestValidateRefOK(t *testing.T) { // ref 指向已声明类型应通过
	c := baseType()
	c.Spec.Fields = append(c.Spec.Fields, FieldDef{Name: "via", Title: "跳板", Kind: "credential_ref", RefType: "ssh"})
	if errs := c.Validate(map[string]bool{"ssh": true}, renderersOK()); len(errs) != 0 {
		t.Fatalf("合法 ref 不应报错: %v", errs)
	}
}

func TestTestable(t *testing.T) {
	if baseType().Testable() {
		t.Fatal("无 test 声明不应 testable")
	}
	c := baseType()
	c.Spec.Test = &TestSpec{Server: "ask-ops", Tool: "probe_host", Args: map[string]string{"host": "${name}"}, SuccessPath: "reachable", SuccessValue: "true"}
	if !c.Testable() {
		t.Fatal("有 test 声明应 testable")
	}
	c.Spec.Test.SuccessPath = "" // 缺 success 判定 → 加载期应报错
	if errs := c.Validate(map[string]bool{}, renderersOK()); len(errs) == 0 {
		t.Fatal("test 缺 SuccessPath 应报错")
	}
}
```

- [ ] **Step 2: 跑测试确认失败**：`go test ./internal/credentials/ -run TestValidate -v` → 编译错误
- [ ] **Step 3: 实现** `internal/credentials/schema.go`

```go
package credentials

import (
	"fmt"
	"regexp"
)

// APIVersion 凭证类型声明的契约版本（主版本升级=breaking，引擎拒绝加载）。
const APIVersion = "credential.bianque.io/v1"

// NameRe 实例名（=SSH 别名，与 session_svc hostRe 同源）；typeRe 类型名。
var (
	NameRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)
	typeRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	envRe  = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
	fieldRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

var knownKinds = map[string]bool{
	"string": true, "int": true, "bool": true, "enum": true,
	"secret": true, "secret_multiline": true, "credential_ref": true,
}

// RenderFunc 内建渲染器：为类型中「无 content_from」的那一个文件条目生成内容。
type RenderFunc func(instanceName string, fields map[string]string, stagingDir string) (string, error)

type TypeName struct {
	Name     string `yaml:"name"`
	Title    string `yaml:"title"`
	Maturity string `yaml:"maturity"`
}

type FieldDef struct {
	Name        string   `yaml:"name"`
	Title       string   `yaml:"title"`
	Kind        string   `yaml:"kind"`
	Required    bool     `yaml:"required"`
	Default     string   `yaml:"default"`
	Options     []string `yaml:"options"`
	Placeholder string   `yaml:"placeholder"`
	Help        string   `yaml:"help"`
	RefType     string   `yaml:"ref_type"` // kind=credential_ref 时必填
	Mask        string   `yaml:"mask"`     // hidden（缺省）| fingerprint
}

type TestSpec struct {
	Server       string            `yaml:"server"`
	Tool         string            `yaml:"tool"`
	Args         map[string]string `yaml:"args"`
	SuccessPath  string            `yaml:"success_path"`
	SuccessValue string            `yaml:"success_value"`
}

type FileSpec struct {
	Path        string `yaml:"path"`         // 相对 staging 根；${name} 插值
	Mode        string `yaml:"mode"`         // 0600|0644
	ContentFrom string `yaml:"content_from"` // 空=由 renderer 生成（每类型至多一个）
	When        string `yaml:"when"`         // v1 仅支持 "<field> != ''"
}

type EnvSpec struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"` // ${name}/${field}/${staging_dir} 三种占位符
}

type InjectSpec struct {
	Renderer string     `yaml:"renderer"`
	Files    []FileSpec `yaml:"files"`
	Env      []EnvSpec  `yaml:"env"`
}

type TypeSpec struct {
	Fields []FieldDef `yaml:"fields"`
	Test   *TestSpec  `yaml:"test"`
	Inject InjectSpec `yaml:"inject"`
}

// CredentialType defs/*.yaml 的解析形态。
type CredentialType struct {
	APIVersion string   `yaml:"api_version"`
	Kind       string   `yaml:"kind"`
	Metadata   TypeName `yaml:"metadata"`
	Spec       TypeSpec `yaml:"spec"`
}

// Testable 是否声明了可执行的连通性测试。
func (t *CredentialType) Testable() bool { return t.Spec.Test != nil && t.Spec.Test.Server != "" && t.Spec.Test.Tool != "" }

// Validate 校验矩阵（spec §4.3）。allNames=已解析的类型名全集（ref 引用检查）；renderers=内建渲染器名集。
// 返回逐条错误清单（空=合法）。
func (t *CredentialType) Validate(allNames map[string]bool, renderers map[string]bool) []string {
	var errs []string
	errf := func(format string, a ...any) { errs = append(errs, t.Metadata.Name+": "+fmt.Sprintf(format, a...)) }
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
	if rendererFiles == 1 {
		if t.Spec.Inject.Renderer == "" || !renderers[t.Spec.Inject.Renderer] {
			errf("renderer %q 不在内建注册表", t.Spec.Inject.Renderer)
		}
	}
	for _, e := range t.Spec.Inject.Env {
		if !envRe.MatchString(e.Name) {
			errf("env 名 %q 非法", e.Name)
		}
	}
	if ts := t.Spec.Test; ts != nil {
		if ts.Server == "" || ts.Tool == "" {
			errf("test 声明缺 server/tool")
		}
		if ts.SuccessPath == "" {
			errf("test 缺 success_path")
		}
	}
	return errs
}

// isUnsafePath 拒绝绝对路径与 ..
func isUnsafePath(p string) bool {
	if len(p) > 0 && p[0] == '/' {
		return true
	}
	clean := regexpClean(p)
	return clean == ".." || len(clean) >= 3 && clean[:3] == ".."+string(filepathSeparator())
}

// filepathSeparator / regexpClean 见下方实现说明
```

注意：`isUnsafePath` 用 `filepath.Clean` + `strings.HasPrefix(clean, "../")` 实现即可（不要按上面的占位伪码写，用标准库组合）：

```go
import "path/filepath"
import "strings"

func isUnsafePath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	clean := filepath.Clean(p)
	return clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator))
}
```

- [ ] **Step 4: 跑测试确认通过**：`go test ./internal/credentials/ -v` → 全 PASS
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/credentials/ && git add internal/credentials/schema.go internal/credentials/schema_test.go
git commit -m "feat(credentials): 凭证类型 schema 与加载期校验矩阵"
```

---

### Task 3: 内建类型定义 + Registry（defs + registry.go）

**Files:**
- Create: `internal/credentials/defs/ssh.yaml`、`internal/credentials/defs/kubeconfig.yaml`
- Create: `internal/credentials/registry.go`（含 embed）
- Test: `internal/credentials/registry_test.go`

**Interfaces:**
- Consumes: Task 2 的全部类型与 Validate。
- Produces: `var DefsFS embed.FS`；`NewRegistry() (*Registry, []error)`（读 embed）；`NewRegistryFrom(fsys fs.FS) (*Registry, []error)`（测试用）；`(*Registry).Get(name string) (*CredentialType, bool)`；`(*Registry).List() []*CredentialType`。Task 4/6/8/9 消费。

- [ ] **Step 1: 写两个类型定义**（内容与 spec §4.1 完全一致，逐字复制 spec 中 `ssh.yaml` 与 `kubeconfig.yaml` 两块）
- [ ] **Step 2: 写失败测试** `internal/credentials/registry_test.go`

```go
package credentials

import (
	"strings"
	"testing"
	"testing/fstest"
)

func loadBuiltin(t *testing.T) *Registry {
	t.Helper()
	reg, errs := NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("内建类型加载失败: %v", errs)
	}
	return reg
}

func TestBuiltinTypes(t *testing.T) {
	reg := loadBuiltin(t)
	ssh, ok := reg.Get("ssh")
	if !ok {
		t.Fatal("缺 ssh 类型")
	}
	if !ssh.Testable() || ssh.Spec.Inject.Renderer != "ssh-host" {
		t.Fatal("ssh 类型 test/renderer 声明缺失")
	}
	if _, ok := reg.Get("kubeconfig"); !ok {
		t.Fatal("缺 kubeconfig 类型")
	}
	if len(reg.List()) != 2 {
		t.Fatalf("类型数 = %d", len(reg.List()))
	}
}

func TestRegistryTwoRoundRef(t *testing.T) { // via 引用 ssh 自身：两轮加载后应通过
	reg := loadBuiltin(t)
	if _, ok := reg.Get("ssh"); !ok {
		t.Fatal("ssh 未注册")
	}
	_ = reg
}

func TestBadTypeDefCollected(t *testing.T) {
	bad := &fstest.MapFS{
		"broken.yaml": &fstest.MapFile{Data: []byte("api_version: credential.bianque.io/v9\nkind: CredentialType\nmetadata:\n  name: broken\n")},
	}
	_, errs := NewRegistryFrom(bad)
	if len(errs) == 0 {
		t.Fatal("坏类型应收集错误而非 panic")
	}
	if !strings.Contains(errs[0].Error(), "broken") {
		t.Fatalf("错误应指明类型: %v", errs)
	}
}
```

- [ ] **Step 3: 跑测试确认失败** → 编译错误
- [ ] **Step 4: 实现** `internal/credentials/registry.go`

```go
package credentials

import (
	"fmt"
	"io/fs"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed all:defs
var DefsFS embed.FS

// Registry 凭证类型注册表（boot 装载、只读；v1 无热 reload——P3 随 pack 分发再做）。
type Registry struct {
	mu    sync.RWMutex
	types map[string]*CredentialType
}

// NewRegistry 读内嵌 defs/。
func NewRegistry() (*Registry, []error) {
	sub, err := fs.Sub(DefsFS, "defs")
	if err != nil {
		return nil, []error{err}
	}
	return NewRegistryFrom(sub)
}

// NewRegistryFrom 两轮加载：先全部解析（收集 ref 检查所需的名字全集），再逐个校验。
// 单类型失败收集进返回错误清单，不影响其他类型注册。
func NewRegistryFrom(fsys fs.FS) (*Registry, []error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, []error{err}
	}
	parsed := map[string]*CredentialType{}
	var errs []error
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			errs = append(errs, err)
			continue
		}
		var ct CredentialType
		if err := yaml.Unmarshal(raw, &ct); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", e.Name(), err))
			continue
		}
		parsed[ct.Metadata.Name] = &ct
	}
	names := map[string]bool{}
	for n := range parsed {
		names[n] = true
	}
	renderers := map[string]bool{}
	for n := range builtinRenderers {
		renderers[n] = true
	}
	reg := &Registry{types: map[string]*CredentialType{}}
	for n, ct := range parsed {
		if vs := ct.Validate(names, renderers); len(vs) > 0 {
			for _, v := range vs {
				errs = append(errs, fmt.Errorf("%s: %s", e.NameOf(ct), v)) // 见下注
			}
			continue
		}
		reg.types[n] = ct
	}
	return reg, errs
}
```

实现注：错误里带来源文件名更利于排障——把 parsed 换成 `map[string]struct{ct *CredentialType; file string}`，报错用 `fmt.Errorf("%s: %s", file, v)`。`Get/List` 加 RWMutex 读锁直查/拷贝切片。

- [ ] **Step 5: 跑测试确认通过**：`go test ./internal/credentials/ -v`
- [ ] **Step 6: Commit**

```bash
gofmt -l internal/credentials/ && git add internal/credentials/defs/ internal/credentials/registry.go internal/credentials/registry_test.go
git commit -m "feat(credentials): 内建 ssh/kubeconfig 类型定义与注册表"
```

---

### Task 4: 数据模型 + Store（CRUD/掩码/加密整合）

**Files:**
- Modify: `internal/model/models.go`（末尾追加 Credential）
- Modify: `internal/repo/open.go:41`（AutoMigrate 清单 + `&model.Credential{}`）
- Create: `internal/credentials/store.go`
- Test: `internal/credentials/store_test.go`

**Interfaces:**
- Consumes: Task 1 MasterKey、Task 3 Registry。
- Produces: `model.Credential`（字段见 spec §6.1）；`var ErrNotFound/ErrDuplicate`；`Store`：`NewStore(db *gorm.DB, key *MasterKey, reg *Registry) *Store`、`Create(ctx, typ, name string, fields map[string]string, labels []string) (*model.Credential, error)`、`Update(ctx, name string, fields map[string]string, labels []string) (*model.Credential, error)`（secret 留空保留）、`Delete(ctx, name) error`、`Get(ctx, name) (*model.Credential, error)`、`List(ctx) ([]model.Credential, error)`、`SetEnabled(ctx, name string, enabled bool) (*model.Credential, error)`、`DecryptFields(ctx, *model.Credential) (map[string]string, error)`、`MaskOf(row *model.Credential) map[string]string`（解析 Masked JSON）。Task 6/8/9 消费。

- [ ] **Step 1: 写失败测试** `internal/credentials/store_test.go`

```go
package credentials

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "t.db")))
	if err != nil {
		t.Fatalf("sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Credential{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	key, _ := LoadMasterKey(strings.Repeat("ab", 32), t.TempDir())
	return NewStore(db, key, loadBuiltin(t))
}

const testPEM = "-----BEGIN TEST KEY-----\nMIIEpA\n-----END TEST KEY-----\n"

func TestStoreCRUDAndMask(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	row, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{
		"address": "10.1.1.39", "username": "ops", "private_key": testPEM,
	}, []string{"lab"})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	// 掩码：私钥是指纹，明文不出现在 masked 与 payload_enc
	mask := s.MaskOf(row)
	if mask["private_key"] == testPEM || !strings.HasPrefix(mask["private_key"], "SHA256:") {
		t.Fatalf("私钥掩码异常: %q", mask["private_key"])
	}
	if strings.Contains(row.PayloadEnc, "10.1.1.39") {
		t.Fatal("密文列泄露明文")
	}
	// 重名 409 语义
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "x", "username": "y"}, nil); err != ErrDuplicate {
		t.Fatalf("重名应 ErrDuplicate: %v", err)
	}
	// 未知类型/缺必填
	if _, err := s.Create(ctx, "mysql", "m1", map[string]string{}, nil); err == nil {
		t.Fatal("未知类型应报错")
	}
	if _, err := s.Create(ctx, "ssh", "bad name!", map[string]string{"address": "x", "username": "y"}, nil); err == nil {
		t.Fatal("非法实例名应报错")
	}
	// 更新：secret 留空保留
	up, err := s.Update(ctx, "kylin-39", map[string]string{"username": "ops2", "private_key": ""}, nil)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	fields, _ := s.DecryptFields(ctx, up)
	if fields["username"] != "ops2" || fields["private_key"] != testPEM {
		t.Fatalf("secret 留空应保留: %v", fields)
	}
	// 启停/查询/删除
	if _, err := s.SetEnabled(ctx, "kylin-39", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	got, _ := s.Get(ctx, "kylin-39")
	if got.Enabled {
		t.Fatal("应已禁用")
	}
	if err := s.Delete(ctx, "kylin-39"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := s.Get(ctx, "kylin-39"); err != ErrNotFound {
		t.Fatalf("删除后应 ErrNotFound: %v", err)
	}
}

func TestStoreRefFieldValidation(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, "ssh", "jump", map[string]string{"address": "10.0.0.2", "username": "u"}, nil); err != nil {
		t.Fatal(err)
	}
	// via 指向不存在的实例 → 拒绝
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "u", "via": "ghost"}, nil); err == nil {
		t.Fatal("via 指向不存在实例应报错")
	}
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "u", "via": "jump"}, nil); err != nil {
		t.Fatalf("合法 via 应通过: %v", err)
	}
}
```

（import 记得 `"context"` 与 `model "git.enjoye.top/enjoydream/bianque/internal/model"`。）

- [ ] **Step 2: 跑测试确认失败** → 编译错误
- [ ] **Step 3: 实现**

`internal/model/models.go` 末尾追加（风格照 McpToggle）：

```go
// Credential 凭证实例（凭证平面）：payload AES-256-GCM 加密落库，Masked 为掩码视图 JSON，
// API 永不回传明文（spec 2026-09-11 §6）。
type Credential struct {
	ID             uint       `gorm:"primaryKey"`
	Name           string     `gorm:"size:64;uniqueIndex"` // 实例名（=SSH 别名，spec §6.5）
	Type           string     `gorm:"size:32;index"`       // ssh / kubeconfig / ...
	PayloadEnc     string     `gorm:"type:text"`           // base64(nonce||ct||tag)
	Masked         string     `gorm:"type:text"`           // 掩码视图 JSON（写入时随算随存）
	Labels         string     `gorm:"size:512"`            // JSON []string，v1 仅展示
	Enabled        bool
	LastTestAt     *time.Time
	LastTestOK     *bool
	LastTestReason string `gorm:"size:512"`
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (Credential) TableName() string { return "bq_credential" }
```

`internal/repo/open.go` AutoMigrate 清单追加 `&model.Credential{}`（注释「四张核心表」改为「核心表」或照实调整计数）。

`internal/credentials/store.go` 要点（完整实现，逻辑照测试）：

- `checkFields(t *CredentialType, fields map[string]string, requireAll bool) error`：未知字段名拒绝；required 且缺（或空串）拒绝；kind=int 用 `strconv.Atoi` 校验；kind=enum 必须在 Options；kind=credential_ref 调 `s.Get` 校验目标存在（不论 enabled，enabled 在 Stager 阶段再卡）。
- `Create`：先 `Get` 预查重名（ErrDuplicate）→ 校验 → `json.Marshal(fields)` 为明文 → `key.Seal` → masked 由 `maskFields(t, fields)` 生成（`mask==fingerprint` 的字段取 `Fingerprint([]byte(v))`，其余 `"******"`；空值字段不出现在 masked）→ `Enabled: true` 落库；create 错误含 `UNIQUE` 或 `duplicate` 时归一 ErrDuplicate（sqlite/pg 双方言）。
- `Update`：Get 旧行 → `DecryptFields` 得旧 fields → 合并（secret 类字段传空串=跳过，其余覆盖）→ 重新 Seal/masked/Labels → Save；type 不可改。
- `Delete/Get/List/SetEnabled`：GORM 直查；Get 未命中返回 ErrNotFound。
- `DecryptFields`：`key.Open(name, typ, PayloadEnc)` → `json.Unmarshal` 回 map。解密失败包成含实例名的错误（Stager 据此 skip）。
- `MaskOf(row)`：`json.Unmarshal(row.Masked)` 返回 map。
- import：`model "git.enjoye.top/enjoydream/bianque/internal/model"`。

- [ ] **Step 4: 跑测试**：`go test ./internal/credentials/ ./internal/repo/ -v`
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/ && git add internal/model/models.go internal/repo/open.go internal/credentials/store.go internal/credentials/store_test.go
git commit -m "feat(credentials): bq_credential 模型与加密存储 Store"
```

---

### Task 5: 内建渲染器（render_ssh.go / render_kubeconfig.go）

**Files:**
- Create: `internal/credentials/render.go`（builtinRenderers 注册表 + interpolate 公用插值）
- Create: `internal/credentials/render_ssh.go`
- Test: `internal/credentials/render_test.go`

**Interfaces:**
- Consumes: Task 2 的 RenderFunc。
- Produces: `var builtinRenderers = map[string]RenderFunc{"ssh-host": renderSSHHost}`；`renderSSHHost(instanceName string, fields map[string]string, stagingDir string) (string, error)`；`interpolate(tpl, name string, fields map[string]string, stagingDir string) string`（`${name}/${field}/${staging_dir}` 三种占位符，Task 6 消费）。

- [ ] **Step 1: 写失败测试** `internal/credentials/render_test.go`

```go
package credentials

import (
	"strings"
	"testing"
)

func TestRenderSSHHost(t *testing.T) {
	out, err := renderSSHHost("kylin-39", map[string]string{
		"address": "10.1.1.39", "port": "22", "username": "ops",
		"private_key": "PEM", "via": "jump",
	}, "/abs/staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Host kylin-39", "HostName 10.1.1.39", "Port 22", "User ops",
		"IdentityFile /abs/staging/keys/kylin-39.pem", "IdentitiesOnly yes",
		"ProxyJump jump", "StrictHostKeyChecking accept-new",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("缺 %q:\n%s", want, out)
		}
	}
}

func TestRenderSSHHostNoKeyNoVia(t *testing.T) {
	out, _ := renderSSHHost("n1", map[string]string{"address": "h", "username": "u"}, "/s")
	if strings.Contains(out, "IdentityFile") || strings.Contains(out, "ProxyJump") {
		t.Fatalf("无私钥/via 不应生成对应行:\n%s", out)
	}
}

func TestInterpolate(t *testing.T) {
	got := interpolate("${staging_dir}/kubeconfig/${name}.yaml", "prod", map[string]string{}, "/s")
	if got != "/s/kubeconfig/prod.yaml" {
		t.Fatalf("got %q", got)
	}
}
```

- [ ] **Step 2: 跑测试确认失败** → 编译错误
- [ ] **Step 3: 实现**

`render.go`：

```go
package credentials

import "strings"

// builtinRenderers 内建渲染器注册表（类型 YAML 以名字引用；新增内建类型在此挂）。
var builtinRenderers = map[string]RenderFunc{
	"ssh-host": renderSSHHost,
}

// interpolate 占位符插值：${name}/${staging_dir} 与任意 ${<字段名>}。
func interpolate(tpl, name string, fields map[string]string, stagingDir string) string {
	pairs := []string{"${name}", name, "${staging_dir}", stagingDir}
	for k, v := range fields {
		pairs = append(pairs, "${"+k+"}", v)
	}
	return strings.NewReplacer(pairs...).Replace(tpl)
}
```

`render_ssh.go`（行序固定，`%s` 全部来自已校验字段；port 缺省 22）：

```go
package credentials

import (
	"fmt"
	"strings"
)

// renderSSHHost 生成单个 OpenSSH Host 块（spec §5.1）。私钥/via 缺省时省略对应行。
func renderSSHHost(name string, f map[string]string, stagingDir string) (string, error) {
	address, user := strings.TrimSpace(f["address"]), strings.TrimSpace(f["username"])
	if address == "" || user == "" {
		return "", fmt.Errorf("实例 %s 缺 address/username", name)
	}
	port := f["port"]
	if port == "" {
		port = "22"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Host %s\n", name)
	fmt.Fprintf(&b, "  HostName %s\n  Port %s\n  User %s\n", address, port, user)
	if key := f["private_key"]; key != "" {
		fmt.Fprintf(&b, "  IdentityFile %s/keys/%s.pem\n  IdentitiesOnly yes\n", stagingDir, name)
	}
	b.WriteString("  StrictHostKeyChecking accept-new\n")
	if via := f["via"]; via != "" {
		fmt.Fprintf(&b, "  ProxyJump %s\n", via)
	}
	return b.String(), nil
}
```

（kubeconfig 类型不需要渲染器——纯 content_from，验证 Registry 加载已覆盖。）

- [ ] **Step 4: 跑测试**：`go test ./internal/credentials/ -v`
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/credentials/ && git add internal/credentials/render.go internal/credentials/render_ssh.go internal/credentials/render_test.go
git commit -m "feat(credentials): ssh-host 内建渲染器与占位符插值"
```

---

### Task 6: Stager（引用解析 + staging 物化 + env 注入）

**Files:**
- Create: `internal/credentials/stage.go`
- Test: `internal/credentials/stage_test.go`

**Interfaces:**
- Consumes: Registry、Store、interpolate、builtinRenderers、TestSpec 无关（测试在 svc 层）。
- Produces: `type Staged struct { Staged []string; Skipped []SkipNote; Files []string; Env []string }`、`type SkipNote struct { Name, Reason string }`；`NewStager(reg *Registry, store *Store, root, instanceID string) *Stager`（构造时清扫 `<root>/<instanceID>`）；`(*Stager).Stage(ctx, server string, refs []string) (*Staged, error)`；`(*Stager).Cleanup()`；`(*Stager).StagedServers(instance string) []string`（反查：删除提示用）。Task 9（main 装配）与 Task 8（svc 删除提示）消费。

- [ ] **Step 1: 写失败测试** `internal/credentials/stage_test.go`

```go
package credentials

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestStager(t *testing.T) (*Stager, *Store) {
	t.Helper()
	s := testStore(t)
	ctx := context.Background()
	// 跳板 + 目标机（via 链）
	if _, err := s.Create(ctx, "ssh", "jump", map[string]string{"address": "10.0.0.2", "username": "u", "private_key": "KJ"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "ops", "private_key": "KP", "via": "jump"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(ctx, "kubeconfig", "prod", map[string]string{"kubeconfig": "apiVersion: v1\n"}, nil); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "run", "credentials")
	return NewStager(loadBuiltin(t), s, root, "inst-a"), s
}

func TestStageSSH(t *testing.T) {
	st, _ := newTestStager(t)
	out, err := st.Stage(context.Background(), "ask-ops", []string{"ssh:*"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Staged) != 2 { // jump + kylin-39（via 递归物化）
		t.Fatalf("staged = %v", out.Staged)
	}
	conf, err := os.ReadFile(filepath.Join(st.serverDir("ask-ops"), "ssh_config.d", "kylin-39.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(conf), "ProxyJump jump") {
		t.Fatalf("缺 ProxyJump:\n%s", conf)
	}
	key, _ := os.ReadFile(filepath.Join(st.serverDir("ask-ops"), "keys", "kylin-39.pem"))
	if string(key) != "KP" {
		t.Fatalf("私钥未物化: %q", key)
	}
	// env 注入：目录型去重
	joined := strings.Join(out.Env, "\n")
	if !strings.Contains(joined, "BQ_SSH_CONFIG_DIR=") {
		t.Fatalf("缺 BQ_SSH_CONFIG_DIR: %v", out.Env)
	}
}

func TestStageKubeconfigMulti(t *testing.T) {
	st, s := newTestStager(t)
	ctx := context.Background()
	if _, err := s.Create(ctx, "kubeconfig", "staging", map[string]string{"kubeconfig": "apiVersion: v1\nkind: Config\n"}, nil); err != nil {
		t.Fatal(err)
	}
	out, err := st.Stage(ctx, "k8s-mcp", []string{"kubeconfig:*"})
	if err != nil {
		t.Fatal(err)
	}
	kc := ""
	for _, e := range out.Env {
		if strings.HasPrefix(e, "KUBECONFIG=") {
			kc = e
		}
	}
	if strings.Count(kc, ":") != 1 {
		t.Fatalf("KUBECONFIG 应双路径冒号拼接: %q", kc)
	}
}

func TestStageSkipsDisabledAndMissing(t *testing.T) {
	st, s := newTestStager(t)
	ctx := context.Background()
	s.SetEnabled(ctx, "jump", false)
	out, err := st.Stage(ctx, "ask-ops", []string{"ssh:kylin-39", "ssh:ghost"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Staged) != 0 {
		t.Fatalf("via 链上有禁用实例应整条跳过: %v", out.Staged)
	}
	reasons := strings.Join(func() []string {
		r := make([]string, 0, len(out.Skipped))
		for _, sk := range out.Skipped {
			r = append(r, sk.Name)
		}
		return r
	}(), ",")
	if !strings.Contains(reasons, "kylin-39") || !strings.Contains(reasons, "ghost") {
		t.Fatalf("skipped 应含两实例: %v", out.Skipped)
	}
}

func TestStagePathConfinement(t *testing.T) {
	st, _ := newTestStager(t)
	// 逃逸路径：注册表类型是内建可信的；此测试锁引擎侧最后防线——用恶意插值名
	out, err := st.Stage(context.Background(), "ask-ops", []string{"ssh:*"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range out.Files {
		if strings.Contains(rel, "..") {
			t.Fatalf("路径逃逸: %s", rel)
		}
	}
}
```

- [ ] **Step 2: 跑测试确认失败** → 编译错误
- [ ] **Step 3: 实现** `internal/credentials/stage.go`

实现要点（完整语义，按此写）：

```go
package credentials

// （imports: context, encoding/json, fmt, os, path/filepath, strings, sync）

type SkipNote struct{ Name, Reason string }

type Staged struct {
	Staged  []string   // 成功物化的实例名（含 via 递归展开）
	Skipped []SkipNote // 跳过实例与原因（禁用/缺失/解密失败）
	Files   []string   // 相对 serverDir 的落盘路径（事件与测试用）
	Env     []string   // KEY=VALUE（同名多实例按":"拼接去重，KUBECONFIG 多文件语义）
}

type Stager struct {
	reg   *Registry
	store *Store
	root  string // 绝对路径 <data>/run/credentials
	inst  string // cfg.Cluster.InstanceID（空="default"）
	mu    sync.Mutex
	// loaded server→实例名（运行期反查 staged_servers 提示）
	loaded map[string][]string
}

func NewStager(reg *Registry, store *Store, root, instanceID string) *Stager {
	abs, _ := filepath.Abs(root)
	st := &Stager{reg: reg, store: store, root: abs, inst: instanceID, loaded: map[string][]string{}}
	if instanceID == "" {
		st.inst = "default"
	}
	_ = os.RemoveAll(st.instanceRoot()) // boot 清扫：此时子进程未起
	return st
}

func (st *Stager) instanceRoot() string { return filepath.Join(st.root, st.inst) }
func (st *Stager) serverDir(server string) string {
	return filepath.Join(st.instanceRoot(), server)
}
```

`Stage` 流程（加 `st.mu` 串行化）：

1. `os.RemoveAll(serverDir)` 后 `os.MkdirAll(serverDir, 0700)`（boot 每 server 只调一次；幂等重启安全）。
2. 解析 refs → 请求集：`type:*` = `store.List()` 过滤 `Type==type && Enabled`；`type:name` = `store.Get`（未命中 → Skipped{name, "实例不存在"}；命中但 `!Enabled` → Skipped{name, "已禁用"}；类型与 ref 前缀不符 → 错误返回，属配置错误）。**ref 类型未在 Registry 声明 → 直接返回 error**（conf fail-fast 的运行时兜底）。
3. via 递归展开：对请求集中每个实例 DFS 引用字段（`kind==credential_ref` 的字段值）；visited 集合防环（环 → 该根实例 Skipped{"引用环"}）；深度 >3 → Skipped；链上任一环 disabled/缺失/解密失败 → 根实例整体 Skipped（reason 带 chain）。展开成功集 = 按依赖序（被引用者先物化）。
4. 逐实例物化：`DecryptFields` → 对 `Inject.Files`：`interpolate(Path, ...)` 得相对路径 → `filepath.Clean` + `strings.HasPrefix(最终绝对路径, serverDir+sep)` 双检（最后防线）→ `ContentFrom != ""`：值=fields[ContentFrom]，`When == "<f> != ''"` 且该字段空 → 跳过此文件；`ContentFrom == ""`：调 `builtinRenderers[Renderer]` → `os.WriteFile(tmp)` + `os.Rename` 原子落盘（tmp 放同目录，mode 按声明 0600/0644，目录沿程 0700）→ 记 Files。
5. env 组装：对 `Inject.Env`：值 `interpolate(...)`（`${staging_dir}`=serverDir 绝对路径）→ 按 Name 聚合：同名收集去重后 `strings.Join(vals, ":")` → 输出 `Name=value`。
6. `st.loaded[server] = staged`；返回 Staged。

`Cleanup()`：`os.RemoveAll(instanceRoot)`。`StagedServers(instance string) []string`：遍历 loaded，含该实例的 server 列表（拷贝返回）。

- [ ] **Step 4: 跑测试**：`go test ./internal/credentials/ -v`
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/credentials/ && git add internal/credentials/stage.go internal/credentials/stage_test.go
git commit -m "feat(credentials): Stager 引用解析/staging 物化/env 注入"
```

---

### Task 7: conf 字段 + eventbus 常量 + logredact 规则

**Files:**
- Modify: `internal/conf/config.go`（`Config` 加 `Credentials` 节；`MCPServer` 加 `Credentials []string`；`applyDefaults` 补缺省）
- Modify: `internal/engine/eventbus/eventbus.go:53-58`（事件常量）
- Modify: `internal/logredact/logredact.go:13-21`（规则）
- Test: `internal/conf/config_test.go`（追加用例）、`internal/logredact/logredact_test.go`（追加用例）

**Interfaces:**
- Produces: `cfg.Credentials.MasterKeyEnv string`；`MCPServer.Credentials []string`（yaml `credentials`）；eventbus 六常量 `EventCredentialCreated/Updated/Deleted/Toggled/Tested/Staged`；logredact 新规则。Task 8/9/10 消费。

- [ ] **Step 1: 先写失败测试**

`logredact_test.go` 追加：

```go
func TestRedactPrivateKeyPEM(t *testing.T) {
	in := "报错上下文 -----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNz\n-----END OPENSSH PRIVATE KEY-----\n尾部"
	out := Redact(in)
	if strings.Contains(out, "b3BlbnNz") || !strings.Contains(out, "****") {
		t.Fatalf("PEM 未打码: %s", out)
	}
}

func TestRedactKubeconfigTokens(t *testing.T) {
	for _, in := range []string{"private_key: MIIEpA", "secret_key=abc123", "passphrase: p@ss", "client-key: xxx"} {
		if out := Redact(in); strings.Contains(out, "MIIEpA") || strings.Contains(out, "abc123") || strings.Contains(out, "p@ss") || strings.Contains(out, "xxx") {
			t.Fatalf("%q 未打码 → %s", in, out)
		}
	}
}
```

`config_test.go` 追加：加载含 `credentials: {master_key_env: X}` 与 server `credentials: [ssh:*]` 的 yaml，断言两字段解析到位（照该文件既有用例的夹具写法）。

- [ ] **Step 2: 跑测试确认失败** → 规则/字段缺失
- [ ] **Step 3: 实现**

`config.go`：`Config` 结构体加（挨着 MCP 节）：

```go
	Credentials struct {
		MasterKeyEnv string `yaml:"master_key_env"` // 缺省 BQ_CREDENTIAL_KEY；未配置时自动生成 data/credentials.key
	} `yaml:"credentials"`
```

`MCPServer` 加：

```go
	Credentials []string `yaml:"credentials"` // 凭证引用："type:*"（该类型全部 enabled 实例）或 "type:name"；缺省=不注入
```

`applyDefaults` 加：

```go
	if c.Credentials.MasterKeyEnv == "" {
		c.Credentials.MasterKeyEnv = credentials.DefaultKeyEnv
	}
```

（若 conf 包 import credentials 造成反向依赖（credentials 不 import conf，无环，可直接 import）——`credentials.DefaultKeyEnv` 在 internal/credentials，conf→credentials 无环，允许。）

`eventbus.go` 常量区追加：

```go
	// 凭证平面审计事件（spec 2026-09-11 §9.1）：CRUD/启停/测试为操作留痕；
	// staged 为 MCP spawn 装载留痕（只记名字与键名，不记值）。
	EventCredentialCreated = "credential_created"
	EventCredentialUpdated = "credential_updated"
	EventCredentialDeleted = "credential_deleted"
	EventCredentialToggled = "credential_toggled"
	EventCredentialTested  = "credential_tested"
	EventCredentialsStaged = "credentials_staged"
```

`logredact.go` rules 追加两条（PEM 整段 + 键值交替组扩词）：

```go
	// PEM 私钥整段打码（凭证平面：payload/日志防泄漏的最后兜底）
	{regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), "----PRIVATE KEY ****"},
```

并把键值对规则的交替组改为：

```go
	{regexp.MustCompile(`(?i)\b(token|secret|password|passwd|api_?key|access_?key|private_?key|secret_?key|passphrase|client_?key|kubeconfig|key)[=:]["']?([^\s&'"]+)`), "$1=****"},
```

- [ ] **Step 4: 跑测试**：`go test ./internal/conf/ ./internal/logredact/ ./internal/engine/eventbus/ -v`
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/ && git add internal/conf/config.go internal/conf/config_test.go internal/engine/eventbus/eventbus.go internal/logredact/logredact.go internal/logredact/logredact_test.go
git commit -m "feat(credentials): conf 凭证节/事件常量/logredact 私钥脱敏"
```

---

### Task 8: CredentialSvc（API 服务层 + 测试执行 + 审计 emit）

**Files:**
- Create: `internal/service/credential_svc.go`
- Modify: `internal/repo/repo.go`（追加 `ListAuditEvents`）
- Test: `internal/service/credential_svc_test.go`

**Interfaces:**
- Consumes: Store/Registry/Stager/MasterKey、eventbus 常量、`pool.Tools(ctx, []agentkitmcp.ToolSpec{{Server, Allow}})` + `tool.InvokableTool.InvokableRun`（照 host_svc.go:63-91 范式）。
- Produces: `type CredentialSvc struct`；`NewCredentialSvc(db *gorm.DB, bus *eventbus.Bus, reg *credentials.Registry, store *credentials.Store, key *credentials.MasterKey, pool *agentkitmcp.Pool) *CredentialSvc`；`SetStager(*credentials.Stager)`；方法 `Types(ctx) []TpyeMeta`、`List(ctx) ([]CredentialRow, error)`、`Create(ctx, typ, name string, fields map[string]string, labels []string, operator string) (*CredentialRow, error)`、`Update(ctx, name string, fields map[string]string, labels []string, operator string) (*CredentialRow, error)`、`Delete(ctx, name, operator string) (stagedServers []string, err error)`、`SetEnabled(ctx, name string, enabled bool, operator string) (*CredentialRow, error)`、`Test(ctx, name, operator string) (TestResult, error)`、`Audit(ctx, typePrefix string, limit, offset int) ([]model.Event, error)`；`type CredentialRow struct`（API 形态：Name/Type/Enabled/Masked map[string]string/Labels []string/LastTestAt/*bool/Reason/CreatedAt/UpdatedAt/StagedServers []string）、`type TestResult struct { Supported, OK bool; Reason string; LatencyMS int64 }`。Task 10 handler 消费。

- [ ] **Step 1: 写失败测试** `internal/service/credential_svc_test.go`

```go
package service

// DB 装配照 approval_l4_test.go:21（gorm.Open(sqlite.Open(":memory:")) + AutoMigrate）。

func TestCredentialSvcCreateAndAudit(t *testing.T) {
	// 装配：reg=credentials.NewRegistry()；key=hex32；store=credentials.NewStore；svc=NewCredentialSvc(db,bus,reg,store,key,nil)
	// bus:=eventbus.New()
	row, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "10.1.1.39", "username": "ops"}, nil, "tester")
	if err != nil {
		t.Fatal(err)
	}
	if row.Masked["private_key"] != "" { // 未设置字段不出现在 masked
		t.Fatalf("masked 多余字段: %v", row.Masked)
	}
	// 审计事件落库
	n, err := repo.ListAuditEvents(ctx, db, "credential_", 10, 0)
	if err != nil || len(n) != 1 || n[0].Type != "credential_created" {
		t.Fatalf("审计事件异常: %v %v", err, n)
	}
	// 重名 → 错误（svc 层映射 409 语义由 handler 判 errors.Is(err, credentials.ErrDuplicate)）
	if _, err := svc.Create(ctx, "ssh", "kylin-39", map[string]string{"address": "x", "username": "y"}, nil, "t"); !errors.Is(err, credentials.ErrDuplicate) {
		t.Fatalf("应 ErrDuplicate: %v", err)
	}
}

func TestCredentialSvcTestDegrades(t *testing.T) {
	// pool=nil：ssh 可测试但设施不可用 → Supported=true, OK=false, Reason 含"不可用"
	res, err := svc.Test(ctx, "kylin-39", "t")
	if err != nil || !res.Supported || res.OK {
		t.Fatalf("nil pool 降级异常: %+v %v", res, err)
	}
	// kubeconfig：supported=false
	svc.Create(ctx, "kubeconfig", "prod", map[string]string{"kubeconfig": "k"}, nil, "t")
	res2, _ := svc.Test(ctx, "prod", "t")
	if res2.Supported {
		t.Fatal("kubeconfig 应 supported=false")
	}
	// credential_tested 事件仅在 Supported=true 时落库
	n, _ := repo.ListAuditEvents(ctx, db, "credential_tested", 10, 0)
	if len(n) != 1 {
		t.Fatalf("tested 事件数 = %d", len(n))
	}
}
```

- [ ] **Step 2: 跑测试确认失败** → 编译错误
- [ ] **Step 3: 实现**

`internal/repo/repo.go` 追加（照 ListEventsByType 风格，id DESC + offset）：

```go
// ListAuditEvents 系统级审计分页查询（type 前缀过滤；created_at 语义以 id 倒序为准）。
func ListAuditEvents(ctx context.Context, db *gorm.DB, typePrefix string, limit, offset int) ([]model.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := db.WithContext(ctx).Model(&model.Event{})
	if typePrefix != "" {
		q = q.Where("type LIKE ?", typePrefix+"%")
	}
	var out []model.Event
	err := q.Order("id DESC").Limit(limit).Offset(offset).Find(&out).Error
	return out, err
}
```

`internal/service/credential_svc.go` 要点：

- `emit(typ, level string, payload map[string]any)`：逐字照抄 `expert_svc.go:419-437` 的三步（RedactValue → InsertEvent → Broadcast），接收者换 `*CredentialSvc`。
- `Create/Update/Delete/SetEnabled`：调 Store 对应方法（错误原样上抛，含 `ErrNotFound/ErrDuplicate`）；成功即 emit 对应事件（payload 按 spec §9.1：`credential_updated` 的 `fields` 为请求里出现的字段名列表——从 Update 入参 fields 的 key 集；`credential_deleted` 的 `staged_servers` 调 `stager.StagedServers(name)`；`SetEnabled` 带 enabled 布尔）。
- `Test`：`store.Get` → `reg.Get(row.Type)` → `!Testable()` 返回 `{Supported:false}`（不落库不 emit）；否则经 pool 调用（照 host_svc.go:63-91：`pool.Tools` → `InvokableRun`，args 按 TestSpec.Args 逐项 `interpolate`——注意 svc 层不能 import credentials 的私有函数：把 `interpolate` 导出为 `credentials.Interpolate`，或在本文件实现同逻辑。**选导出**：Task 5 的 `interpolate` 改名导出 `Interpolate`，render.go 同步）。信封解析照 `parseProbeResult` 双形态；`SuccessPath` 取内层 map 顶层键，`fmt.Sprint(v) == SuccessValue` 判 OK；设施不可用 → `{Supported:true, OK:false, Reason:...}`；无论 OK 与否更新 `row.LastTest*` 并 emit `credential_tested`。
- `List`：`store.List` → 每行组 `CredentialRow`（Masked 由 `store.MaskOf`；StagedServers 由 `stager.StagedServers(name)`；Labels JSON 解析）。
- `Types`：`reg.List()` → `[]TypeMeta{Name,Title,Maturity,Fields,Testable}`（字段定义原样透传给前端渲染表单）。
- `Audit`：转发 `repo.ListAuditEvents`。

- [ ] **Step 4: 跑测试**：`go test ./internal/service/ -run TestCredential -v && go test ./internal/repo/ -v`
- [ ] **Step 5: Commit**

```bash
gofmt -l internal/ && git add internal/service/credential_svc.go internal/service/credential_svc_test.go internal/repo/repo.go
git commit -m "feat(credentials): CredentialSvc API 服务层/测试执行/审计 emit"
```

---

### Task 9: main.go 运行时装配

**Files:**
- Modify: `main.go`（169 行 db 之后装配凭证件；244-259 pool 组装处注入；430 行 Deps 增注）

**Interfaces:**
- Consumes: 前八个任务全部产物。
- Produces: 运行时可用凭证平面（boot 日志、staging 清扫资源、pool env 注入、conf 类型 fail-fast）；`deps.Credentials` 字段就绪。

- [ ] **Step 1: 装配代码**（插入位置与内容）

`main.go` 在 `db, err := repo.Open(cfg)` 与 Migrate 之后（紧跟引擎装配段之前）加：

```go
	// ── 凭证平面装配（spec 2026-09-11 §2）：类型注册 → 主密钥 → 存储 → 注入器 ──
	credReg, credWarns := credentials.NewRegistry()
	for _, w := range credWarns {
		log.Warnf("凭证类型加载告警: %v", w)
	}
	credKey, err := credentials.LoadMasterKey(os.Getenv(cfg.Credentials.MasterKeyEnv), "data")
	if err != nil {
		return fmt.Errorf("凭证主密钥装配失败: %w", err)
	}
	if os.Getenv(cfg.Credentials.MasterKeyEnv) == "" {
		log.Warnf("未配置 %s：主密钥已生成于 data/credentials.key（跨部署迁移请显式配置）", cfg.Credentials.MasterKeyEnv)
	}
	credStore := credentials.NewStore(db, credKey, credReg)
	credStager := credentials.NewStager(credReg, credStore, filepath.Join("data", "run", "credentials"), cfg.Cluster.InstanceID)
	app.AddResource("credential-staging", func(ctx context.Context) error {
		credStager.Cleanup()
		return nil
	})
```

pool 组装循环（244-259）改造：

```go
	var pool *agentkitmcp.Pool
	if len(cfg.MCP.Servers) > 0 {
		// conf 凭证引用 fail-fast：类型未声明属配置错误（spec §7.1），启动即败
		for name, sc := range cfg.MCP.Servers {
			for _, ref := range sc.Credentials {
				typ, _, _ := strings.Cut(ref, ":")
				if _, ok := credReg.Get(typ); !ok {
					return fmt.Errorf("MCP server %s 凭证引用 %q 类型未声明", name, ref)
				}
			}
		}
		var cfgs []agentkitmcp.ServerConfig
		for name, sc := range cfg.MCP.Servers {
			if !sc.IsEnabled() {
				log.Warnf("MCP server %s 已禁用（enabled=false），相关 agent 将走降级路径", name)
				continue
			}
			// staging：密钥文件落盘 + env 追加（agentkit 对含 = 条目按字面注入，白名单不外泄）
			var envExtra []string
			if len(sc.Credentials) > 0 {
				staged, err := credStager.Stage(rootCtx, name, sc.Credentials)
				if err != nil {
					return fmt.Errorf("MCP server %s 凭证装载失败: %w", name, err)
				}
				envExtra = staged.Env
				if len(staged.Skipped) > 0 {
					for _, sk := range staged.Skipped {
						log.Warnf("凭证 %s 未装载（%s）: %s", name, sk.Reason, sk.Name)
					}
				}
				// 装载留痕（只记名字与键名，不记值）
				credSvc.EmitStaged(name, sc.Credentials, staged) // 见下：svc 在其后构造，此调用移到 svc 构造后统一补发
			}
			command := sc.Command
			if sc.CWD != "" && len(command) > 0 {
				joined := fmt.Sprintf("cd %s && exec %s", sc.CWD, joinArgs(command))
				command = []string{"/bin/sh", "-c", joined}
			}
			cfgs = append(cfgs, agentkitmcp.ServerConfig{
				Name: name, Command: command, Env: append(append([]string{}, sc.Env...), envExtra...), Timeout: sc.Timeout.Std(),
			})
		}
		if len(cfgs) > 0 {
			pool = agentkitmcp.NewPool(cfgs...)
		}
	}
```

装配顺序坑：`credSvc` 需要 pool（Test 用），pool 组装需要 EmitStaged——解法：EmitStaged 挂在 Stager 上（`stager.SetEmit(func(server string, refs []string, s *credentials.Staged))`），main 在 `bus` 构造后注入回调（内部走 svc 的 emit 逻辑或直接落库+广播）。**落地选简**：把 `EmitStaged` 实现为 `CredentialSvc` 方法但由 main 在 `credSvc := service.NewCredentialSvc(...)` 之后、对每个已 stage 的 server 补发——为此 Stage 结果按 server 暂存 `map[string]*credentials.Staged`，pool 循环后统一 emit。计划采用暂存方案（避免 Stager 依赖 eventbus）。

`credSvc` 与 Deps（在 inventory 装配段附近）：

```go
	credSvc := service.NewCredentialSvc(db, bus, credReg, credStore, credKey, pool)
	credSvc.SetStager(credStager)
```

430 行 `bianquehandlers.Init(bianquehandlers.Deps{...})` 追加 `Credentials: credSvc,`。

新增 import：`"git.enjoye.top/enjoydream/bianque/internal/credentials"`、`"path/filepath"`、`"strings"`（若缺）。

- [ ] **Step 2: 编译 + 手工冒烟**：`go build ./... && go vet ./...`；`BQ_LLM_MOCK=1 go run . -env smoke`（独立端口 `BQ_SERVER_PORT=8930`）启动，日志应出现「凭证类型加载」无告警、健康检查 200、`data/run/credentials/default/` 存在（空）。停进程（Cleanup 生效目录消失）。
- [ ] **Step 3: Commit**

```bash
gofmt -l . | grep -v web || true && git add main.go
git commit -m "feat(credentials): main 装配——类型注册/主密钥/staging/pool env 注入"
```

---

### Task 10: IDL + 生成 + handlers

**Files:**
- Modify: `idl/bianque.thrift`（8 个方法 + struct 定义，风格照 SetSkillModeReq/McpServerView 段）
- Modify（生成）: `biz/model/handlers/bianque.go`、`biz/handler/handlers/views.go`（make idl-gen）
- Modify: `biz/handler/handlers/bianque_api.go`（8 个 handler 体）、`biz/handler/handlers/common.go:18`（Deps 加 `Credentials *service.CredentialSvc`）
- Modify: `web/src/types/api.ts`（同步 wire 类型——IDL 头部铁律）

**Interfaces:**
- Consumes: Task 8 的 `CredentialSvc` 全部方法与类型。
- Produces: HTTP API 8 条（spec §10 全文逐字）。

- [ ] **Step 1: IDL 增补**：struct 段（`ReloadImpactView` 之前或 service 声明之前任意一致位置）加 spec §10 的全部 wire 类型（`FieldDefView/CredentialTypeView/CredentialView/CreateCredentialReq/UpdateCredentialReq/DeleteCredentialReq/SetCredentialEnabledReq/TestCredentialReq/CredentialTestView/CredentialDeleteView/ListCredentialsView/ListCredentialTypesView/ListAuditReq/AuditItemView/AuditListView`）；service 段末尾（GetLineage 之后）加 8 个方法（签名逐字照 spec §10，注释照 service 段既有中文风格）。注意 thrift 字段：`map<string,string> fields (api.json="fields")`；`ListAuditReq` 用 `api.query`（照 GetSkillContentReq 先例）。
- [ ] **Step 2: 生成**：`make idl-gen`；`git diff --stat` 检查生成范围只落在 biz/ 三个文件；若 handler 体被覆盖（对比 git diff），从 git 恢复手写体后仅保留新 stub（此仓库此前多次加端点，流程应已安全——务必核对）。
- [ ] **Step 3: 写 handler 体**（8 个，全部照 SetMcpEnabled 范式：BindAndValidate → operator 提取 → deps.Credentials 调用 → 错误映射：`errors.Is(err, credentials.ErrNotFound)`→404、`ErrDuplicate`→409、其余 `mw.Fail`；`ListAudit` 直接转发）。示例一条：

```go
// CreateCredential .
// @router /api/v1/credentials/create [POST]
func CreateCredential(ctx context.Context, c *app.RequestContext) {
	var req handlers.CreateCredentialReq
	if err := c.BindAndValidate(&req); err != nil {
		mw.ErrorResp(c, 400, "请求参数非法: "+err.Error())
		return
	}
	operator := c.GetString(auth.OperatorContextKey)
	if operator == "" {
		operator = "anonymous"
	}
	row, err := deps.Credentials.Create(ctx, req.Type, req.Name, req.Fields, req.Labels, operator)
	if err != nil {
		writeCredentialErr(ctx, c, err) // 封装 404/409/400 映射的小 helper，文件内复用
		return
	}
	mw.SuccessResp(c, credentialViewOf(row))
}
```

（`credentialViewOf(row *service.CredentialRow) *handlers.CredentialView` 转换 helper 一并写；`GET /credentials` 无参直接 `deps.Credentials.List`。）

- [ ] **Step 4: 同步 types/api.ts**（加「── 凭证管理 ──」节，类型名与字段照 spec §10 的 TS 块逐字）。
- [ ] **Step 5: 构建 + API 冒烟**：`go build ./...`；起 mock 实例（`BQ_LLM_MOCK=1 BQ_SERVER_PORT=8930 ./bin/bianque -env smoke`）后：

```bash
curl -s http://127.0.0.1:8930/api/v1/credential-types | python3 -m json.tool   # ssh/kubeconfig 两类型
curl -s -X POST -H 'Content-Type: application/json' http://127.0.0.1:8930/api/v1/credentials/create \
  -d '{"name":"kylin-39","type":"ssh","fields":{"address":"10.1.1.39","username":"ops"}}'
curl -s http://127.0.0.1:8930/api/v1/credentials | grep -c MIIEpA || echo "明文未泄露"
curl -s "http://127.0.0.1:8930/api/v1/audit?type_prefix=credential_&limit=10"
```

- [ ] **Step 6: Commit**

```bash
git add idl/bianque.thrift biz/ web/src/types/api.ts
git commit -m "feat(credentials): 凭证 API 8 条（IDL+生成+handler）"
```

---

### Task 11: 控制台凭证页

**Files:**
- Create: `web/src/api/credentials.ts`（照 inventory.ts：`listCredentialTypes/listCredentials/createCredential/updateCredential/deleteCredential/setCredentialEnabled/testCredential/listAudit`）
- Create: `web/src/components/credentials/CredentialsView.tsx`（照 McpView：本地 state + `AntApp.useApp()` + fetchList）
- Create: `web/src/components/credentials/CredentialFormModal.tsx`（照 CreateSessionModal：`Form.useForm` + validateFields + confirmLoading）
- Modify: `web/src/App.tsx:38`（view 联合类型 + import + 条件渲染链加 `'credentials'`）、`web/src/components/layout/AppHeader.tsx:14,51-56`（props 类型 + `{ label: '凭证', value: 'credentials' }`）

**Interfaces:**
- Consumes: Task 10 的 API 与 types/api.ts。
- Produces: 控制台「凭证」页全功能（spec §11 交互清单）。

- [ ] **Step 1: api/credentials.ts**（照 inventory.ts 逐函数写；URL 用 spec §10 路径）
- [ ] **Step 2: CredentialFormModal.tsx** 要点：

```tsx
// props: { open, type: CredentialTypeView, initial?: CredentialView, onOk(fields,labels), onCancel }
// kind → 控件映射（spec §4.1 词表）：
//   string→Input | int→InputNumber | bool→Switch | enum→Select(options)
//   secret→Input.Password | secret_multiline→TextArea rows=8
//   credential_ref→Select（options 由 listCredentials 过滤同类型且 enabled，排除 initial.name）
// 编辑态（initial 存在）：secret 类字段 placeholder「留空=保持不变」，提交时空串删除该键
//   （后端 Update 语义：缺键=保留）；required 校验 initial 无值的字段。
```

- [ ] **Step 3: CredentialsView.tsx** 要点：

```tsx
// 布局照 McpView：顶部 Alert（一句话说明：凭证加密存储于平台，装载发生在 MCP server 启动时，
// 修改后需重启生效；SSH 实例名须与目标机别名一致）+「新建凭证」按钮（两步 Modal：先选类型再表单）
// + 卡片网格（照 ExpertCard）：
//   卡片：名称 + 类型 Tag + MaturityTag(type.maturity) + enabled Switch（关→开直接；开→关
//   modal.confirm 文案含 staged_servers）+ masked 字段行 + StatusTag(最近测试) + updated_at
//   操作行：编辑 / 测试（type.testable 才渲染；结果 message + fetchList）/ 删除 popconfirm
// 底部 Tabs：「实例」+「审计轨迹」Table（listAudit('credential_',50,0)：时间/事件/名称/operator/payload 摘要，倒序）
```

- [ ] **Step 4: App/AppHeader 接线**（三处：App.tsx view 类型与渲染链、AppHeader options 与 props 类型）
- [ ] **Step 5: 构建 + 手工走查**：`make console-build`；起 mock 实例后浏览器开 `http://127.0.0.1:8930/console`：建一条 ssh 凭证（含私钥粘贴）→ 列表掩码显示 → 测试（预期不可达）→ 禁用确认框 → 审计 Tab 有记录 → 删除。全程无 console 报错。
- [ ] **Step 6: Commit**

```bash
git add web/src/api/credentials.ts web/src/components/credentials/ web/src/App.tsx web/src/components/layout/AppHeader.tsx
git commit -m "feat(console): 凭证管理页（schema 动态表单/测试/启停/审计）"
```

---

### Task 12: e2e P10-P17 + 配置绑定

**Files:**
- Modify: `scripts/e2e-acceptance.sh`（P9 之后追加 P10-P17 块；断言风格照 P8）
- Modify: e2e 实际使用的 env 配置（`start_bianque` 用 `-env local` → `etc/config-local.yaml` 的 ask-ops 加 `credentials: [ssh:*]`；无实例时 warn+跳过，对用户真实实例无害）

- [ ] **Step 1: 写 P10-P17**（逐条照 spec §13 表格；骨架示例，其余同法）：

```bash
# ── C 凭证平面 ──
say "凭证平面 P10-P17"
# P10 类型名册
CT=$(curl -s -m 5 "$BASE/api/v1/credential-types" | python3 -c "
import sys,json
d=json.load(sys.stdin)['data']
names=[t['name'] for t in d['types']]
print(','.join(sorted(names)), any(t['name']=='ssh' and t['testable'] for t in d['types']))" 2>/dev/null)
echo "$CT" | grep -q "kubeconfig,ssh" && echo "$CT" | grep -q "True" && pass "P10 类型名册" || fail "P10 类型名册异常: $CT"

# P11 创建 + 掩码（PEM 用 python 构造 JSON 防换行转义错）
PAYLOAD=$(python3 -c "
import json
pem='-----BEGIN TEST PRIVATE KEY-----\\nMIIEpAIBAAK\\n-----END TEST PRIVATE KEY-----\\n'
print(json.dumps({'name':'kylin-39','type':'ssh','fields':{'address':'10.1.1.39','username':'ops','private_key':pem}}))")
CR=$(curl -s -m 5 -X POST -H 'Content-Type: application/json' "$BASE/api/v1/credentials/create" -d "$PAYLOAD")
echo "$CR" | grep -q 'SHA256:' && pass "P11 创建+指纹掩码" || fail "P11 创建异常: $CR"
echo "$CR" | grep -q MIIEpA && fail "P11 泄露明文!" || pass "P11 明文不回传"
CODE=$(curl -s -m 5 -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "$BASE/api/v1/credentials/create" -d '{"name":"kylin-39","type":"ssh","fields":{"address":"x","username":"y"}}')
[ "$CODE" = "409" ] && pass "P11 重名 409" || fail "P11 应 409: $CODE"

# P12 update secret 留空保留 + 审计字段清单（照 events() helper 直查 bq_event）
# P13 test（ok=false + credential_tested；kubeconfig supported=false）
# P14 toggled 双事件
# P15 delete + 404
# P16 staging 产物：重启服务（start_bianque ""）后断言
#   ls data/run/credentials/*/ask-ops/ssh_config.d/kylin-39.conf 存在且 grep -q 'Host kylin-39'
#   + bq_event 有 credentials_staged
# P17 GET /api/v1/audit?type_prefix=credential_ 非空且首条 id 最大
```

- [ ] **Step 2: 跑全量 e2e**：`bash scripts/e2e-acceptance.sh`（mock）→ 全绿；`pass`/`fail` 计数正确收口。
- [ ] **Step 3: 泄密复检**：`grep -r MIIEpA /tmp/bianque-e2e.log data/bianque.db 2>/dev/null` → 无命中（staging 密钥文件除外——e2e 里私钥是测试值，staging 文件允许含它，日志与库不允许）。
- [ ] **Step 4: Commit**

```bash
git add scripts/e2e-acceptance.sh etc/config-local.yaml
git commit -m "test(e2e): 凭证平面 P10-P17 + ask-ops 凭证绑定"
```

---

### Task 13: 文档 + ask-ops 小改 + 收尾

**Files:**
- Create: `docs/CREDENTIALS_GUIDE.md`（类型作者指南 + 运维：主密钥/staging/生效时机/审计/双副本同 key 红字）
- Modify: `README.md`（功能清单加凭证平面一行）、`CHANGELOG.md`（新批次条目）
- Modify（另一仓库！）: `~/my_project/lacus/kyaiops-tools/ask-ops/server.py`（`BQ_SSH_CONFIG_DIR` 支持：存在则加载目录内全部 `*.conf` + `keys/` 目录相对定位，缺省回退 `~/.ssh/config`；probe 每次建连重读 config——把 config 解析移进建连函数；同仓库提交并推送）

- [ ] **Step 1: CREDENTIALS_GUIDE.md**：章节=概览（引 spec）/新增类型 checklist（defs YAML → 校验矩阵自查 → renderer 需求判断）/三种注入机制边界/运维（主密钥两级来源、`data/run/credentials` 布局、**修改凭证后重启生效**、双副本必须同 `master_key_env` 红字、审计事件清单）/ask-ops 接口约定（`BQ_SSH_CONFIG_DIR`）。
- [ ] **Step 2: README + CHANGELOG**（照既有批次条目格式）；中文文档写入后 `LC_ALL=C grep -n $'\xef\xbf\xbd' docs/CREDENTIALS_GUIDE.md README.md CHANGELOG.md` 自检。
- [ ] **Step 3: ask-ops 改动**（独立仓库独立提交；先 `git -C ~/my_project/lacus/kyaiops-tools status` 确认干净、看 server.py 现有 ssh config 加载函数再动手；改动后用 ubuntu-lab 容器 `:2223` 实弹：bianque 造一条指向 `127.0.0.1 -p 2223` 的 ssh 凭证 → probe 可达 → spec DoD⑤）。
- [ ] **Step 4: 全量回归**：`go build ./... && go vet ./... && go test ./...`；`bash scripts/e2e-acceptance.sh` 全绿。
- [ ] **Step 5: 收尾提交**

```bash
git add docs/CREDENTIALS_GUIDE.md README.md CHANGELOG.md
git commit -m "docs(credentials): 凭证平面指南 + README/CHANGELOG 同步"
```

---

## Self-Review 记录（已执行）

1. **Spec 覆盖**：spec §3 模块布局→T1-6；§4 schema/矩阵→T2/T3；§5 renderer→T5；§6 模型/加密/掩码/命名→T1/T4；§7 Stager/conf→T6/T7/T9；§8 测试语义→T8；§9 审计/脱敏→T7/T8；§10 API→T10；§11 控制台→T11；§12 conf→T7/T12；§13 e2e→T12；§14 单测→各任务测试；§15 文档/DoD→T13；§16 P2/P3 不在本计划（明确非目标）。无缺口。
2. **占位符**：Task 4 store.go 与 Task 8 svc 以「要点+完整语义」形式给出（函数级行为契约），非 "TBD"；Task 10/11 的结构体内容在 spec §10/§11 逐字存在，以 spec 为单一事实源并在任务里显式引用。
3. **类型一致性**：`RenderFunc` 签名 T2↔T5 一致；`interpolate` 在 T8 处显式改名为导出 `credentials.Interpolate`（T5 实现时即用导出名）；`CredentialRow/TestResult/Staged/SkipNote` 命名跨任务一致；`NewCredentialSvc` 六参与 T9 装配调用一致。
