// 配置静态校验面：只看**配置文件本身**，不叠加环境变量、不连任何外部依赖。
//
// 为什么需要这一层（升级前预检的能力缺口）：配置严格模式（config_strict.go）
// 让未知键**启动即拒**——这是有意的破坏性变更（CHANGELOG「配置严格模式推广到
// 整棵配置树」条明写「一份写错键的配置会让平台直接起不来」），但它只在
// **进程启动那一刻**才生效。而升级手册（docs/UPGRADE_ROLLBACK_RUNBOOK.md §2）
// 的序是「备份 → migrate status → 停旧起新 → 观察」——**没有停机前先验配置
// 这一步**。于是运维在停机窗口里换完二进制才发现配置有旧键 → 新版起不来 →
// 只能回滚，而错误信息（未知键 + 合法键清单）就在启动日志里。
//
// 这一层提供的正是那个缺失的「先验」能力：读文件 → 严格解析 → 报出全部问题。
//
// # 与 LoadFrom 的分工（不是替代）
//
//	StaticCheck  只看文件：未知键 / 结构性错误。**不读环境变量、不连 DB。**
//	LoadFrom     完整加载：文件 + 环境变量覆盖 + 缺省补齐 + 语义校验。
//
// 两者都要，因为二者能发现的失效面不同：
//   - 静态层能发现**升级引入的**问题（旧键在新版本不存在）——这正是升级预检
//     要抓的，且它与环境/DB 无关，**在运维机器上就能跑**；
//   - 运行时层能发现**环境相关**的问题（cluster 缺 BQ_CREDENTIAL_KEY 等），
//     但它要求预检环境与运行环境一致，否则误报。
//
// # 报全部问题而非首个即停
//
// 严格模式是「首个未知键即拒」——启动时这是对的（快速失败、错误信息聚焦）。
// 但预检的价值恰恰是**一次告诉运维所有要改的地方**：只报第一个 → 运维改完
// 再跑一次又撞第二个 → 停机窗口里反复试错。故本层收集全部问题。
package conf

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// StaticIssue 一条静态配置问题。
type StaticIssue struct {
	// Path 出问题的键路径（顶层=键名，嵌套=点分路径）。
	Path string
	// Msg 问题描述。
	Msg string
}

// StaticCheckResult 静态校验结果。
type StaticCheckResult struct {
	// Path 被检查的配置文件路径。
	Path string
	// Issues 全部问题（已按路径排序）。空 = 该文件通过静态校验。
	Issues []StaticIssue
}

// OK 是否通过（无问题）。
func (r StaticCheckResult) OK() bool { return len(r.Issues) == 0 }

