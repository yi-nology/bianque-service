// license CLI：`bianque license <子命令>`（顶层 argv[1] 严格子命令位，与
// `bianque migrate` / `bianque credentials` 同款）。
//
// 四个动作：
//
//	show     打印当前 license 状态（人类可读 + JSON），用于运维自证
//	verify   只验签，退出码 0=有效 / 1=无效（CI 与部署门禁用）
//	keygen   生成新的签名密钥对（**私钥写仓外路径**，公钥打印待填进代码）
//	sign     用私钥签发一份 license 文件（运营方动作，私钥不出本机）
//
// **私钥纪律**：私钥永远不落仓、不进日志、不进 license 文件。签发方（运营方）
// 持有私钥；被授权方只拿公钥编译进二进制 + license 文件。
package license

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// LicenseFileEnv license 文件路径的环境变量（与 conf 的 license.file 同义；
// CLI 独立可用，不依赖 conf 加载）。
const LicenseFileEnv = "BQ_LICENSE_FILE"

// DefaultKeyPath keygen 私钥的默认落盘位置（**仓外**：~/.bianque/）。选仓外是
// 硬要求——私钥落进仓库目录就等于公开。
const DefaultKeyPath = "~/.bianque/license-signing-key.pem"

// Main 子命令入口（返回进程退出码）。
func Main(args []string) int {
	if len(args) == 0 {
		usage()
		return 2
	}
	action, rest := args[0], args[1:]
	switch action {
	case "show":
		return showMain(rest)
	case "verify":
		return verifyMain(rest)
	case "keygen":
		return keygenMain(rest)
	case "sign":
		return signMain(rest)
	default:
		fmt.Fprintf(os.Stderr, "未知子命令 %q\n", action)
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "用法: bianque license show|verify|keygen|sign [flags]")
	fmt.Fprintln(os.Stderr, "  show    [-file PATH]        打印 license 状态（人类可读 + JSON）")
	fmt.Fprintln(os.Stderr, "  verify  [-file PATH]        只验签（退出码 0=有效 1=无效）")
	fmt.Fprintln(os.Stderr, "  keygen  [-out PATH]         生成签名密钥对（私钥写仓外路径）")
	fmt.Fprintln(os.Stderr, "  sign    -key PATH -out FILE [-customer NAME] [-days N] [-features a,b] [-max-instances N]")
}

// defaultFile license 文件缺省路径（flag > env > 空）。
func defaultFile() string {
	return strings.TrimSpace(os.Getenv(LicenseFileEnv))
}

// showMain 打印状态。
func showMain(args []string) int {
	fs := flag.NewFlagSet("license show", flag.ContinueOnError)
	file := fs.String("file", defaultFile(), "license 文件路径（缺省取 $"+LicenseFileEnv+"）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st := Load(*file)
	fmt.Printf("edition   : %s\n", st.Edition)
	fmt.Printf("loaded    : %v\n", st.Loaded)
	fmt.Printf("valid     : %v\n", st.Valid)
	if st.Customer != "" {
		fmt.Printf("customer  : %s\n", st.Customer)
	}
	if st.ExpiresAt != nil {
		fmt.Printf("expires_at: %s\n", st.ExpiresAt.Format(time.RFC3339))
	} else {
		fmt.Println("expires_at: -")
	}
	if st.MaxInstances > 0 {
		fmt.Printf("max_inst  : %d\n", st.MaxInstances)
	}
	if len(st.Features) > 0 {
		fmt.Printf("features  : %s\n", strings.Join(st.Features, ","))
	}
	if st.Reason != "" {
		fmt.Printf("reason    : %s\n", st.Reason)
	}
	b, err := json.Marshal(st)
	if err == nil {
		fmt.Println(string(b))
	}
	return 0
}

// verifyMain 只验签（CI/部署门禁的退出码语义）。
func verifyMain(args []string) int {
	fs := flag.NewFlagSet("license verify", flag.ContinueOnError)
	file := fs.String("file", defaultFile(), "license 文件路径（缺省取 $"+LicenseFileEnv+"）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	st := Load(*file)
	if st.Valid && st.Edition == EditionEnterprise {
		fmt.Printf("license 有效：edition=%s customer=%s\n", st.Edition, st.Customer)
		return 0
	}
	fmt.Fprintf(os.Stderr, "license 无效：%s\n", st.Reason)
	return 1
}

// keygenMain 生成签名密钥对。
func keygenMain(args []string) int {
	fs := flag.NewFlagSet("license keygen", flag.ContinueOnError)
	out := fs.String("out", DefaultKeyPath, "私钥输出路径（**必须放仓外**）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	pub, priv, err := Keygen()
	if err != nil {
		fmt.Fprintf(os.Stderr, "密钥生成失败: %v\n", err)
		return 1
	}
	path := expandHome(*out)
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "创建目录失败: %v\n", err)
			return 1
		}
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "私钥编码失败: %v\n", err)
		return 1
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "私钥写入失败: %v\n", err)
		return 1
	}
	fmt.Printf("私钥已写入: %s（权限 0600；**立即移走并离线保管**——它能签发任意授权）\n", path)
	fmt.Printf("公钥（填进 internal/license/license.go 的 PublicKeyB64 后重新编译）:\n%s\n",
		base64.StdEncoding.EncodeToString(pub))
	return 0
}

