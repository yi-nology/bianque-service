// Package tools 引擎内置工具（非 MCP）：随二进制分发、宿主进程直接执行。
// 当前仅 script_validate——脚本静态校验（vendored validate.py，只校验不执行）。
package tools

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
)

//go:embed validate.py
var validatePy string

// ScriptValidateArgs script_validate 工具入参。
type ScriptValidateArgs struct {
	// Script 完整脚本内容（bash/python/ansible yaml）。
	Script string `json:"script" jsonschema:"required,description=完整脚本内容（bash/python/ansible）"`
}

// NewScriptValidate 构造 script_validate 工具（eino InvokableTool，schema 自动推导）。
func NewScriptValidate() (tool.InvokableTool, error) {
	return utils.InferTool("script_validate",
		"对 bash/python 脚本做静态校验：危险命令模式扫描 + 语法检查。返回 JSON：{status, findings[]}。只校验不执行。",
		func(ctx context.Context, args ScriptValidateArgs) (string, error) {
			return run(ctx, args.Script)
		})
}

func run(ctx context.Context, script string) (string, error) {
	if script == "" {
		return "", fmt.Errorf("script 为空")
	}
	dir, err := os.MkdirTemp("", "bq-validate-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	py := filepath.Join(dir, "validate.py")
	if err := os.WriteFile(py, []byte(validatePy), 0o644); err != nil {
		return "", err
	}
	candidate := filepath.Join(dir, "candidate.sh")
	if err := os.WriteFile(candidate, []byte(script), 0o600); err != nil {
		return "", err
	}

	// validate.py 用法：<script_path> <script_type>——类型从内容推断（shebang/特征）。
	// 类型名必须与 validate.py 的通道名精确一致（"python"，不是 "py"——此前错位导致
	// 所有 python 脚本落 unsupported 分支 fail，python 通道整体不可用）。
	scriptType := "bash"
	switch {
	case strings.Contains(script, "python") || strings.Contains(script, "import "):
		scriptType = "python"
	case strings.Contains(script, "hosts:") || strings.Contains(script, "tasks:"):
		scriptType = "ansible"
	}
	cmd := exec.CommandContext(ctx, "python3", py, candidate, scriptType)
	cmd.Env = append(os.Environ(), "BQ_VALIDATE_ANY_PATH=1")
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return "", fmt.Errorf("validate.py 执行失败: %w", err)
	}
	// 非零退出码 = 校验失败——输出仍是 JSON 协议，透传给模型自纠。
	return string(out), nil
}
