package deploy

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oekit/pkg/pathx"
	"github.com/oekit/pkg/timex"
)

// Options 部署选项。
type Options struct {
	// Dir 部署目录（默认 /opt/bianque）。
	Dir string
	// BaseURL 服务基地址（默认 http://127.0.0.1:8900）。
	BaseURL string
	// Compose 命令（默认 docker compose）。
	Compose []string
	// TemplatePath 配置模板路径（默认 deploy/compose/config-prod.yaml.example）。
	TemplatePath string
	// EnvTemplatePath .env 模板路径（默认 deploy/compose/.env.example）。
	EnvTemplatePath string
	// Secrets 外部提供的密钥（为空则本地生成）。
	Secrets map[string]string
	// RotateSecrets 轮换已存在的密钥（默认复用，保持幂等）。
	RotateSecrets bool
	// SkipStart 只渲染不拉起（预检模式）。
	SkipStart bool
	// SkipProbe 不做探活验收。
	SkipProbe bool
	// Timeout 探活等待上限。
	Timeout time.Duration
	// DryRun 只打印将要执行的动作，不落盘、不执行外部命令。
	DryRun bool
}

// Result 部署结果。
type Result struct {
	// ConfigPath 渲染后的配置路径。
	ConfigPath string
	// EnvPath 生成的 .env 路径。
	EnvPath string
	// Generated 生成的密钥（键名 → 值）。DryRun 时为空。
	Generated map[string]string
	// Report 探活报告（SkipProbe 时为 nil）。
	Report *Report
	// Actions 实际执行的动作（人读）。
	Actions []string
}

// defaultSecretSpecs 默认密钥规格。
//
// 字节数按用途定：
//   - 审批凭据 HMAC 密钥 32 字节（256 位）；
//   - JWT 签名密钥 32 字节；
//   - IM webhook token 24 字节（192 位，够用且不冗长）。
//
// 全部 ≥ 24 字节：**低于 128 位的密钥在暴力搜索面前没有意义**，
// 而这类值一旦泄露，泄露的正是「谁能执行命令」这件事。
var defaultSecretSpecs = []Placeholder{
	{Name: "ALERT_TOKEN", Bytes: 24},
	{Name: "APPROVAL_SECRET", Bytes: 32},
	{Name: "JWT_SECRET", Bytes: 32},
}

// defaultEnvSpecs .env 里需要生成的密钥。
var defaultEnvSpecs = []struct {
	Key   string
	Bytes int
}{
	{Key: "BQ_CREDENTIAL_KEY", Bytes: 32},
}

