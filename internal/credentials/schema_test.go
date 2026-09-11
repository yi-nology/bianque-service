package credentials

import "testing"

func baseType() *CredentialType {
	return &CredentialType{
		APIVersion: APIVersion, Kind: "CredentialType",
		Metadata: TypeName{Name: "ssh", Title: "SSH 凭证", Maturity: "stable"},
		Spec: TypeSpec{
			Fields: []FieldDef{
				{Name: "address", Title: "地址", Kind: "string", Required: true},
				{Name: "private_key", Title: "私钥", Kind: "secret_multiline", Mask: "fingerprint"},
			},
			Inject: InjectSpec{
				Renderer: "ssh-host",
				Files: []FileSpec{
					{Path: "ssh_config.d/${name}.conf", Mode: "0600"},
					{Path: "keys/${name}.pem", Mode: "0600", ContentFrom: "private_key", When: "private_key != ''"},
				},
				Env: []EnvSpec{{Name: "BQ_SSH_CONFIG_DIR", Value: "${staging_dir}/ssh_config.d"}},
			},
		},
	}
}

func renderersOK() map[string]bool { return map[string]bool{"ssh-host": true} }

func TestValidateOK(t *testing.T) {
	if errs := baseType().Validate(map[string]bool{}, renderersOK()); len(errs) != 0 {
		t.Fatalf("合法类型不应报错: %v", errs)
	}
}

func TestValidateMatrix(t *testing.T) {
	cases := []struct {
		name string
		mut  func(*CredentialType)
	}{
		{"api_version 主版本不识别", func(c *CredentialType) { c.APIVersion = "credential.bianque.io/v2" }},
		{"类型名非法", func(c *CredentialType) { c.Metadata.Name = "SSH!" }},
		{"字段名非法", func(c *CredentialType) { c.Spec.Fields[0].Name = "Address" }},
		{"kind 不在词表", func(c *CredentialType) { c.Spec.Fields[0].Kind = "text" }},
		{"enum 缺 options", func(c *CredentialType) { c.Spec.Fields[0].Kind = "enum" }},
		{"ref 缺 ref_type", func(c *CredentialType) { c.Spec.Fields[0].Kind = "credential_ref" }},
		{"ref 引用未声明类型", func(c *CredentialType) {
			c.Spec.Fields[0].Kind, c.Spec.Fields[0].RefType = "credential_ref", "mysql"
		}},
		{"路径逃逸", func(c *CredentialType) { c.Spec.Inject.Files[0].Path = "../evil/${name}.conf" }},
		{"绝对路径", func(c *CredentialType) { c.Spec.Inject.Files[0].Path = "/etc/passwd" }},
		{"mode 非白名单", func(c *CredentialType) { c.Spec.Inject.Files[0].Mode = "0777" }},
		{"env 名非法", func(c *CredentialType) { c.Spec.Inject.Env[0].Name = "lower_case" }},
		{"未知 renderer", func(c *CredentialType) { c.Spec.Inject.Renderer = "nope" }},
		{"renderer 文件条目多于一个", func(c *CredentialType) {
			c.Spec.Inject.Files = append(c.Spec.Inject.Files, FileSpec{Path: "extra.conf", Mode: "0600"})
		}},
		{"content_from 未知字段", func(c *CredentialType) { c.Spec.Inject.Files[1].ContentFrom = "nope" }},
	}
	for _, tc := range cases {
		c := baseType()
		tc.mut(c)
		// ref 引用未声明类型用例需要非空 allNames（其余用例空集即可）
		var allNames map[string]bool
		if tc.name == "ref 引用未声明类型" {
			allNames = map[string]bool{"ssh": true}
		}
		if errs := c.Validate(allNames, renderersOK()); len(errs) == 0 {
			t.Errorf("%s: 应报错", tc.name)
		}
	}
}

func TestValidateRefOK(t *testing.T) { // ref 指向已声明类型应通过（两轮加载语义）
	c := baseType()
	c.Spec.Fields = append(c.Spec.Fields, FieldDef{Name: "via", Title: "跳板", Kind: "credential_ref", RefType: "ssh"})
	if errs := c.Validate(map[string]bool{"ssh": true}, renderersOK()); len(errs) != 0 {
		t.Fatalf("合法 ref 不应报错: %v", errs)
	}
}

func TestTestable(t *testing.T) {
	if baseType().Testable() {
		t.Fatal("无 test 声明不应 testable")
	}
	c := baseType()
	c.Spec.Test = &TestSpec{Server: "ask-ops", Tool: "probe_host", Args: map[string]string{"host": "${name}"}, SuccessPath: "reachable", SuccessValue: "true"}
	if !c.Testable() {
		t.Fatal("有 test 声明应 testable")
	}
	c.Spec.Test.SuccessPath = "" // 缺 success 判定 → 加载期应报错
	if errs := c.Validate(map[string]bool{}, renderersOK()); len(errs) == 0 {
		t.Fatal("test 缺 SuccessPath 应报错")
	}
}

func TestIsUnsafePath(t *testing.T) {
	for _, p := range []string{"/etc/passwd", "../x", "a/../../x", ".."} {
		if !isUnsafePath(p) {
			t.Errorf("%q 应判不安全", p)
		}
	}
	for _, p := range []string{"keys/${name}.pem", "ssh_config.d/${name}.conf", "a/b.yaml"} {
		if isUnsafePath(p) {
			t.Errorf("%q 应判安全", p)
		}
	}
}
