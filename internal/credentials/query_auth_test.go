package credentials

// query_auth 声明式查询鉴权单测（批次二百零五）：Compose 三形态（header/bearer/basic）
// 值取自字段、Validate 矩阵（kind 词表/字段存在性/basic 双字段）。

import (
	"net/http/httptest"
	"testing"
)

func TestQueryAuthCompose(t *testing.T) {
	fields := map[string]string{"token": "tok-1", "username": "ops", "api_token": "jira-tok"}

	h := (&QueryAuthSpec{Kind: "header", Name: "PRIVATE-TOKEN", Field: "token"}).Compose(fields)
	req := httptest.NewRequest("GET", "http://x", nil)
	h(req)
	if req.Header.Get("PRIVATE-TOKEN") != "tok-1" {
		t.Fatalf("header 形态异常: %v", req.Header)
	}

	b := (&QueryAuthSpec{Kind: "bearer", Field: "token"}).Compose(fields)
	req2 := httptest.NewRequest("GET", "http://x", nil)
	b(req2)
	if req2.Header.Get("Authorization") != "Bearer tok-1" {
		t.Fatalf("bearer 形态异常: %v", req2.Header)
	}

	ba := (&QueryAuthSpec{Kind: "basic", UserField: "username", Field: "api_token"}).Compose(fields)
	req3 := httptest.NewRequest("GET", "http://x", nil)
	ba(req3)
	if u, p, ok := req3.BasicAuth(); !ok || u != "ops" || p != "jira-tok" {
		t.Fatalf("basic 形态异常: %s/%s/%v", u, p, ok)
	}

	if none := (&QueryAuthSpec{Kind: "none"}).Compose(fields); none != nil {
		t.Fatal("none 应匿名")
	}
}

func TestQueryAuthValidate(t *testing.T) {
	base := func(qa *QueryAuthSpec) *CredentialType {
		return &CredentialType{
			APIVersion: APIVersion, Kind: "CredentialType",
			Metadata: TypeName{Name: "qa", Title: "QA", Category: "generic"},
			Spec: TypeSpec{
				Fields:    []FieldDef{{Name: "base_url", Kind: "string"}, {Name: "token", Kind: "secret", Required: true}},
				QueryAuth: qa,
			},
		}
	}
	renderers := renderersNames()
	if vs := base(&QueryAuthSpec{Kind: "header", Name: "PRIVATE-TOKEN", Field: "token"}).Validate(nil, renderers); len(vs) != 0 {
		t.Fatalf("合法 header 形态应过: %v", vs)
	}
	if vs := base(&QueryAuthSpec{Kind: "header", Field: "ghost"}).Validate(nil, renderers); len(vs) == 0 {
		t.Fatal("未声明字段应拒")
	}
	if vs := base(&QueryAuthSpec{Kind: "basic", Field: "token"}).Validate(nil, renderers); len(vs) == 0 {
		t.Fatal("basic 缺 user_field 应拒")
	}
	if vs := base(&QueryAuthSpec{Kind: "magic", Field: "token"}).Validate(nil, renderers); len(vs) == 0 {
		t.Fatal("kind 越表应拒")
	}
	if vs := base(nil).Validate(nil, renderers); len(vs) != 0 {
		t.Fatalf("nil query_auth 应过: %v", vs)
	}
}
