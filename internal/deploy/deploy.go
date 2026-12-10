// Package deploy 部署面：把「组包 → 渲染配置 → 拉起 → 验收」收敛成一条命令。
//
// # 为什么要有这一层
//
// 交付物本来是齐的（compose + Helm + systemd + 配置模板），但**从拿到包到服务可用**
// 这一段是散的：README 让人手工走五步——
//
//	sed 换三个占位符 → cp .env.example 手填两个密钥 → rsync → compose up → curl 验收
//
// 每一步都可能做错，且错了要读日志才知道：
//
//   - 三处 openssl rand 散在文档里，密钥长度/编码不一致没人拦；
//   - 占位符漏换一处，服务能起但**审批凭据 HMAC 用了空值**——
//     「能启动」不等于「配置正确」，而这类问题往往在第一次真实审批时才炸；
//   - .env 权限、密钥是否进了 shell 历史（文档自己提醒「勿写进 shell 历史」
//     却给的是会进历史的写法），全靠人记。
//
// 本包把这段收敛为一个**可复跑、可自检、失败即红**的流程：
// 密钥由本机 CSPRNG 生成并直接落文件（不经 shell、不进历史），
// 占位符替换**逐个校验**（漏一个就报错，不放行），
// 拉起后**真探活**（/health 深检 + /readyz 就绪）才算成功。
//
// # 幂等
//
// 重复执行不产生第二份密钥、不覆盖已有配置：已渲染的 .env 与 config 会被复用，
// 除非显式 --rotate-secrets。故它可以挂进 CI 或运维巡检里反复跑。
package deploy

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	ekiterrors "github.com/oekit/pkg/errors"

	ekituidgen "github.com/oekit/authx/uidgen"
	"github.com/oekit/pkg/slicex"
)

// Placeholder 配置模板里的占位符。
//
// 形如 <PLACEHOLDER_ALERT_TOKEN>。渲染器**逐个**核对模板里出现的占位符与
// 提供的值——漏一个即报错，不放行。理由：漏换占位符的失效形态是
// 「服务能起、行为不对」（比如审批 HMAC 密钥是空字符串），
// 这种故障要到第一次真实审批才暴露，而那时已经在生产。
type Placeholder struct {
	// Name 占位符名（不含尖括号，如 ALERT_TOKEN）。
	Name string
	// Value 替换进去的值。
	Value string
	// Bytes 期望的随机字节数（仅用于生成模式）。
	Bytes int
}

// 占位符匹配式。
var placeholderRe = regexp.MustCompile(`<PLACEHOLDER_[A-Z0-9_]+>`)

// stripComments 去掉 YAML 注释部分。
//
// 为什么必须去注释再扫：配置模板的头部注释里就写着
// 「占位符 <PLACEHOLDER_*> 在发放部署包时用 openssl rand 注入真实值」——
// 这行注释里的 <PLACEHOLDER_*> 不是真占位符。
// 不去注释的话，它会被判成「缺一个叫 PLACEHOLDER_ 的占位符」而误报；
// 而客户若在注释里写别的 <PLACEHOLDER_X>，误报同样发生。
//
// 注释剥离规则按 YAML 语义：# 前面是行首或空白才算注释，
// 行内的 # 只有在引号外才生效——故引号内的 # 不剥离。
func stripComments(line string) string {
	var b strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case c == '#' && !inSingle && !inDouble:
			// # 前必须是行首或空白，否则是值的一部分（如 token#abc）
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return b.String()
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// placeholdersIn 提取一行里的占位符（注释已剥离）。
func placeholdersIn(line string) []string {
	return placeholderRe.FindAllString(stripComments(line), -1)
}

// RenderPlaceholders 渲染配置模板里的占位符。
//
// 三条纪律：
//
//   - **漏一个即报错**：模板里出现的每个占位符都必须有值，
//     否则返回错误。静默放行等于把「配置没配全」伪装成「部署成功」。
//     而漏填的失效形态是「服务能起、行为不对」（比如审批 HMAC 密钥是空串），
//     这类故障要到第一次真实审批才炸——那时已经在生产。
//   - **值不许为空**：空值替换进去与不替换等价（都不可用），
//     但错误信息会从「缺占位符」变成「配置里有空值」，后者更贴近现场。
//   - **不认识不豁免**：本工具默认只提供 ALERT_TOKEN / APPROVAL_SECRET /
//     JWT_SECRET 三个占位符的值，模板若新增了别的占位符，
//     部署方必须显式提供（--secret KEY=VALUE 或 BQ_DEPLOY_SECRETS）。
//     豁免掉「不认识的」看似友好，实则把「模板要一个我没提供的密钥」
//     变成静默的未填充——**放行即事故**，故一律拦。
func RenderPlaceholders(template string, values map[string]string) (string, error) {
	missing := make([]string, 0)
	lines := strings.Split(template, "\n")
	for i, line := range lines {
		for _, m := range placeholdersIn(line) {
			name := strings.TrimSuffix(strings.TrimPrefix(m, "<"), ">")
			key := strings.TrimPrefix(name, "PLACEHOLDER_")
			v, ok := values[key]
			if !ok {
				missing = append(missing, key)
				continue
			}
			if v == "" {
				missing = append(missing, key+"（值为空）")
				continue
			}
			// 只替换有效行上的占位符；注释里的示例文本原样保留。
			code, comment := splitCodeAndComment(line)
			code = strings.ReplaceAll(code, m, v)
			lines[i] = code + comment
		}
	}
	if len(missing) > 0 {
		return "", ekiterrors.Newf("配置模板存在未填充的占位符: %s（可用 --secret KEY=VALUE 提供）",
			strings.Join(dedupe(missing), ", "))
	}
	return strings.Join(lines, "\n"), nil
}

// splitCodeAndComment 拆出一行的有效代码与注释（含 # 及之后）。
func splitCodeAndComment(line string) (string, string) {
	var b strings.Builder
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\'' && !inDouble:
			inSingle = !inSingle
		case c == '"' && !inSingle:
			inDouble = !inDouble
		case c == '#' && !inSingle && !inDouble:
			if i == 0 || line[i-1] == ' ' || line[i-1] == '\t' {
				return b.String(), line[i:]
			}
		}
		b.WriteByte(c)
	}
	return b.String(), ""
}