// Plan 部署计划（渲染 + 密钥 + 落盘 + 拉起 + 验收）。
//
// 幂等语义：
//   - 已存在的 .env 会被**复用**（除非 RotateSecrets）——重复部署不轮换密钥，
//     因为凭证主密钥轮换会让已存凭证全部无法解密；
//   - 已渲染的 config 被复用，但**仍会重跑占位符校验**——
//     这样「模板新增了一个占位符而旧 config 没填」会被发现，
//     而不是等到服务启动后行为异常。
func Plan(ctx context.Context, opt Options) (*Result, error) {
	if opt.Dir == "" {
		opt.Dir = "/opt/bianque"
	}
	if opt.BaseURL == "" {
		opt.BaseURL = "http://127.0.0.1:8900"
	}
	if len(opt.Compose) == 0 {
		opt.Compose = []string{"docker", "compose"}
	}
	if opt.Timeout <= 0 {
		opt.Timeout = 3 * time.Minute
	}
	res := &Result{Generated: map[string]string{}}

	// ── 1. 读模板 ──
	template, err := os.ReadFile(opt.TemplatePath)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "读配置模板 %s 失败", opt.TemplatePath)
	}
	envTemplate, err := os.ReadFile(opt.EnvTemplatePath)
	if err != nil {
		return nil, ekiterrors.Wrapf(err, "读 .env 模板 %s 失败", opt.EnvTemplatePath)
	}

	// ── 2. 密钥：外部优先，其次生成（复用在 .env 那步做）──
	values := map[string]string{}
	maps.Copy(values, opt.Secrets)

	// ── 4. .env：密钥的唯一真相源 ──
	//
	// 密钥只存在 .env 一处，config 里的占位符从 .env 取值渲染。
	// 「两份配置各存一份密钥」是部署事故的经典来源：
	// 轮换了 .env 忘了 config（或反过来），
	// 表现是「审批凭据 HMAC 与配置里的对不上」——排查时极难看出是两份值分叉。
	//
	// 幂等的关键也在这里：复用 .env 里的既有值即等于复用密钥。
	envPath := filepath.Join(opt.Dir, ".env")
	res.EnvPath = envPath

	// 既有 .env 优先于模板：它是**运行中的真实配置**，
	// 模板只是首次部署的起点。只读模板会让「复用既有密钥」永远落空——
	// 那正是幂等失效的形态：每次部署都换一批密钥，
	// 于是已签发的审批凭据全部作废、已存凭证全部无法解密。
	env := &EnvFile{Values: map[string]string{}}
	if existing, err := os.ReadFile(envPath); err == nil {
		env = ParseEnv(string(existing))
	} else if !os.IsNotExist(err) {
		return nil, ekiterrors.Wrapf(err, "读既有 .env %s 失败", envPath)
	}
	// 模板里的键补进既有 .env（模板新增的键要能落进去），
	// 但**不覆盖**既有值。
	for _, k := range ParseEnv(string(envTemplate)).Keys {
		if _, ok := env.Values[k]; !ok {
			env.Set(k, env.Values[k])
		}
	}

	for _, spec := range defaultEnvSpecs {
		if opt.Secrets[spec.Key] != "" {
			env.Set(spec.Key, opt.Secrets[spec.Key])
			continue
		}
		if !opt.RotateSecrets && env.Values[spec.Key] != "" {
			continue // 复用既有：不轮换凭证主密钥（轮换会让已存凭证无法解密）
		}
		gen, err := GenerateSecret(spec.Bytes)
		if err != nil {
			return nil, ekiterrors.Wrapf(err, "生成 %s 失败", spec.Key)
		}
		env.Set(spec.Key, gen)
		res.Generated[spec.Key] = gen
	}

	// 占位符密钥同样落 .env（键名即占位符名），config 从这里取值渲染。
	// 于是「轮换」有确定语义：改 .env 里的值 → 重渲染 config。
	for _, spec := range defaultSecretSpecs {
		if opt.Secrets[spec.Name] != "" {
			env.Set(spec.Name, opt.Secrets[spec.Name])
			continue
		}
		if !opt.RotateSecrets && env.Values[spec.Name] != "" {
			values[spec.Name] = env.Values[spec.Name]
			continue
		}
		if values[spec.Name] == "" {
			gen, err := GenerateSecret(spec.Bytes)
			if err != nil {
				return nil, ekiterrors.Wrapf(err, "生成 %s 失败", spec.Name)
			}
			values[spec.Name] = gen
			res.Generated[spec.Name] = gen
		}
		env.Set(spec.Name, values[spec.Name])
	}

	// ── 5. 渲染配置（占位符逐个校验）──
	rendered, err := RenderPlaceholders(string(template), values)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "渲染配置失败")
	}
	res.ConfigPath = filepath.Join(opt.Dir, "etc", "config-prod.yaml")
	if opt.DryRun {
		res.Actions = append(res.Actions,
			fmt.Sprintf("[dry-run] 写配置 %s", res.ConfigPath),
			fmt.Sprintf("[dry-run] 写 .env %s", envPath))
		if missing := UnfilledPlaceholders(string(template), values); len(missing) > 0 {
			return res, ekiterrors.Newf("仍有未填充占位符: %s", strings.Join(missing, ", "))
		}
		return res, nil
	}

	// ── 6. 落盘（0600）──
	if err := WriteFileSecure(res.ConfigPath, []byte(rendered)); err != nil {
		return nil, ekiterrors.Wrap(err, "写配置失败")
	}
	res.Actions = append(res.Actions, "写配置 "+res.ConfigPath)
	if err := WriteFileSecure(envPath, []byte(env.Render())); err != nil {
		return nil, ekiterrors.Wrap(err, "写 .env 失败")
	}
	res.Actions = append(res.Actions, "写 .env "+envPath)

	if opt.SkipStart {
		res.Actions = append(res.Actions, "跳过拉起（--skip-start）")
		return res, nil
	}

	// ── 6. 拉起 ──
	cmd := exec.CommandContext(ctx, opt.Compose[0], append(opt.Compose[1:], "up", "-d", "--build")...)
	cmd.Dir = opt.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return res, fmt.Errorf("compose up 失败: %w\n%s", err, string(out))
	}
	res.Actions = append(res.Actions, "compose up -d --build 成功")

	// ── 7. 验收：真探活 ──
	if opt.SkipProbe {
		res.Actions = append(res.Actions, "跳过探活（--skip-probe）")
		return res, nil
	}
	report, err := WaitHealthy(ctx, opt.BaseURL, opt.Timeout)
	res.Report = report
	if err != nil {
		return res, err
	}
	res.Actions = append(res.Actions, "探活通过")
	return res, nil
}

