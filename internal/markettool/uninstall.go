package markettool

// uninstall.go 治理面（易用性批次，生命周期补全）：install/upgrade/update 之外，
// 「移除/启停」此前只有控制台一条路——CLI 补齐并共用同一套零配置目标解析：
//
//	uninstall <name...>       卸载 market 包/迷你包：--api 走插件 API（目录入
//	                          experts/_trash/ 可找回、注销登记+热重载；core 治理
//	                          铁律拒绝）；--dest 把落盘目录移出（同 _trash 语义，
//	                          服务没起时用）。
//	enable|disable <name...>  包级启停：启停态记在 bq_plugin 登记面——只有服务在
//	                          跑时有意义，仅 --api 模式。
//
// 多名为顺带循环：单个失败不中断其余（update 同口径），退出时报失败数。
// 名字接受迷你包（<pack>.<expert>）——登记面/目录面都按名寻址，无需特判。

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	ekiterrors "github.com/oekit/pkg/errors"
)

// parseTargetFlags 治理面命令（uninstall/enable/disable）的通用目标+凭据 flag 面：
// 无 --url——这些操作只对已装项，不涉及来源。返回解析好的 target、凭据、以及
// flag 之后的尾随位置参（调用方并入名字串）。
func parseTargetFlags(sub, what string, args []string) (target, string, string, string, []string, error) {
	fs := flag.NewFlagSet(sub, flag.ExitOnError)
	api := fs.String("api", "", fmt.Sprintf("扁鹊实例基址；--api/--dest 皆缺省时自动探测本机 %s", defaultAPIBase))
	token := fs.String("token", "", "API Bearer token（缺省回落 "+envToken+"）")
	user := fs.String("user", "", "API 登录用户名（缺省回落 "+envUser+"）")
	pass := fs.String("pass", "", "API 登录口令（缺省回落 "+envPass+"）")
	dest := fs.String("dest", "", "落盘面：experts 目录路径（服务没起时按目录处理）")
	fs.Parse(args)
	tgt, err := resolveTarget(*api, *dest, what)
	if err != nil {
		return target{}, "", "", "", nil, err
	}
	tgt.announce()
	tok, usr, pwd := resolveCreds(*token, *user, *pass)
	return tgt, tok, usr, pwd, fs.Args(), nil
}

func cmdUninstall(args []string) error {
	names, rest := splitPositionalNames(args)
	tgt, tok, usr, pwd, trailing, err := parseTargetFlags("uninstall", "卸载目标", rest)
	if err != nil {
		return err
	}
	names = append(names, trailing...) // 尾随位置参形态：uninstall --api <实例> demo
	if len(names) == 0 {
		return ekiterrors.New("插件名必填（可多个；迷你包按 <包>.<专家> 名，如 uninstall k8s-ops docker-ops）")
	}
	failed, lastErr := 0, error(nil)
	for _, n := range names {
		var err error
		if tgt.API != "" {
			err = apiUninstall(tgt.API, tok, usr, pwd, n)
		} else {
			err = destUninstall(tgt.Dest, n)
		}
		if err != nil {
			fmt.Printf("失败 %s：%v\n", n, err)
			failed++
			lastErr = err
			continue
		}
		fmt.Printf("已卸载 %s\n", n)
	}
	// 单名失败=指路直达（汇总裁决会吞掉行动指引）；多名失败=计数+逐行详情已打。
	if failed == 1 && len(names) == 1 {
		return lastErr
	}
	if failed > 0 {
		return ekiterrors.Newf("%d 个包卸载失败（其余已完成，详情见各行）", failed)
	}
	return nil
}

func cmdEnable(args []string) error  { return cmdToggle(args, true) }
func cmdDisable(args []string) error { return cmdToggle(args, false) }

