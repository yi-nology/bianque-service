// cred-rotate 凭证主密钥轮换 CLI（spec 2026-09-11 §16 P2）：
//
//	BQ_CREDENTIAL_KEY_NEW=<新密钥> go run ./cmd/cred-rotate -env local
//
// 旧钥取部署配置 credentials.master_key_env（与主进程同源）；新钥为 32 字节 hex/base64。
// 逐行重封 bq_credential，输出成功/失败计数；失败行保留旧密文（可重跑收敛）。
// 换钥完成后重启 bianque 前必须把新密钥配进主进程环境。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const newKeyEnv = "BQ_CREDENTIAL_KEY_NEW"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cred-rotate:", err)
		os.Exit(1)
	}
}

func run() error {
	env := flag.String("env", "local", "运行环境：读取 etc/config-<env>.yaml")
	dataDir := flag.String("data", "", "数据目录（缺省=主进程同源：storage.sqlite.path 所在目录）")
	flag.Parse()

	newVal := os.Getenv(newKeyEnv)
	if newVal == "" {
		return fmt.Errorf("未设置 %s（32 字节 hex/base64）", newKeyEnv)
	}
	cfg, err := conf.LoadFrom(*env)
	if err != nil {
		return err
	}
	// 缺省派生与主进程同口径（filepath.Dir(sqlite path)）——主密钥位置自 a4a44f4 起随
	// sqlite 路径隔离，硬编码 data 会在自定义 BQ_SQLITE_PATH 部署下找错目录，找不到旧钥
	// 还会静默生成一把新随机钥匙冒充「旧钥」，随后全量解密失败误导排障。
	dir := *dataDir
	if dir == "" {
		dir = filepath.Dir(cfg.Storage.SQLite.Path)
	}
	oldKey, err := credentials.LoadMasterKey(os.Getenv(cfg.Credentials.MasterKeyEnv), dir)
	if err != nil {
		return fmt.Errorf("旧主密钥加载失败: %w", err)
	}
	newKey, err := credentials.LoadMasterKey(newVal, dir)
	if err != nil {
		return fmt.Errorf("新主密钥非法: %w", err)
	}
	db, err := repo.Open(cfg)
	if err != nil {
		return err
	}
	rotated, failed, err := credentials.NewStore(db, oldKey, mustRegistry()).RotateMasterKey(context.Background(), newKey)
	if err != nil {
		return err
	}
	fmt.Printf("轮换完成: 成功=%d 失败=%d\n", rotated, failed)
	if failed > 0 {
		return fmt.Errorf("%d 行未换钥（保留旧密文，修复后可重跑）", failed)
	}
	return nil
}

func mustRegistry() *credentials.Registry {
	reg, errs := credentials.NewRegistry()
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, "类型加载告警:", e)
	}
	return reg
}
