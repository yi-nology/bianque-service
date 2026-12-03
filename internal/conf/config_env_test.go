package conf

import (
	"testing"
)

// TestAllowExampleSecretsEnv 容器部署免改配置文件显式放行示例密钥（鉴权开启时
// 示例 alert token 会拒启动；注释承诺的 env 此前未接线）。
func TestAllowExampleSecretsEnv(t *testing.T) {
	for _, v := range []string{"1", "true", "TRUE"} {
		t.Setenv("BQ_ALLOW_EXAMPLE_SECRETS", v)
		c := &Config{}
		applyEnvOverrides(c)
		if !c.Security.AllowExampleSecrets {
			t.Fatalf("BQ_ALLOW_EXAMPLE_SECRETS=%q 应置 true", v)
		}
	}
	for _, v := range []string{"0", "false", "off"} {
		t.Setenv("BQ_ALLOW_EXAMPLE_SECRETS", v)
		c := &Config{}
		applyEnvOverrides(c)
		if c.Security.AllowExampleSecrets {
			t.Fatalf("BQ_ALLOW_EXAMPLE_SECRETS=%q 不应置 true", v)
		}
	}
}
