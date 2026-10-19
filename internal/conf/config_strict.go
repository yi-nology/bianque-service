// 配置严格模式：未知键拒载（顶层 + 各节递归）。
//
// 问题形态（易用性缺口 P2）：配置里**拼错的键被静默丢弃**，平台照常启动、
// 照常运行——但那一项根本没生效。运维看到的是「我明明配了，怎么没用」，
// 而日志里什么线索都没有。已有的 MCPServer 严格校验（internal/conf/
// config_mcp.go）证明了这条路的价值：拼错 concurrency 启动即拒，别让它
// 永远串行。
//
// 为什么合法键**从结构体反射推导**而不是手写白名单：手写白名单与结构体是
// 两套事实源，**必然漂移**——而漂移的方向恰恰是最坏的：白名单漏一个键 =
// 平台**起不来**（所有配置拒载）。结构体是唯一事实源，合法键由它推导，
// 漏键在结构上不可能发生。
//
// 递归边界（有意为之，逐条都有理由）：
//   - **map 的键是动态的**（mcp.servers.<名字>、step_timeout_overrides.<键>）
//     → 不校验 map 的键名，只递归校验其**值**；
//   - **实现了 yaml.Unmarshaler 的类型自己管**（Duration/MCPAuth/MCPServer
//     已有各自的校验）→ 整段跳过，保留它们的专门错误信息（通用校验先跑
//     会把「mcp.servers: 未知配置键」降级成通用文案）；
//   - **merge key（<<）** 是 yaml 的合法锚点合并语法 → 放行，不当未知键；
//   - **alias 节点**（*anchor）→ 解析到锚点本体再判。
package conf

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// yamlUnmarshaler 自定义反序列化接口（类型自带严格校验时由它自己负责）。
var yamlUnmarshaler = reflect.TypeOf((*yaml.Unmarshaler)(nil)).Elem()

// configStructType 顶层配置类型。strictValidate 判定「自带 Unmarshaler 就
// 跳过」时**要排除它自己**——Config 正是通用递归的入口，Config 实现了
// UnmarshalYAML（否则递归永远进不去，这是个自指陷阱：入口类型恰好命中了
// 「自带 Unmarshaler 就跳过」这条规则）。
var configStructType = reflect.TypeOf(Config{})

// UnmarshalYAML 顶层严格校验：未知顶层键启动即拒（对标 MCPServer 的既有
// 纪律，推广到整棵配置树）。嵌套各节由 strictValidate 递归判定。
func (c *Config) UnmarshalYAML(value *yaml.Node) error {
	if err := strictValidate(value, configStructType, "配置"); err != nil {
		return err
	}
	type plain Config
	return value.Decode((*plain)(c))
}

// strictValidate 递归校验未知键。t 为该节点对应的 Go 类型；path 为嵌套
// 路径（错误信息用，如「配置.storage.sqlite」）。
func strictValidate(node *yaml.Node, t reflect.Type, path string) error {
	if node == nil || t == nil {
		return nil
	}
	// 别名节点：解析到锚点本体再判（yaml 的 *anchor 引用）。
	if node.Kind == yaml.AliasNode {
		node = node.Alias
		if node == nil {
			return nil
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Map:
		// map 键动态：只递归校验值（值类型才是 struct 时才有意义）。
		if node.Kind != yaml.MappingNode {
			return nil
		}
		vt := t.Elem()
		for i := 0; i+1 < len(node.Content); i += 2 {
			if err := strictValidate(node.Content[i+1], vt, path+"."+node.Content[i].Value); err != nil {
				return err
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if node.Kind != yaml.SequenceNode {
			return nil
		}
		for _, item := range node.Content {
			if err := strictValidate(item, t.Elem(), path+"[]"); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		// 自带 Unmarshaler 的类型自己管（Duration/MCPAuth/MCPServer）。
		// **排除 Config 自身**——它是通用递归的入口（见 configStructType 注）。
		if t != configStructType && reflect.PointerTo(t).Implements(yamlUnmarshaler) {
			return nil
		}
		if node.Kind != yaml.MappingNode {
			return nil
		}
		keys := structYamlKeys(t)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if key == "<<" {
				continue // merge key：yaml 锚点合并语法，合法
			}
			ft, ok := keys[key]
			if !ok {
				return fmt.Errorf("%s: 未知配置键 %q（合法键: %s）",
					path, key, strings.Join(sortedYamlKeys(keys), "/"))
			}
			if err := strictValidate(node.Content[i+1], ft, path+"."+key); err != nil {
				return err
			}
		}
		return nil
	default:
		return nil
	}
}

// structYamlKeys 从结构体推导合法 yaml 键 → 字段类型。规则对齐 yaml.v3：
// yaml tag 名为 "-" 的忽略；inline（含匿名内嵌）键并入父级；无 tag 的用
// 小写字段名。
func structYamlKeys(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.PkgPath != "" {
			continue // 非导出字段
		}
		tag := f.Tag.Get("yaml")
		name, opts, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" {
			// 匿名内嵌且无 tag：yaml.v3 默认内联（键并入父级）。
			for k, v := range structYamlKeys(f.Type) {
				out[k] = v
			}
			continue
		}
		if strings.Contains(opts, "inline") {
			for k, v := range structYamlKeys(f.Type) {
				out[k] = v
			}
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		out[name] = f.Type
	}
	return out
}

// sortedYamlKeys 键集排序（错误信息里给稳定、可读的合法键清单）。
func sortedYamlKeys(keys map[string]reflect.Type) []string {
	out := make([]string, 0, len(keys))
	for k := range keys {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