// signMain 用私钥签发 license 文件。
func signMain(args []string) int {
	fs := flag.NewFlagSet("license sign", flag.ContinueOnError)
	keyPath := fs.String("key", "", "签名私钥路径（PKCS#8 PEM）")
	out := fs.String("out", "", "license 文件输出路径")
	customer := fs.String("customer", "", "客户标识")
	days := fs.Int("days", 0, "有效期天数（0=永久；与 -expires-at 同时给出时后者优先）")
	issuedAt := fs.String("issued-at", "", "签发时间（RFC3339；缺省=当前时间）")
	expiresAt := fs.String("expires-at", "", "到期时间（RFC3339；给了就按它签，可用于演练「已过期」形态）")
	features := fs.String("features", "", "能力清单（逗号分隔）")
	maxInst := fs.Int("max-instances", 0, "实例数上限（0=不限）")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *keyPath == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "必须给 -key（私钥）与 -out（license 输出路径）")
		return 2
	}
	priv, err := parsePrivateKey(*keyPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "私钥读取失败: %v\n", err)
		return 1
	}
	l := &License{
		Edition:      EditionEnterprise,
		Customer:     *customer,
		IssuedAt:     time.Now().UTC(),
		MaxInstances: *maxInst,
	}
	if *issuedAt != "" {
		t, err := time.Parse(time.RFC3339, *issuedAt)
		if err != nil {
			fmt.Fprintf(os.Stderr, "-issued-at 解析失败（要 RFC3339）: %v\n", err)
			return 2
		}
		l.IssuedAt = t.UTC()
	}
	switch {
	case *expiresAt != "":
		t, err := time.Parse(time.RFC3339, *expiresAt)
		if err != nil {
			fmt.Fprintf(os.Stderr, "-expires-at 解析失败（要 RFC3339）: %v\n", err)
			return 2
		}
		u := t.UTC()
		l.ExpiresAt = &u
	case *days > 0:
		exp := l.IssuedAt.AddDate(0, 0, *days)
		l.ExpiresAt = &exp
	}
	if *features != "" {
		for f := range strings.SplitSeq(*features, ",") {
			if f = strings.TrimSpace(f); f != "" {
				l.Features = append(l.Features, f)
			}
		}
	}
	if err := Sign(l, priv); err != nil {
		fmt.Fprintf(os.Stderr, "签名失败: %v\n", err)
		return 1
	}
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "序列化失败: %v\n", err)
		return 1
	}
	if err := os.WriteFile(*out, append(b, '\n'), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "license 写入失败: %v\n", err)
		return 1
	}
	fmt.Printf("license 已签发: %s\n", *out)
	return 0
}

// parsePrivateKey 读 PKCS#8 PEM 的 Ed25519 私钥。
func parsePrivateKey(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(expandHome(path))
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return nil, errors.New("私钥不是 PEM 格式")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, ekiterrors.Wrap(err, "私钥解析失败")
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("私钥不是 Ed25519 类型")
	}
	return priv, nil
}

// expandHome 展开 ~ 前缀。
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(p, "~"), "/"))
		}
	}
	return p
}
