package im

// im_channel_more_test.go —— 通道输入校验与 kind 注册表的覆盖清偿：
// SupportedChannelKinds（字典序派生单源）+ validateChannelInput 四分支逐条。

import (
	"sort"
	"strings"
	"testing"
)

// TestSupportedChannelKinds 注册表派生：非空、严格字典序、与注册表键集一致。
func TestSupportedChannelKinds(t *testing.T) {
	kinds := SupportedChannelKinds()
	if len(kinds) == 0 {
		t.Fatal("通道注册表不应为空")
	}
	if !sort.StringsAreSorted(kinds) {
		t.Fatalf("应字典序: %v", kinds)
	}
	if len(kinds) != len(ChannelKindRegistry) {
		t.Fatalf("应与注册表键数一致: %d vs %d", len(kinds), len(ChannelKindRegistry))
	}
	for _, k := range kinds {
		if _, ok := ChannelKindRegistry[k]; !ok {
			t.Fatalf("派生清单含未知键 %q", k)
		}
	}
	// loopback 是内置调试件：不得出现在可入库清单（注册表单注释口径）。
	for _, k := range kinds {
		if strings.Contains(k, "loopback") {
			t.Fatalf("调试件 loopback 不应入可支持清单: %v", kinds)
		}
	}
}

// TestValidateChannelInput 结构校验逐分支（凭证引用深校验单独走，不在此表）。
func TestValidateChannelInput(t *testing.T) {
	bad := func(name string, in *ChannelInput, why string) {
		t.Helper()
		if err := validateChannelInput(in); err == nil {
			t.Fatalf("%s: 应拒绝（%s）", name, why)
		}
	}
	bad("空 slug", &ChannelInput{Slug: "", Kind: "wecom", CredentialRef: "c"}, "slug 正则")
	bad("非法字符 slug", &ChannelInput{Slug: "坏 slug!", Kind: "wecom", CredentialRef: "c"}, "slug 正则")
	bad("超长 slug", &ChannelInput{Slug: strings.Repeat("a", 65), Kind: "wecom", CredentialRef: "c"}, "slug 长度")
	bad("未知 kind", &ChannelInput{Slug: "ok-slug", Kind: "nope", CredentialRef: "c"}, "kind 词表")
	bad("空凭证引用", &ChannelInput{Slug: "ok-slug", Kind: "wecom"}, "credential_ref 必填")
	bad("非法 group_routing", &ChannelInput{Slug: "ok-slug", Kind: "wecom", CredentialRef: "c", GroupRouting: "weird"}, "group_routing 词表")

	ok := &ChannelInput{Slug: "Ok.Slug-1", Kind: "wecom", CredentialRef: "cred-1"}
	if err := validateChannelInput(ok); err != nil {
		t.Fatalf("合法输入应通过: %v", err)
	}
	ok2 := &ChannelInput{Slug: "ok2", Kind: "wecom", CredentialRef: "c", GroupRouting: "member"}
	if err := validateChannelInput(ok2); err != nil {
		t.Fatalf("member 路由应通过: %v", err)
	}
}