func cmdToggle(args []string, enabled bool) error {
	verb := "启用"
	op := "enable"
	if !enabled {
		verb = "禁用"
	}
	names, rest := splitPositionalNames(args)
	tgt, tok, usr, pwd, trailing, err := parseTargetFlags(op, "启停目标", rest)
	if err != nil {
		return err
	}
	if tgt.Dest != "" {
		return ekiterrors.Newf("%s 仅 --api 模式适用（启停态记在 bq_plugin 登记面，落盘目录无登记概念）", verb)
	}
	names = append(names, trailing...)
	if len(names) == 0 {
		return ekiterrors.New("插件名必填（可多个；含迷你包名）")
	}
	failed, lastErr := 0, error(nil)
	for _, n := range names {
		if err := apiToggle(tgt.API, tok, usr, pwd, n, enabled); err != nil {
			fmt.Printf("失败 %s：%v\n", n, err)
			failed++
			lastErr = err
			continue
		}
		fmt.Printf("已%s %s\n", verb, n)
	}
	if failed == 1 && len(names) == 1 {
		return lastErr
	}
	if failed > 0 {
		return ekiterrors.Newf("%d 个包%s失败（其余已完成，详情见各行）", failed, verb)
	}
	return nil
}

// apiUninstall API 卸载：先在登记面定名（未装/core 各给行动指路），再 POST 卸载。
// 服务端动作=目录入 experts/_trash/（可找回）+注销+reload，reload 失败服务端自回滚。
func apiUninstall(base, token, user, pass, name string) error {
	source, exists, err := apiProbePackAt(base, token, user, pass, name)
	if err != nil {
		return err
	}
	if !exists {
		return ekiterrors.Newf("插件 %s 未安装（登记面无此名；若是落盘残留目录清理：uninstall %s --dest <experts 目录>）", name, name)
	}
	if source == "core" {
		return ekiterrors.Newf("插件 %s 是内置 core 包，不可卸载（治理铁律；社区接管版 source=market 可卸，卸载并重启自动还原内置版）", name)
	}
	return apiNameOp(base, token, user, pass, "uninstall", name, map[string]any{"name": name, "operator": "bq-markettool"})
}

// apiToggle 包级启停：disable 面带 core 治理铁律预检（enable core 合法——还原语义）。
func apiToggle(base, token, user, pass, name string, enabled bool) error {
	source, exists, err := apiProbePackAt(base, token, user, pass, name)
	if err != nil {
		return err
	}
	if !exists {
		return ekiterrors.Newf("插件 %s 未安装（启停只对登记面在位包有意义）", name)
	}
	if !enabled && source == "core" {
		return ekiterrors.Newf("插件 %s 是内置 core 包，不可禁用（治理铁律）；要停用社区接管版请卸 market 版以还原内置", name)
	}
	return apiNameOp(base, token, user, pass, "enable", name, map[string]any{"name": name, "enabled": enabled})
}

// apiNameOp 对登记名发管理操作：POST /api/v1/plugins/<name>/<op>，体带 name（path+json
// 服务端一致收）。迷你包名的 "." 为合法 path 段，仍走 PathEscape 防御。
func apiNameOp(base, token, user, pass, op, name string, payload map[string]any) error {
	base = normalizeAPIBase(base)
	if token == "" && user != "" {
		t, err := apiLogin(base, user, pass)
		if err != nil {
			return err
		}
		token = t
	}
	body, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/api/v1/plugins/%s/%s", base, url.PathEscape(name), op)
	req, _ := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 120 * time.Second}).Do(req)
	if err != nil {
		return apiDialHint(base, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return &apiError{status: resp.StatusCode, body: raw}
	}
	return nil
}

// destUninstall 落盘移除：experts/<name>/ 移入 <dest>/_trash/<name>-<ts>/（可找回，
// 与服务端 Uninstall 同形态；下划线前缀目录平台装载面缺省跳过，不会被当成包）。
func destUninstall(dest, name string) error {
	target := filepath.Join(dest, name)
	fi, err := os.Stat(target)
	if err != nil || !fi.IsDir() {
		return ekiterrors.Newf("包目录不存在：%s（--dest 应指向 experts 目录；经 API 装的包请 uninstall %s --api <实例>）", target, name)
	}
	trash := filepath.Join(dest, "_trash")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return err
	}
	stashed := filepath.Join(trash, fmt.Sprintf("%s-%s", name, time.Now().Format("20060102-150405")))
	if err := os.Rename(target, stashed); err != nil {
		return ekiterrors.Wrapf(err, "移入 %s 失败", stashed)
	}
	fmt.Printf("目录已移入（可找回）：%s\n", stashed)
	return nil
}
