// keychain 主密钥加载链扩展（批次二百七十六 密钥治理）：env → **command（KMS 对接）**
// → file → 生成。command 型 provider 对接 Vault/云 KMS CLI（运维已装的既有工具链，
// 不引厂商 SDK）：执行配置命令取 stdout 的 32 字节 hex/base64 密钥。
//
// 安全纪律：command 按空白切分为 argv 直 exec（**不过 sh -c**——防管道/重定向形态
// 把配置面变成任意脚本入口；需要管道的场景在 runbook 引导包一层脚本文件并收权限）。
// 5s 超时（启动热路径不得被 KMS 抖动挂死）；stdout 落内存不落日志（密钥不回显）。
package credentials

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// LoadMasterKeyCommand 执行 command 取主密钥（argv 空白切分直 exec；stdout 须为
// 32 字节 hex/base64——decodeKey 同口径校验）。
func LoadMasterKeyCommand(ctx context.Context, command string) (*MasterKey, error) {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return nil, errKeyCommandEmpty
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, fields[0], fields[1:]...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, errKeyCommandFailed{err: err, stderr: strings.TrimSpace(stderr.String())}
	}
	b, err := decodeKey(strings.TrimSpace(stdout.String()))
	if err != nil {
		return nil, err
	}
	return &MasterKey{b: b}, nil
}

// LoadMasterKeyChain 加载链（批276）：env → command → file → 生成（仅当全未配置时
// 才生成随机钥匙——有配置而取不到=报错拒启，绝不静默生成新钥冒充旧钥，cred-rotate
// 头注在案教训）。dataDir 语义同 LoadMasterKey。
func LoadMasterKeyChain(ctx context.Context, envVal, command, dataDir string) (*MasterKey, error) {
	if envVal != "" {
		return LoadMasterKey(envVal, dataDir)
	}
	if command != "" {
		return LoadMasterKeyCommand(ctx, command)
	}
	return LoadMasterKey("", dataDir)
}

var errKeyCommandEmpty = errors.New("credentials.key_command 为空")

type errKeyCommandFailed struct {
	err    error
	stderr string
}

func (e errKeyCommandFailed) Error() string {
	return "主密钥命令执行失败: " + e.err.Error() + "（stderr: " + e.stderr + "）"
}
func (e errKeyCommandFailed) Unwrap() error { return e.err }