// WaitHealthy 等待服务健康并返回探活报告。
//
// 轮询而非一次性探测：容器启动要拉起 MCP 工具面（实测 6~40s），
// 立刻探活必然失败——那不是故障，是还没起好。
//
// 超时后**仍返回完整报告**：超时那一刻各项的状态是排障的第一手信息，
// 只说一句「超时」等于把现场丢掉。
//
// # 降级不轮询，立即回报
//
// 生产者的降级态（软依赖降级）**不会自己好**：它是「服务可用、软依赖不可用」
// 的显式声明（上游 health 的 degraded 语义），等下去只是白等到超时。
// 且降级必须**当场判为未通过**——只看 HTTP 码的话降级与通过同形（都回 200），
// 于是「验收通过：服务健康、已就绪」与「工具面降级」并存 = 假绿。
func WaitHealthy(ctx context.Context, baseURL string, timeout time.Duration) (*Report, error) {
	deadline := time.Now().Add(timeout)
	var last *Report
	for {
		targets := []ProbeTarget{
			// URL 拼接走 pathx.JoinURL（批次六百三十八收编）：去尾斜杠 + 补前导
			// 斜杠的口径单源，本文件不再逐处 strings.TrimRight。
			{Name: "健康深检", URL: pathx.JoinURL(baseURL, "/health"), Critical: true},
			{Name: "就绪探针", URL: pathx.JoinURL(baseURL, "/readyz"), Critical: true},
			{Name: "指标出口", URL: pathx.JoinURL(baseURL, "/metrics"), Critical: false},
		}
		rep := Probe(ctx, &http.Client{Timeout: 5 * time.Second}, targets)
		last = rep
		if rep.OK {
			return rep, nil
		}
		// 只降级、无硬失败：软依赖降级不自动恢复，立即回报（不等超时）。
		if len(rep.Failed()) == 0 && len(rep.Degraded()) > 0 {
			return last, ekiterrors.Newf("服务已就绪，但存在降级项（软依赖降级不自动恢复）: %s",
				strings.Join(degradedNames(rep.Degraded()), "、"))
		}
		if time.Now().After(deadline) {
			return last, ekiterrors.Newf("等待服务健康超时（%s）\n%s", timeout, rep.Render())
		}
		if err := timex.SleepContext(ctx, 2*time.Second); err != nil {
			return last, err
		}
	}
}

// degradedNames 列出降级项名（用于错误文案）。
func degradedNames(items []ProbeResult) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		name := it.Name
		if it.Detail != "" {
			name += "（" + it.Detail + "）"
		}
		out = append(out, name)
	}
	return out
}