// UnfilledPlaceholders 列出模板里尚未填充的占位符名。
//
// 供「预检」用：部署前先看清哪些值还缺，而不是跑到一半才失败。
func UnfilledPlaceholders(template string, values map[string]string) []string {
	missing := make([]string, 0)
	for line := range strings.SplitSeq(template, "\n") {
		for _, m := range placeholdersIn(line) {
			name := strings.TrimSuffix(strings.TrimPrefix(m, "<"), ">")
			key := strings.TrimPrefix(name, "PLACEHOLDER_")
			if v, ok := values[key]; !ok || v == "" {
				missing = append(missing, key)
			}
		}
	}
	return dedupe(missing)
}

// GenerateSecret 生成 n 字节随机密钥（hex 编码）。
//
// 随机源单源 = authx/uidgen.RandomHex（crypto/rand；批次四百七十九收编，仓后由
// kitx 改名 authx，authx#261）：这类值是**审批凭据 HMAC 密钥**与**凭证主密钥**，
// 可预测性等于「谁都能伪造执行凭据」。CSPRNG 拿不到时 uidgen 直接 panic 而非回落
// ——弱密钥比不生成更危险。
//
// ⚠️ nBytes<=0 校验（批四百九十七）：authx（时名 kitx）v0.3.5 起 RandomHex 对非正
// 长度**自身 panic**（kitx#50 修复——空串密钥是最危险缺省，库防线先行）⇒ 本特判
// 从「业务校验」降为**防 panic 守卫**（库会先行 panic，此处兜底换成 error 面——
// 调用方 plan.go 按 error 处理，panic 会绕过那层）。判据不变，职责转移。
func GenerateSecret(nBytes int) (string, error) {
	if nBytes <= 0 {
		return "", ekiterrors.Newf("密钥字节数必须为正，实际 %d", nBytes)
	}
	return ekituidgen.RandomHex(nBytes), nil
}

// EnvFile 一份 .env 文件的键值。
type EnvFile struct {
	// Keys 出现顺序（保持与模板一致，便于 diff 与人工审阅）。
	Keys []string
	// Values 键值表。
	Values map[string]string
}

// ParseEnv 解析 .env 内容。
//
// 只认 `KEY=VALUE` 与注释行；**不执行任何 shell 展开**——
// .env 是数据不是脚本，解析器若跑 shell 展开，
// 一个从模板复制来的值里带 `$(...)` 就会在部署机上执行。
func ParseEnv(content string) *EnvFile {
	env := &EnvFile{Values: map[string]string{}}
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		idx := strings.Index(trimmed, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:idx])
		val := strings.TrimSpace(trimmed[idx+1:])
		if val != "" {
			// 去掉成对引号
			if len(val) >= 2 && (val[0] == '"' && val[len(val)-1] == '"' ||
				val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if _, seen := env.Values[key]; !seen {
			env.Keys = append(env.Keys, key)
		}
		env.Values[key] = val
	}
	return env
}

// Set 设一个键（保持原有顺序，追加新键到末尾）。
func (e *EnvFile) Set(key, value string) {
	if _, ok := e.Values[key]; !ok {
		e.Keys = append(e.Keys, key)
	}
	e.Values[key] = value
}

// EmptyKeys 列出值为空的键。
//
// 部署前用它做预检：.env 里某个必填项为空，
// 服务可能照样起（该项有缺省行为），但那个能力就是关着的——
// 而「服务在跑」与「能力是开的」是两件事。
func (e *EnvFile) EmptyKeys() []string {
	out := make([]string, 0)
	for _, k := range e.Keys {
		if e.Values[k] == "" {
			out = append(out, k)
		}
	}
	return out
}

// Render 渲染回 .env 文本。
func (e *EnvFile) Render() string {
	var b strings.Builder
	for _, k := range e.Keys {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(e.Values[k])
		b.WriteString("\n")
	}
	return b.String()
}

// WriteFileSecure 写文件并设 0600 权限。
//
// 权限是 0600 而不是 0644：.env 与渲染后的 config 都含明文密钥，
// 同机多用户时 0644 意味着任何本地账号可读。
//
// 先写临时文件再 rename：直接写目标文件时，中途失败会留下
// 一个**被截断的配置文件**，而它可能已含部分密钥——
// 留下的半截配置比没有配置更难排查（服务起不来，但看不出是配置坏了）。
func WriteFileSecure(path string, content []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return ekiterrors.Wrapf(err, "创建目录 %s 失败", dir)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return ekiterrors.Wrap(err, "创建临时文件失败")
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // 成功路径上 rename 后此调用无害

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return ekiterrors.Wrap(err, "设置临时文件权限失败")
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return ekiterrors.Wrapf(err, "写入 %s 失败", path)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return ekiterrors.Wrapf(err, "同步 %s 失败", path)
	}
	if err := tmp.Close(); err != nil {
		return ekiterrors.Wrap(err, "关闭临时文件失败")
	}
	if err := os.Rename(tmpName, path); err != nil {
		return ekiterrors.Wrapf(err, "重命名到 %s 失败", path)
	}
	return nil
}

// dedupe 去重并保持首次出现顺序。
func dedupe(in []string) []string {
	return slicex.Unique(in)
}
