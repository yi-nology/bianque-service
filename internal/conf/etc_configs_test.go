package conf_test

// etc/ 下发布的每一份配置都必须**能被解析并通过校验**。
//
// 为什么这道门禁必要：顶层配置是**严格模式**（未知键拒载——拼错的键启动即失败，
// 而不是静默丢弃）。这意味着一份手滑写错键的 etc 配置会让平台**直接起不来**，
// 而它平时只被人在「部署时才发现」——从「平台坏了」退化成「配置写错了」的时间差。
//
// 门禁面：仓内所有 etc/config-*.yaml。e2e/沙盘档也在内（它们同样是发布物：
// 别人会照着改）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

func TestEtcConfigsLoadAndValidate(t *testing.T) {
	// cluster 档的 auth.jwt_secret 是**环境注入**项（BQ_JWT_SECRET）——配置里不落密钥。
	// 这里给一个占位值，只为把「配置的形状」验完（键集合、层级、取值域），
	// 不代表生产密钥。
	t.Setenv("BQ_JWT_SECRET", "etc-configs-test-placeholder-secret")
	// 凭证主密钥同样是环境注入项（cluster 模式要求全副本一致）。
	t.Setenv("BQ_CREDENTIAL_KEY", "etc-configs-test-placeholder-credential-key")
	// 工具面二进制路径（配置里写 ${BQ_TOOLS_BIN} 引用）：给个占位值消掉启动告警噪音
	// ——本门禁验的是**配置形状**，不是工具面是否真的装好。
	t.Setenv("BQ_TOOLS_BIN", "/dev/null")

	root := filepath.Clean(filepath.Join("..", ".."))
	dir := filepath.Join(root, "etc")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("读 %s 失败: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "config-") || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		names = append(names, strings.TrimSuffix(strings.TrimPrefix(e.Name(), "config-"), ".yaml"))
	}
	if len(names) == 0 {
		t.Fatal("etc/ 下没有配置文件——门禁的判据面为空，会一路绿")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			// 加载路径按 LoadFrom 的约定拼（etc/config-<env>.yaml）——
			// 同样的拼法才能测到「这个文件是不是真的能被 -env <name> 读到」。
			wd, err := os.Getwd()
			if err != nil {
				t.Fatalf("取工作目录失败: %v", err)
			}
			if err := os.Chdir(root); err != nil {
				t.Fatalf("切到仓根失败: %v", err)
			}
			defer func() { _ = os.Chdir(wd) }()

			cfg, err := conf.LoadFrom(name)
			if err != nil {
				t.Fatalf("配置 %s 加载/校验失败: %v", name, err)
			}
			if cfg == nil {
				t.Fatalf("配置 %s 加载出空配置", name)
			}
		})
	}
}
