package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"git.enjoye.top/enjoydream/bianque/internal/conf"
)

// ${cfg:<key>} 包用户配置运行时注入（批598E 挂账清偿；kylin-insight v0.5.2 首个真包
// 触发条件：「出现首个真包声明且需要运行时取值」）。此前 pack.yaml user_config 只有
// 声明面与管理页表单（SetUserConfig 落盘 <root>/<pack>/config.yaml），mcp 定义里的
// 地址/令牌仍是写死缺省（kylin-insight 写死 127.0.0.1:5391 开发口）⇒ 装包后必须手改
// 站点 conf 才能指向真实观测服务——本函数让声明值直接进定义。
//
// 语义：
//   - 仅 FromPack 条目（包声明）参与；conf 原生条目原样（$VAR 环境语义不变）。
//   - url/headers/env 中的 ${cfg:key} → 包配置实际值；值缺失（文件无/键无）→ 空串。
//   - headers 空展开=丢弃该头（与 conf 段 $VAR 空展开纪律同款：空 Authorization 头
//     比没有头更糟）；「Bearer 」空令牌残留同样丢弃（占位只给了令牌位）。
//   - url 展开为空不剔除条目：连接失败可见 + config_incomplete 诊断（required 缺失
//     同判据）引导管理页补配——静默剔除会把「没配」伪装成「没装」。
var cfgPlaceRe = regexp.MustCompile(`\$\{cfg:([a-z][a-z0-9_]*)\}`)

// ExpandPackUserConfigFromDir 以 <root>/<pack>/config.yaml 为取值源的注入入口。
// root 空=未装配（零动作，返回原 map 引用不变——boot 早于 SetUserConfigDir 的路径
// 不因缺目录而炸）。单包文件缺失=该包零值（未配置不是错误）；YAML 解析失败=跳过
// 该包并保留原占位（坏配置留可见失败，不静默降级成空地址）。
func ExpandPackUserConfigFromDir(servers map[string]conf.MCPServer, root string) map[string]conf.MCPServer {
	if root == "" || len(servers) == 0 {
		return servers
	}
	// nil=不注入（保留占位，坏 YAML 的可见失败）；空 map=未配置（占位→空串）。
	cache := map[string]map[string]any{}
	return ExpandPackUserConfig(servers, func(pack string) map[string]any {
		if v, ok := cache[pack]; ok {
			return v
		}
		var values map[string]any
		raw, err := os.ReadFile(filepath.Join(root, pack, "config.yaml"))
		switch {
		case err == nil:
			if uerr := yaml.Unmarshal(raw, &values); uerr != nil {
				values = nil // 坏文件：占位保留原样（连接失败可见，不静默空地址）
			} else if values == nil {
				values = map[string]any{} // 空文件=未配置
			}
		case os.IsNotExist(err):
			values = map[string]any{} // 未配置：占位空展开（连接失败可见）
		default:
			values = nil // 读失败同坏文件：保留占位
		}
		cache[pack] = values
		return values
	})
}

// ExpandPackUserConfig 注入核心（lookup=pack → 用户配置实际值；纯函数，测试用）。
func ExpandPackUserConfig(servers map[string]conf.MCPServer, lookup func(pack string) map[string]any) map[string]conf.MCPServer {
	if len(servers) == 0 || lookup == nil {
		return servers
	}
	out := make(map[string]conf.MCPServer, len(servers))
	for name, sc := range servers {
		if sc.FromPack == "" {
			out[name] = sc
			continue
		}
		values := lookup(sc.FromPack)
		sc.URL = expandCfg(sc.URL, values)
		if len(sc.Headers) > 0 {
			hdrs := make(map[string]string, len(sc.Headers))
			for k, v := range sc.Headers {
				ex := expandCfg(v, values)
				if headerEmpty(ex) {
					continue // 空展开=丢头
				}
				hdrs[k] = ex
			}
			sc.Headers = hdrs
		}
		if len(sc.Env) > 0 {
			env := make([]string, 0, len(sc.Env))
			for _, e := range sc.Env {
				k, v, hasEq := strings.Cut(e, "=")
				if !hasEq {
					env = append(env, e)
					continue
				}
				ex := expandCfg(v, values)
				if ex == "" && strings.Contains(v, "${cfg:") {
					continue // 空展开=剔除（与 conf env 同纪律）
				}
				env = append(env, k+"="+ex)
			}
			sc.Env = env
		}
		out[name] = sc
	}
	return out
}

// expandCfg 替换串内全部 ${cfg:key}；值缺失→空串。非字符串标量（number/bool）按
// YAML 标量文本回填（Default 有 bool/number 类型，URL 场景罕见但类型面要闭合）。
func expandCfg(s string, values map[string]any) string {
	if values == nil || !strings.Contains(s, "${cfg:") {
		return s // nil=不注入（坏 YAML 保留占位）
	}
	return cfgPlaceRe.ReplaceAllStringFunc(s, func(m string) string {
		key := cfgPlaceRe.FindStringSubmatch(m)[1]
		v, ok := values[key]
		if !ok || v == nil {
			return ""
		}
		switch t := v.(type) {
		case string:
			return t
		case bool:
			if t {
				return "true"
			}
			return "false"
		default:
			return fmt.Sprint(t)
		}
	})
}

// headerEmpty 空头判定：整体空 / 「Bearer 」空令牌残留（占位只填了令牌位）。
// ⚠ 前缀判定必须用未裁剪原串——先 TrimSpace 会把 "Bearer " 剥成 "Bearer"（len 6
// 够不到 7），空令牌头漏网（实测反证）。
func headerEmpty(v string) bool {
	if strings.TrimSpace(v) == "" {
		return true
	}
	if len(v) >= 7 && strings.EqualFold(v[:7], "bearer ") && strings.TrimSpace(v[7:]) == "" {
		return true
	}
	return false
}
