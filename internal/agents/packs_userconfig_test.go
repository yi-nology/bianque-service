// 批598E userConfig 声明面测试：pack.yaml user_config 的装载期校验矩阵（key 正则/
// 包内唯一/type 词表/default 类型匹配——非法声明 fail-fast ⇒ 包 reload 失败）与
// PackMeta 透出。夹具复用 packs_test.go 的 packFS/packFS 基座。
package agents

import (
	"strings"
	"testing"
	"testing/fstest"
)

// ucFS 以 packFS() 为基座，把 k8s 的 pack.yaml 换成带 user_config 的变体。
func ucFS(manifest string) fstest.MapFS {
	fs2 := packFS()
	fs2["k8s/pack.yaml"] = mf(manifest)
	return fs2
}

const ucBase = "api_version: 1\nname: k8s\nversion: 0.1.0\n"

func TestLoadExpertsUserConfigHappyPath(t *testing.T) {
	fs2 := ucFS(ucBase + `user_config:
  - key: endpoint
    label: 服务端点
    type: string
    required: true
    default: "https://k8s.example.com"
  - key: insecure
    label: 跳过校验
    type: bool
    default: false
  - key: poll_interval
    label: 轮询秒数
    type: number
    default: 30
`)
	_, _, metas, _ := load(t, fs2, 5)
	var k8s *PackMeta
	for i := range metas {
		if metas[i].Name == "k8s" {
			k8s = &metas[i]
		}
	}
	if k8s == nil {
		t.Fatalf("k8s meta 缺失: %v", metas)
	}
	if len(k8s.UserConfig) != 3 {
		t.Fatalf("UserConfig=%+v", k8s.UserConfig)
	}
	if k8s.UserConfig[0].Key != "endpoint" || !k8s.UserConfig[0].Required {
		t.Fatalf("endpoint 声明错误: %+v", k8s.UserConfig[0])
	}
	if k8s.UserConfig[1].Default != false {
		t.Fatalf("bool default 解析错误: %#v", k8s.UserConfig[1].Default)
	}
	if k8s.UserConfig[2].Default != 30 {
		t.Fatalf("number default 解析错误: %#v", k8s.UserConfig[2].Default)
	}
}

func TestLoadExpertsUserConfigKeyIllegal(t *testing.T) {
	cases := map[string]string{
		"大写开头": "Endpoint",
		"数字开头": "1endpoint",
		"非法字符": "end-point",
		"空键":   "",
		"超长":   strings.Repeat("a", 65),
	}
	for name, key := range cases {
		fs2 := ucFS(ucBase + "user_config:\n  - key: " + key + "\n    label: 端点\n    type: string\n")
		_, err := LoadExperts(fs2, 5)
		if err == nil || !strings.Contains(err.Error(), "非法") {
			t.Fatalf("%s: 键法度未拦截 key=%q: %v", name, key, err)
		}
	}
}

func TestLoadExpertsUserConfigKeyDuplicate(t *testing.T) {
	fs2 := ucFS(ucBase + `user_config:
  - key: endpoint
    label: 端点
    type: string
  - key: endpoint
    label: 端点二
    type: string
`)
	_, err := LoadExperts(fs2, 5)
	if err == nil || !strings.Contains(err.Error(), "重复声明") {
		t.Fatalf("键重复未拦截: %v", err)
	}
}

func TestLoadExpertsUserConfigTypeVocabulary(t *testing.T) {
	fs2 := ucFS(ucBase + "user_config:\n  - key: endpoint\n    label: 端点\n    type: secret\n")
	_, err := LoadExperts(fs2, 5)
	if err == nil || !strings.Contains(err.Error(), "类型") {
		t.Fatalf("type 词表未拦截: %v", err)
	}
}

func TestLoadExpertsUserConfigDefaultTypeMismatch(t *testing.T) {
	cases := []struct {
		typ, def string
	}{
		{"string", "true"}, // bool 值给了 string 类型
		{"bool", `"yes"`},  // 字符串给了 bool 类型
		{"bool", "1"},      // yaml 1 是 int，不是 bool
		{"number", `"80"`}, // 字符串给了 number 类型
		{"number", "true"}, // bool 给了 number 类型
	}
	for _, c := range cases {
		fs2 := ucFS(ucBase + "user_config:\n  - key: opt\n    label: 项\n    type: " + c.typ + "\n    default: " + c.def + "\n")
		_, err := LoadExperts(fs2, 5)
		if err == nil || !strings.Contains(err.Error(), "不匹配") {
			t.Fatalf("default 类型不匹配未拦截 type=%s default=%s: %v", c.typ, c.def, err)
		}
	}
}

func TestLoadExpertsUserConfigDefaultTypeMatch(t *testing.T) {
	// int/float 都算 number；null/缺省视为未声明不参与匹配。
	fs2 := ucFS(ucBase + `user_config:
  - key: i
    label: 整数
    type: number
    default: 80
  - key: f
    label: 小数
    type: number
    default: 0.5
  - key: s
    label: 串
    type: string
    default: "x"
  - key: b
    label: 布尔
    type: bool
    default: true
  - key: n
    label: 空缺省
    type: string
    default:
`)
	if _, err := LoadExperts(fs2, 5); err != nil {
		t.Fatalf("合法 default 被拦截: %v", err)
	}
}

func TestLoadExpertsUserConfigNoDeclarationUnaffected(t *testing.T) {
	// 基座包无 user_config 声明 ⇒ metas.UserConfig 为空，装载不受影响。
	_, _, metas, _ := load(t, packFS(), 5)
	for _, m := range metas {
		if len(m.UserConfig) != 0 {
			t.Fatalf("未声明包不应有 UserConfig: %s %+v", m.Name, m.UserConfig)
		}
	}
}
