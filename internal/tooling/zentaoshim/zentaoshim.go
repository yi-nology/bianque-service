// Package zentaoshim 是 zentao-mini MCP 桥的 stdio 协议垫片。
//
// 为什么需要（2026-11-20 实弹，215 生产）：zentao-mini 桥（站点自备二进制
// zentao-mini-mcp）只实现 stateless MCP 2026-07-28——initialize 一律
// -32601 method not found，每个请求都要求 params._meta 里带协议版本；而平台
// MCP 客户端（mcpkit v0.14.0 的 stdio 路径）只会先走 initialize 握手，且握手
// 请求上注入的 _meta 版本为空 ⇒ 桥回 `unsupported protocol version: ""`，
// probe 报 protocol 失败、工具面 0 个。直探实证：server/discover 正常、
// 带 _meta 的 tools/list 正常（11 工具）、initialize 无论带不带版本都拒。
//
// 本垫片在 stdio 通道上补这一层协议转换：本地应答 initialize（声明现代版本
// 2026-07-28），吞掉 notifications/*，其余请求逐行原样透传给真实桥——客户端
// 拿到现代版本后会按协议自动为每个请求注入 _meta，桥即正常服务。垫片不接触
// 也不改写工具参数之外的任何内容，凭据仍由平台凭证平面经 env 注入子进程。
//
// 退休条件（任一落地即删除本包与 tooling 登记行）：
//  1. mcpkit 的 stdio 建连改为 server/discover 先行（上游 issue 待提）；
//  2. zentao-mini 恢复 initialize 兼容。
package zentaoshim

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"

	"github.com/oagentkit/runtime/procx"
)

// modernProtocol zentao-mini 桥唯一支持的协议版本（stateless 2026-07-28）。
const modernProtocol = "2026-07-28"

// childExitGrace 客户端 stdin 关闭后等真实桥退出的宽限（超时即强杀）。
const childExitGrace = 5 * time.Second

// defaultPassEnv 透传给真实桥的环境变量**名字**（不是值）：zentao-mini 包凭证
// inject.env 的四个键。子进程环境一律由 procx.ChildEnv 白名单生成——平台已经
// 把凭证以这四个名字注入本进程，垫片只按名转发，绝不整份继承父环境
// （archcheck egress_full_env_inherit 纪律）。
//
// 与包凭证契约的一致性由 TestDefaultPassEnvMatchesPackCredentials 钉住：
// seed 里 credentials/zentao-mini.yaml 的 inject.env 改名/增删 ⇒ 该用例红。
var defaultPassEnv = []string{
	"ZENTAO_SERVER",
	"ZENTAO_ACCOUNT",
	"ZENTAO_PASSWORD",
	"ZENTAO_MINI_MCP_TOKEN",
}

// rpcHeader 只取分发所需的两个字段（id/method）；其余字段原样透传不解析。
type rpcHeader struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
}

// Main 命令行入口：zentao-shim [--pass-env NAME]... -- <真实 MCP server 命令> [参数...]。
// 不给 --pass-env 时用 defaultPassEnv；给了就整体替换（站点可精确收窄）。
func Main(args []string) int {
	var passEnv []string
	explicit := false
	i := 0
	for i < len(args) && args[i] != "--" {
		if args[i] == "--pass-env" && i+1 < len(args) {
			explicit = true
			passEnv = append(passEnv, args[i+1])
			i += 2
			continue
		}
		usage()
		return 2
	}
	if i >= len(args) { // 缺 "--" 分隔符
		usage()
		return 2
	}
	i++
	if !explicit {
		passEnv = defaultPassEnv
	}
	if len(args)-i < 1 {
		usage()
		return 2
	}
	if err := Run(os.Stdin, os.Stdout, args[i], args[i+1:], passEnv); err != nil {
		fmt.Fprintf(os.Stderr, "zentao-shim: %v\n", err)
		return 1
	}
	return 0
}

// usage 打印用法（参数错一律退出码 2，与 tooling 族其它子命令一致）。
func usage() {
	fmt.Fprintln(os.Stderr, "zentao-shim: 用法: zentao-shim [--pass-env NAME]... -- <真实 MCP server 命令> [参数...]")
}