// String 渲染成可直接贴给运维的多行报告。
func (r StaticCheckResult) String() string {
	if r.OK() {
		return fmt.Sprintf("%s: 配置静态校验通过", r.Path)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: 配置静态校验未通过（%d 项）\n", r.Path, len(r.Issues))
	for _, is := range r.Issues {
		fmt.Fprintf(&b, "  - %s: %s\n", is.Path, is.Msg)
	}
	return strings.TrimRight(b.String(), "\n")
}

// StaticCheckFile 对单个配置文件做静态校验（只读文件，不改任何东西）。
//
// 读文件失败也算一条问题（路径写错 / 文件不存在）——预检工具报不出「文件不在」
// 就等于让人自己去猜。
func StaticCheckFile(path string) StaticCheckResult {
	res := StaticCheckResult{Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		res.Issues = append(res.Issues, StaticIssue{Path: path, Msg: "读取失败: " + err.Error()})
		return res
	}
	return StaticCheck(path, data)
}

// StaticCheck 对配置文本做静态校验（未知键 + 结构错误）。
//
// 结构错误（yaml 语法坏、类型不匹配）与未知键分开报：前者 yaml.Unmarshal
// 直接返回错误、拿不到键级信息；后者逐键判定。两类都要收——预检要一次说全。
func StaticCheck(path string, data []byte) StaticCheckResult {
	res := StaticCheckResult{Path: path}

	// 第一遍：宽松解到通用 map，收集 yaml 层面的问题（语法/类型）。
	var probe map[string]any
	if err := yaml.Unmarshal(data, &probe); err != nil {
		res.Issues = append(res.Issues, StaticIssue{Path: path, Msg: "配置语法/类型错误: " + err.Error()})
		// 语法坏时严格解析必然也失败，不必再跑（跑不出更多信息）。
		return res
	}

	// 第二遍：严格解析（未知键拒载）。逐键收集而非首错即停——
	// 预检要一次报全，省得运维在停机窗口里反复试错。
	var c Config
	strictErr := yaml.Unmarshal(data, &c)
	if strictErr != nil {
		res.Issues = append(res.Issues, collectUnknownKeys(data, &c)...)
		if len(res.Issues) == 0 {
			// 严格解析报错但没能拆成键级问题（自定义 Unmarshaler 内部的校验，
			// 如 MCPServer 的 concurrency 非法 / Duration 格式错）——保留原文。
			res.Issues = append(res.Issues, StaticIssue{Path: path, Msg: strictErr.Error()})
		}
	}
	sort.SliceStable(res.Issues, func(i, j int) bool { return res.Issues[i].Path < res.Issues[j].Path })
	return res
}

// collectUnknownKeys 收集配置里的**全部**未知键（而非首个）。
//
// 复用 config_strict.go 的同一套判据（结构体反射推导合法键）——判据面只有
// 一份：本层与启动时的拒载口径**逐字一致**，否则预检说 OK 而启动仍拒载，
// 预检就白做了。
func collectUnknownKeys(data []byte, c *Config) []StaticIssue {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil
	}
	// yaml.Unmarshal 到 Node 得到的是 **DocumentNode**，真实映射节点在 Content[0]
	// ——直接拿 DocumentNode 当 MappingNode 判，等于顶层一个键都看不到
	// （表现为「只报出 1 个未知键」：DocumentNode 不是 MappingNode，递归不进）。
	if len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	var out []StaticIssue
	collectUnknownInNode(root, configStructType, "", &out)
	return out
}

// collectUnknownInNode 递归收集未知键（与 strictValidate 同边界、同判据）。
func collectUnknownInNode(node *yaml.Node, t reflect.Type, path string, out *[]StaticIssue) {
	if node == nil || t == nil {
		return
	}
	if node.Kind == yaml.AliasNode {
		node = node.Alias
		if node == nil {
			return
		}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Map:
		if node.Kind != yaml.MappingNode {
			return
		}
		vt := t.Elem()
		for i := 0; i+1 < len(node.Content); i += 2 {
			collectUnknownInNode(node.Content[i+1], vt, joinPath(path, node.Content[i].Value), out)
		}
		return
	case reflect.Slice, reflect.Array:
		if node.Kind != yaml.SequenceNode {
			return
		}
		for _, item := range node.Content {
			collectUnknownInNode(item, t.Elem(), path+"[]", out)
		}
		return
	case reflect.Struct:
		if t != configStructType && reflect.PointerTo(t).Implements(yamlUnmarshaler) {
			return
		}
		if node.Kind != yaml.MappingNode {
			return
		}
		keys := structYamlKeys(t)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			if key == "<<" {
				continue
			}
			ft, ok := keys[key]
			if !ok {
				full := joinPath(path, key)
				*out = append(*out, StaticIssue{Path: full, Msg: fmt.Sprintf("未知配置键（该键在当前版本已不存在或拼写有误；合法键: %s）",
					strings.Join(sortedYamlKeys(keys), "/"))})
				continue
			}
			collectUnknownInNode(node.Content[i+1], ft, joinPath(path, key), out)
		}
	}
}

// joinPath 拼点分路径（顶层不加点）。
func joinPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
