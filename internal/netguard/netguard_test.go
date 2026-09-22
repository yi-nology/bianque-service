package netguard

import "testing"

func TestCheckURL(t *testing.T) {
	cases := []struct {
		name         string
		url          string
		allowPrivate bool
		allowLoop    bool
		wantErr      bool
	}{
		{"外网 https 放行", "https://oapi.dingtalk.com/send?x=1", true, false, false},
		{"外网 http 放行", "http://example.com/hook", false, false, false},
		{"回环拒绝（外部输入面）", "http://127.0.0.1:8900/api", true, false, true},
		{"回环名拒绝", "http://localhost/x", true, false, true},
		{"回环放行（凭证探测）", "http://127.0.0.1:18940/metrics", true, true, false},
		{"云元数据拒绝", "http://169.254.169.254/latest/meta-data/", true, false, true},
		{"未指定地址拒绝", "http://0.0.0.0/x", true, false, true},
		{"私网放行（allowPrivate）", "http://192.168.1.10:8080/hook", true, false, false},
		{"私网拒绝（严格档）", "http://10.0.0.5/hook", false, false, true},
		{"非 http scheme 拒绝", "file:///etc/passwd", true, false, true},
		{"缺 host 拒绝", "http:///path", true, false, true},
	}
	for _, tc := range cases {
		err := CheckURL(tc.url, tc.allowPrivate, tc.allowLoop)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: CheckURL(%q) err=%v wantErr=%v", tc.name, tc.url, err, tc.wantErr)
		}
	}
}
