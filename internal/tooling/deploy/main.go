// Package deploy 是「一键部署与自检」工具的实现（批次三百五十六工具面收拢）。
//
// 用法（随主二进制分发，部署机无需 Go 工具链）：
//
//	bianque tool deploy --dir /opt/bianque                 # 组包 + 拉起 + 验收
//	bianque tool deploy --dry-run                         # 预检：只渲染不落盘不启动
//	bianque tool deploy --dir /opt/bianque --rotate-secrets # 轮换密钥
//	bianque tool deploy --check-only                      # 只对已部署实例做健康验收
//
// 它做的是 README 里那五步手工流程（渲染配置 → 生成密钥 → 写 .env →
// compose up → curl 验收）的机器版本，区别只有一处：
//
//	**验收不过就算失败**。手工流程里 curl 失败通常被下一条命令盖过去，
//	于是「部署完成」与「服务可用」之间的差距没人发现。
//
// 幂等：重复执行不轮换密钥、不覆盖既有配置（除非 --rotate-secrets），
// 故可以挂进 CI 或运维巡检反复跑。
//
// 密钥来源：默认由本机 CSPRNG 生成并直接写入 0600 的 .env（不经 shell、
// 不进 shell 历史）。也可用 --secret KEY=VALUE 显式提供（如接客户既有的
// KMS 产出的密钥），或用环境变量 BQ_DEPLOY_SECRETS（逗号分隔的 KEY=VALUE）。
//
// # 为什么它是「客户运维面」而不是「内部工具」
//
// 部署工具随产品二进制走，客户拿到二进制就有部署能力——这是「开箱可交付」
// 与「给一份文档让人自己拼」的区别。同一份实现另有 cmd/tool 独立二进制形态，
// 两条路径行为一致（见 internal/tooling 的门面注释）。
package deploy

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	core "git.enjoye.top/enjoydream/bianque/internal/deploy"
	"github.com/oekit/pkg/pathx"
)

// Main 是工具面入口（契约：Main(args []string) int，返回进程退出码）。
//
// 用独立 FlagSet 而非全局 flag：族内多个工具塞进一个二进制后，
// 全局 flag 集会让同名 flag 互相覆盖（flag redefined panic）——见 internal/tooling 门面注释。
func Main(args []string) int {
	fs := flag.NewFlagSet("tool deploy", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var (
		dir        = fs.String("dir", "/opt/bianque", "部署目录")
		baseURL    = fs.String("base-url", "http://127.0.0.1:8900", "服务基地址（探活用）")
		template   = fs.String("template", "", "配置模板路径（缺省用仓内 deploy/compose/config-prod.yaml.example）")
		envTmpl    = fs.String("env-template", "", ".env 模板路径（缺省用仓内 deploy/compose/.env.example）")
		rotate     = fs.Bool("rotate-secrets", false, "轮换已生成的密钥")
		skipStart  = fs.Bool("skip-start", false, "只渲染配置，不拉起服务")
		skipProbe  = fs.Bool("skip-probe", false, "拉起后不做探活验收")
		checkOnly  = fs.Bool("check-only", false, "只对已部署实例做健康验收")
		dryRun     = fs.Bool("dry-run", false, "预检：只打印将要执行的动作")
		timeout    = fs.Duration("timeout", 3*time.Minute, "等待服务健康的超时")
		secretList = fs.String("secret", "", "显式密钥，逗号分隔 KEY=VALUE（可重复用 ; 分隔多组）")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	tpl := *template
	etpl := *envTmpl
	if tpl == "" || etpl == "" {
		root := repoRoot()
		if tpl == "" {
			tpl = filepath.Join(root, "deploy", "compose", "config-prod.yaml.example")
		}
		if etpl == "" {
			etpl = filepath.Join(root, "deploy", "compose", ".env.example")
		}
	}

	secrets := parseSecrets(*secretList)
	for k, v := range parseSecrets(os.Getenv("BQ_DEPLOY_SECRETS")) {
		if _, ok := secrets[k]; !ok {
			secrets[k] = v
		}
	}

	// Ctrl-C 时给部署一个收尾窗口：compose up 被打断可能留下半起状态。
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *checkOnly {
		report, err := checkOnly_(ctx, *baseURL, *timeout)
		if err != nil {
			// 降级**不是**「服务没起来」——分开说，否则运维会误以为要回滚。
			if report != nil && len(report.Degraded()) > 0 {
				fmt.Fprintln(os.Stderr, "验收未通过：服务已就绪，但存在降级项：")
				fmt.Fprintln(os.Stderr, " ", err)
			} else {
				fmt.Fprintln(os.Stderr, "验收失败:", err)
			}
			return 1
		}
		fmt.Println("验收通过：服务健康、已就绪。")
		return 0
	}

	opt := core.Options{
		Dir:             *dir,
		BaseURL:         *baseURL,
		TemplatePath:    tpl,
		EnvTemplatePath: etpl,
		Secrets:         secrets,
		RotateSecrets:   *rotate,
		SkipStart:       *skipStart,
		SkipProbe:       *skipProbe,
		Timeout:         *timeout,
		DryRun:          *dryRun,
	}
	res, err := core.Plan(ctx, opt)
	if res != nil {
		for _, a := range res.Actions {
			fmt.Println("·", a)
		}
	}
	if err != nil {
		// 部署本身（容器起来、配置落盘）已成功，失败的是**验收**——
		// 降级场景下要说清「别回滚，是软依赖降级」，否则运维会做错动作。
		if res != nil && res.Report != nil && len(res.Report.Degraded()) > 0 {
			fmt.Fprintln(os.Stderr, "部署已完成，验收未通过（服务已就绪，存在降级项）:", err)
		} else {
			fmt.Fprintln(os.Stderr, "部署失败:", err)
		}
		return 1
	}

	// 生成的密钥**只报存在哪，不报值**：值一旦打进终端就会进日志与历史。
	if len(res.Generated) > 0 {
		fmt.Printf("已生成 %d 个密钥（值不打印，见 %s）\n", len(res.Generated), res.EnvPath)
	}
	if res.Report != nil {
		fmt.Println("验收报告：")
		fmt.Print(res.Report.Render())
	}
	fmt.Println("部署完成。控制台：", pathx.JoinURL(*baseURL, "/console"))
	return 0
}

// checkOnly_ 只做健康验收。
//
// 返回报告与错误两件：调用方要靠报告区分「彻底失败」与「降级」，
// 两者的处置动作完全不同（前者查进程/依赖，后者查软依赖）。
func checkOnly_(ctx context.Context, baseURL string, timeout time.Duration) (*core.Report, error) {
	report, err := core.WaitHealthy(ctx, baseURL, timeout)
	if report != nil {
		fmt.Print(report.Render())
	}
	return report, err
}

// parseSecrets 解析 KEY=VALUE 列表。
func parseSecrets(s string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(s) == "" {
		return out
	}
	for _, pair := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
		idx := strings.Index(pair, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(pair[:idx])
		val := strings.TrimSpace(pair[idx+1:])
		if key != "" && val != "" {
			out[key] = val
		}
	}
	return out
}

// repoRoot 定位仓根目录（从可执行文件位置或工作目录向上找 go.mod）。
func repoRoot() string {
	if v := os.Getenv("BQ_REPO_ROOT"); v != "" {
		return v
	}
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for range 6 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}
