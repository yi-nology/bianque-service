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
				return fmt.Errorf("%s: %s", path, unknownKeyDetail(key, keys))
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

// unknownKeyDetail 未知键的**统一文案**（启动拒载面与配置预检面共用）。
//
// 为什么必须共用：**两处说法不一致时，运维会怀疑「到底是规则变了还是工具坏了」**——
// 预检说「合法键: a/b/c」，启动却说「未知配置键 x（合法键: d/e/f）」，第一反应
// 是工具坏了。这是「同一事实两个真相源」的典型形态（与 doctor 假红同族：
// argv 判据与环境变量判据各说各话）。判据面早已统一（同一套反射推导），
// 本轮把**文案面**也收成一处。
//
// 文案三段：键名（哪个拼错了）→ 近似建议（你是不是想写 X）→ 合法键清单（限量）。
func unknownKeyDetail(key string, keys map[string]reflect.Type) string {
	parts := []string{"该键在当前版本已不存在或拼写有误"}
	if near := nearKey(key, keys); near != "" {
		parts = append(parts, fmt.Sprintf("是否想写 %q？", near))
	}
	parts = append(parts, "合法键: "+strings.Join(shownYamlKeys(keys), "/"))
	return fmt.Sprintf("未知配置键 %q（%s）", key, strings.Join(parts, "；"))
}

// maxLegalKeysShown 错误信息里最多列出的合法键个数。
//
// 为什么限量：顶层结构体有 200+ 字段，全列出来是**噪音**——运维在几百个键里
// 找自己拼错的那个，比不给清单更糟。列出「最接近的 12 个 + 总数」才可用。
// （与 oekit/core v0.10.0 的 config.WithStrict 同口径，算法亦同。）
const maxLegalKeysShown = 12

// shownYamlKeys 取要展示的合法键清单：前 maxLegalKeysShown 个 + 总数说明。
func shownYamlKeys(keys map[string]reflect.Type) []string {
	all := sortedYamlKeys(keys)
	if len(all) <= maxLegalKeysShown {
		return all
	}
	out := make([]string, 0, maxLegalKeysShown+1)
	out = append(out, all[:maxLegalKeysShown]...)
	out = append(out, fmt.Sprintf("（共 %d 个，仅列前 %d 个）", len(all), maxLegalKeysShown))
	return out
}

// nearKey 在合法键里找与 key 编辑距离最近且足够接近的候选；没有则空串。
//
// 为什么值得做：未知键错误的常见形态是**拼错**（storage.sqite /
// max_open_conns 写成 max_open_conn）。只列合法键清单，运维仍要自己肉眼比对
// 两百个键；给出最近候选，一眼可辨。上游 oekit/core v0.10.0 的 config 严格
// 模式带同一能力（未知键错误带「是否想写 X」），本仓接同一口径——
// **判据与文案同源，免得两边说法不一致**。
//
// 阈值随键长放宽（与上游同）：长键多一个字符很常见。
func nearKey(key string, keys map[string]reflect.Type) string {
	best, bestDist := "", 1<<30
	for _, c := range sortedYamlKeys(keys) {
		d := editDistance(strings.ToLower(key), strings.ToLower(c))
		limit := 1
		if len(key) >= 5 {
			limit = 2
		}
		if d < bestDist && d <= limit {
			best, bestDist = c, d
		}
	}
	return best
}

// editDistance 编辑距离（Levenshtein），只算长度差以内的 DP。
func editDistance(a, b string) int {
	ar, br := []rune(a), []rune(b)
	if len(ar) == 0 {
		return len(br)
	}
	if len(br) == 0 {
		return len(ar)
	}
	prev := make([]int, len(br)+1)
	cur := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ar); i++ {
		cur[0] = i
		for j := 1; j <= len(br); j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(br)]
}

// min3 三数取小（避免引入 math 包的泛型 Min，Go 1.21+ 内置 min 只支持有序类型）。
func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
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
