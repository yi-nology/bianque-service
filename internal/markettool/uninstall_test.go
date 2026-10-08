package markettool

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 治理面测试：API 卸载/启停走桩登记面（httptest），落盘卸载走临时目录。
// 所有命令都必须带显式 --api/--dest——不给目标会触发真实自动发现，
// 开发机 8900 有实例时等于对活实例发起真实卸载。

type opCall struct {
	path string
	body map[string]any
}

// fakePluginAPI 桩：/api/v1/plugins/admin 列给定 (name,source)；任意
// /api/v1/plugins/<name>/<op> POST 记录 path+body 并回成功信封。
func fakePluginAPI(t *testing.T, plugins ...[2]string) (*httptest.Server, *[]opCall) {
	t.Helper()
	var calls []opCall
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/plugins/admin" {
			rows := []map[string]string{}
			for _, p := range plugins {
				rows = append(rows, map[string]string{"name": p[0], "source": p[1]})
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"plugins": rows}})
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		calls = append(calls, opCall{path: r.URL.Path, body: body})
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"code":0,"data":{"ok":true}}`)
	}))
	t.Cleanup(srv.Close)
	t.Setenv(envAPI, "")
	t.Setenv(envToken, "")
	t.Setenv(envUser, "")
	t.Setenv(envPass, "")
	return srv, &calls
}

func TestCmdUninstallAPI(t *testing.T) {
	srv, calls := fakePluginAPI(t, [2]string{"demo", "market"}, [2]string{"os-basics", "core"})
	if err := cmdUninstall([]string{"demo", "--api", srv.URL}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 || (*calls)[0].path != "/api/v1/plugins/demo/uninstall" {
		t.Fatalf("应恰好一次卸载调用，实得 %+v", *calls)
	}
	if (*calls)[0].body["name"] != "demo" || (*calls)[0].body["operator"] != "bq-markettool" {
		t.Fatalf("请求体缺字段: %v", (*calls)[0].body)
	}
	// core 治理铁律：预检拦下，不发 POST。
	err := cmdUninstall([]string{"os-basics", "--api", srv.URL})
	if err == nil || !strings.Contains(err.Error(), "治理铁律") {
		t.Fatalf("core 应拒卸并指路: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatal("core 预检失败不应发卸载请求")
	}
	// 未装名字：指路 --dest 清理形态。
	err = cmdUninstall([]string{"ghost", "--api", srv.URL})
	if err == nil || !strings.Contains(err.Error(), "未安装") || !strings.Contains(err.Error(), "--dest") {
		t.Fatalf("未装应指路: %v", err)
	}
	// 尾随位置参形态。
	if err := cmdUninstall([]string{"--api", srv.URL, "demo"}); err != nil {
		t.Fatalf("尾随名字形态: %v", err)
	}
}

func TestCmdUninstallMultiNoHalt(t *testing.T) {
	srv, calls := fakePluginAPI(t, [2]string{"demo", "market"})
	err := cmdUninstall([]string{"demo", "ghost", "--api", srv.URL})
	if err == nil || !strings.Contains(err.Error(), "1 个包卸载失败") {
		t.Fatalf("多名字部分失败应报数: %v", err)
	}
	if len(*calls) != 1 {
		t.Fatalf("ghost 失败不影响 demo 已执行: %+v", *calls)
	}
}

func TestCmdUninstallRequiresName(t *testing.T) {
	if err := cmdUninstall([]string{"--dest", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "插件名必填") {
		t.Fatalf("空名字应报错: %v", err)
	}
}

func TestCmdUninstallDest(t *testing.T) {
	dest := t.TempDir()
	packDir := writeMiniPack(t, dest, "demo")
	if err := cmdUninstall([]string{"demo", "--dest", dest}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(packDir); !os.IsNotExist(err) {
		t.Fatal("包目录应已移出")
	}
	trash, err := os.ReadDir(filepath.Join(dest, "_trash"))
	if err != nil || len(trash) != 1 || !strings.HasPrefix(trash[0].Name(), "demo-") {
		t.Fatalf("应入 _trash/demo-<ts>，实得 %v (%v)", trash, err)
	}
	// 再卸=目录不存在，指路 API 形态。
	err = cmdUninstall([]string{"demo", "--dest", dest})
	if err == nil || !strings.Contains(err.Error(), "包目录不存在") || !strings.Contains(err.Error(), "--api") {
		t.Fatalf("缺失目录应指路: %v", err)
	}
}

func TestCmdToggle(t *testing.T) {
	srv, calls := fakePluginAPI(t, [2]string{"demo", "market"}, [2]string{"os-basics", "core"})
	if err := cmdDisable([]string{"demo", "--api", srv.URL}); err != nil {
		t.Fatal(err)
	}
	last := (*calls)[len(*calls)-1]
	if last.path != "/api/v1/plugins/demo/enable" || last.body["enabled"] != false {
		t.Fatalf("disable 应 POST enable enabled=false: %+v", last)
	}
	if err := cmdEnable([]string{"demo", "--api", srv.URL}); err != nil {
		t.Fatal(err)
	}
	last = (*calls)[len(*calls)-1]
	if last.body["enabled"] != true {
		t.Fatalf("enable 应 POST enabled=true: %+v", last)
	}
	// core 禁用拒；core 启用不拦（还原语义）。
	nCalls := len(*calls)
	if err := cmdDisable([]string{"os-basics", "--api", srv.URL}); err == nil || !strings.Contains(err.Error(), "治理铁律") {
		t.Fatalf("core 禁用应拒: %v", err)
	}
	if len(*calls) != nCalls {
		t.Fatal("core 禁用预检失败不应发请求")
	}
	if err := cmdEnable([]string{"os-basics", "--api", srv.URL}); err != nil {
		t.Fatalf("core 启用应放行: %v", err)
	}
	// 落盘模式无登记面。
	if err := cmdDisable([]string{"demo", "--dest", t.TempDir()}); err == nil || !strings.Contains(err.Error(), "仅 --api 模式") {
		t.Fatalf("--dest 应拒: %v", err)
	}
	// 迷你包名（含点）path 正确透传。
	srv2, calls2 := fakePluginAPI(t, [2]string{"demo.e1", "market"})
	if err := cmdDisable([]string{"demo.e1", "--api", srv2.URL}); err != nil {
		t.Fatal(err)
	}
	if (*calls2)[0].path != "/api/v1/plugins/demo.e1/enable" {
		t.Fatalf("迷你包名 path: %s", (*calls2)[0].path)
	}
}
