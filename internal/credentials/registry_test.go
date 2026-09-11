package credentials

import (
	"strings"
	"testing"
	"testing/fstest"
)

func loadBuiltin(t *testing.T) *Registry {
	t.Helper()
	reg, errs := NewRegistry()
	if len(errs) != 0 {
		t.Fatalf("内建类型加载失败: %v", errs)
	}
	return reg
}

func TestBuiltinTypes(t *testing.T) {
	reg := loadBuiltin(t)
	ssh, ok := reg.Get("ssh")
	if !ok {
		t.Fatal("缺 ssh 类型")
	}
	if !ssh.Testable() || ssh.Spec.Inject.Renderer != "ssh-host" {
		t.Fatal("ssh 类型 test/renderer 声明缺失")
	}
	kc, ok := reg.Get("kubeconfig")
	if !ok {
		t.Fatal("缺 kubeconfig 类型")
	}
	if kc.Testable() {
		t.Fatal("kubeconfig v1 不应 testable")
	}
	if len(reg.List()) != 2 {
		t.Fatalf("类型数 = %d", len(reg.List()))
	}
}

func TestRegistryTwoRoundRef(t *testing.T) { // ssh.via 引用 ssh 自身：两轮加载后应通过
	reg := loadBuiltin(t)
	ssh, _ := reg.Get("ssh")
	for _, f := range ssh.Spec.Fields {
		if f.Kind == "credential_ref" && f.RefType != "ssh" {
			t.Fatalf("via ref_type 应解析为 ssh: %q", f.RefType)
		}
	}
}

func TestBadTypeDefCollected(t *testing.T) {
	bad := &fstest.MapFS{
		"broken.yaml": &fstest.MapFile{Data: []byte("api_version: credential.bianque.io/v9\nkind: CredentialType\nmetadata:\n  name: broken\n")},
	}
	_, errs := NewRegistryFrom(bad)
	if len(errs) == 0 {
		t.Fatal("坏类型应收集错误而非 panic")
	}
	if !strings.Contains(errs[0].Error(), "broken") {
		t.Fatalf("错误应指明类型: %v", errs)
	}
}
