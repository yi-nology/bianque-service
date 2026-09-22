package netguard

import "testing"

func TestCheckURL(t *testing.T) {
	cases := []struct {
		name         string
		url          string
		allowPrivate bool
		wantErr      bool
	}{
		{"外网 https 放行", "https://oapi.dingtalk.com/send?x=1", true, false},
		{"外网 http 放行", "http://example.com/hook", false, false},
		{"回环拒绝", "http://127.0.0.1:8900/api", true, true},
		{"回环名拒绝", "http://localhost/x", true, true},
		{"云元数据拒绝", "http://169.254.169.254/latest/meta-data/", true, true},
		{"未指定地址拒绝", "http://0.0.0.0/x", true, true},
		{"私网放行（allowPrivate）", "http://192.168.1.10:8080/hook", true, false},
		{"私网拒绝（严格档）", "http://10.0.0.5/hook", false, true},
		{"非 http scheme 拒绝", "file:///etc/passwd", true, true},
		{"缺 host 拒绝", "http:///path", true, true},
	}
	for _, tc := range cases {
		err := CheckURL(tc.url, tc.allowPrivate)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: CheckURL(%q) err=%v wantErr=%v", tc.name, tc.url, err, tc.wantErr)
		}
	}
}
