package credentials

import (
	"strings"
	"testing"
)

func TestRenderSSHHost(t *testing.T) {
	out, err := renderSSHHost("kylin-39", map[string]string{
		"address": "10.1.1.39", "port": "22", "username": "ops",
		"private_key": "PEM", "via": "jump",
	}, "/abs/staging")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Host kylin-39", "HostName 10.1.1.39", "Port 22", "User ops",
		"IdentityFile /abs/staging/keys/kylin-39.pem", "IdentitiesOnly yes",
		"ProxyJump jump", "StrictHostKeyChecking accept-new",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("缺 %q:\n%s", want, out)
		}
	}
}

func TestRenderSSHHostNoKeyNoVia(t *testing.T) {
	out, err := renderSSHHost("n1", map[string]string{"address": "h", "username": "u"}, "/s")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "IdentityFile") || strings.Contains(out, "ProxyJump") {
		t.Fatalf("无私钥/via 不应生成对应行:\n%s", out)
	}
}

func TestRenderSSHHostMissingFields(t *testing.T) {
	if _, err := renderSSHHost("n1", map[string]string{"address": "h"}, "/s"); err == nil {
		t.Fatal("缺 username 应报错")
	}
}

func TestInterpolate(t *testing.T) {
	got := Interpolate("${staging_dir}/kubeconfig/${name}.yaml", "prod", map[string]string{}, "/s")
	if got != "/s/kubeconfig/prod.yaml" {
		t.Fatalf("got %q", got)
	}
	if got := Interpolate("host=${name} user=${username}", "n", map[string]string{"username": "ops"}, "/s"); got != "host=n user=ops" {
		t.Fatalf("字段插值异常: %q", got)
	}
}