// Run 运行垫片主循环：客户端报文从 clientIn 进入，应答写 clientOut；
// command/args 是真实 MCP server（stdio 子进程）；passEnv 是透传给它的环境变量名
// （值取自本进程——平台已按凭证契约注入；子进程环境由 procx.ChildEnv 白名单生成，
// 绝不整份继承父环境）。
func Run(clientIn io.Reader, clientOut io.Writer, command string, args, passEnv []string) error {
	cmd := exec.Command(command, args...)
	cmd.Stderr = os.Stderr
	cmd.Env = procx.ChildEnv(passEnv)
	childIn, err := cmd.StdinPipe()
	if err != nil {
		return ekiterrors.Wrap(err, "接子进程 stdin 失败")
	}
	childOut, err := cmd.StdoutPipe()
	if err != nil {
		return ekiterrors.Wrap(err, "接子进程 stdout 失败")
	}
	if err := cmd.Start(); err != nil {
		return ekiterrors.Wrap(err, "启动真实 MCP server 失败")
	}

	// 两个写入方（本地应答 + 子进程回包）共用一路输出，串行化到整行。
	var writeMu sync.Mutex
	writeClient := func(line []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, werr := clientOut.Write(append(line, '\n')); werr != nil {
			return werr
		}
		return nil
	}

	// 子进程 stdout → 客户端（真桥的应答与 server→client 请求原样透传）。
	childDone := make(chan error, 1)
	go func() {
		sc := bufio.NewScanner(childOut)
		sc.Buffer(make([]byte, 64*1024), 8<<20)
		for sc.Scan() {
			if werr := writeClient(sc.Bytes()); werr != nil {
				childDone <- werr
				return
			}
		}
		childDone <- sc.Err()
	}()

	sc := bufio.NewScanner(clientIn)
	sc.Buffer(make([]byte, 64*1024), 8<<20)
	for sc.Scan() {
		// 子进程已死：快速失败，让池侧走 redial 而不是在本进程里空转。
		select {
		case cerr := <-childDone:
			_ = cmd.Wait()
			if cerr != nil {
				return ekiterrors.Wrap(cerr, "真实 MCP server stdout 读取失败")
			}
			return errors.New("真实 MCP server 已退出")
		default:
		}
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var head rpcHeader
		if uerr := json.Unmarshal(line, &head); uerr != nil {
			fmt.Fprintf(os.Stderr, "zentao-shim: 客户端报文不是 JSON-RPC（丢弃）: %v\n", uerr)
			continue
		}
		switch {
		case head.Method == "initialize":
			// 本地应答握手：桥不实现 initialize，但客户端必须先握手才肯发后续请求。
			if werr := writeClient(localResult(head.ID, initializeResult())); werr != nil {
				return ekiterrors.Wrap(werr, "回写 initialize 应答失败")
			}
		case head.Method == "ping":
			// 现代协议下 ping 是 no-op；本地应答避免桥侧 method not found。
			if werr := writeClient(localResult(head.ID, map[string]any{})); werr != nil {
				return ekiterrors.Wrap(werr, "回写 ping 应答失败")
			}
		case strings.HasPrefix(head.Method, "notifications/"):
			// initialized 等通知：桥只认 stateless 请求，通知既不转发也不应答。
		default:
			if _, werr := childIn.Write(append(line, '\n')); werr != nil {
				return ekiterrors.Wrap(werr, "转发到真实 MCP server 失败")
			}
		}
	}
	if serr := sc.Err(); serr != nil {
		return ekiterrors.Wrap(serr, "读客户端 stdin 失败")
	}

	// 客户端关闭 stdin（平台在回收连接）：让桥随 EOF 退出，超时强杀。
	_ = childIn.Close()
	select {
	case <-childDone:
		_ = cmd.Wait() // 客户端主动关闭场景不计退出码
		return nil
	case <-time.After(childExitGrace):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil
	}
}

// initializeResult 本地握手应答：声明现代协议版本，能力面只需 tools
// （zentao-mini 只有工具；声明更多会诱导客户端发 resources/list 之类请求）。
func initializeResult() map[string]any {
	return map[string]any{
		"protocolVersion": modernProtocol,
		"capabilities": map[string]any{
			"tools": map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{"name": "zentao-mini", "version": "shim"},
	}
}

// localResult 组装本地应答（id 原样回显；通知类无 id 时按 null 处理）。
func localResult(id json.RawMessage, result any) []byte {
	if len(bytes.TrimSpace(id)) == 0 {
		id = json.RawMessage("null")
	}
	out, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
	if err != nil {
		return nil
	}
	return out
}
