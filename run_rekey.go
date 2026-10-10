// run_rekey.go — `bianque credentials rekey` 子命令（批次二百七十六 密钥治理）：
// 凭证主密钥轮换收编进主二进制（部署机无 Go 工具链，markettool/migrate 同律；
// 原 cmd/cred-rotate go-run 工具收编撤销）。覆盖面两块：bq_credential 密文行 +
// bq_setting 前缀密封行（llm.profile_key.*——旧工具只转前者，换钥后设置页模型
// 密钥全废）。轮换剧本见 docs/KEY_ROTATION_RUNBOOK.md。
//
//	凭证密钥轮换：BQ_CREDENTIAL_KEY_NEW=<新密钥> bianque credentials rekey -env prod
//	  [--data <数据目录>] [--write-key-file]   # write-key-file=顺手把新钥落 credentials.key
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
	"git.enjoye.top/enjoydream/bianque/internal/credentials"
	"git.enjoye.top/enjoydream/bianque/internal/model"
	"git.enjoye.top/enjoydream/bianque/internal/repo"
)

const newKeyEnv = "BQ_CREDENTIAL_KEY_NEW"

// credentialsMain `bianque credentials <action>` 子命令入口（返回进程退出码）。
func credentialsMain(args []string) int {
	if len(args) == 0 || args[0] != "rekey" {
		fmt.Fprintln(os.Stderr, "用法: bianque credentials rekey [-env prod] [-data <dir>] [-write-key-file]")
		fmt.Fprintln(os.Stderr, "新密钥经 " + newKeyEnv + "（32 字节 hex/base64）传入；剧本 docs/KEY_ROTATION_RUNBOOK.md")
		return 2
	}
	fs := flag.NewFlagSet("credentials rekey", flag.ContinueOnError)
	env := fs.String("env", "local", "配置环境（etc/config-<env>.yaml）")
	dataDir := fs.String("data", "", "数据目录（缺省=主进程同源：storage.sqlite.path 所在目录）")
	writeKeyFile := fs.Bool("write-key-file", false, "轮换成功后把新钥落 <data>/credentials.key（0600；env 型部署不需要）")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	newVal := os.Getenv(newKeyEnv)
	if newVal == "" {
		fmt.Fprintln(os.Stderr, "未设置 "+newKeyEnv+"（32 字节 hex/base64）")
		return 1
	}
	cfg, err := conf.LoadFrom(*env)
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置加载失败:", err)
		return 1
	}
	dir := *dataDir
	if dir == "" {
		dir = filepath.Dir(cfg.Storage.SQLite.Path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	oldKey, err := credentials.LoadMasterKeyChain(ctx,
		os.Getenv(cfg.Credentials.MasterKeyEnv), cfg.Credentials.KeyCommand, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "旧主密钥加载失败:", err)
		return 1
	}
	newKey, err := credentials.LoadMasterKey(newVal, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "新主密钥非法:", err)
		return 1
	}
	db, err := repo.Open(cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "开库失败:", err)
		return 1
	}
	// 目标表先行（幂等）：CLI 对空库要能说话（migrate 子命令同律）——预建 bq_credential/
	// bq_setting 使空库轮换=0/0 成功而非 no such table 炸。
	if err := db.AutoMigrate(&model.Credential{}, &model.Setting{}); err != nil {
		fmt.Fprintln(os.Stderr, "表初始化失败:", err)
		return 1
	}

	store := credentials.NewStore(db, oldKey, mustRegistry())
	rotCred, failCred, err := store.RotateMasterKey(ctx, newKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "凭证行轮换失败:", err)
		return 1
	}
	rotSet, failSet, err := credentials.ResealSettingPrefix(ctx, db, "llm.profile_key.", "llm", "api_key", oldKey, newKey)
	if err != nil {
		fmt.Fprintln(os.Stderr, "设定密封行轮换失败:", err)
		return 1
	}
	fmt.Printf("凭证行轮换: 成功=%d 失败=%d\n", rotCred, failCred)
	fmt.Printf("llm 档案密封行轮换: 成功=%d 失败=%d\n", rotSet, failSet)

	if *writeKeyFile && failCred+failSet == 0 {
		path := filepath.Join(dir, "credentials.key")
		if err := os.WriteFile(path, []byte(newVal), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, "新钥文件写入失败:", err)
			return 1
		}
		fmt.Println("新钥已落:", path)
	}
	if failCred+failSet > 0 {
		fmt.Fprintln(os.Stderr, "存在未换钥行（保留旧密文，修复后重跑）；主进程切换新钥前勿重启")
		return 1
	}
	fmt.Println("轮换完成——下一步：把新钥配进主进程（env/key_command/credentials.key）后滚动重启")
	return 0
}

// mustRegistry 凭证类型注册（cred-rotate 同款：告警不阻）。
func mustRegistry() *credentials.Registry {
	reg, errs := credentials.NewRegistry()
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, "类型加载告警:", e)
	}
	return reg
}
