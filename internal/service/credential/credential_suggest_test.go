// SuggestTargetNames 单测：只出 enabled 的 ssh/kubeconfig 实例名（主机/集群下拉数据源）。
package credential

import (
	"context"
	"testing"
)

func TestSuggestTargetNames(t *testing.T) {
	svc, _, _ := newCredSvc(t)
	ctx := context.Background()
	admin := adminViewerOf()
	if _, err := svc.Create(ctx, "ssh", "host-01", map[string]string{"address": "10.1.1.1", "username": "ops"}, nil, "tester", "", "", admin); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "kubeconfig", "106", map[string]string{"kubeconfig": "dGVzdA=="}, nil, "tester", "", "", admin); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "ssh", "host-off", map[string]string{"address": "10.1.1.2", "username": "ops"}, nil, "tester", "", "", admin); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetEnabled(ctx, "host-off", false, "tester"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(ctx, "lark", "lk1", map[string]string{"app_id": "a", "app_secret": "s"}, nil, "tester", "", "", admin); err != nil {
		t.Fatal(err)
	}
	hosts, clusters := svc.SuggestTargetNames(ctx, admin)
	if len(hosts) != 1 || hosts[0] != "host-01" {
		t.Fatalf("应只出 enabled ssh 实例: %v", hosts)
	}
	if len(clusters) != 1 || clusters[0] != "106" {
		t.Fatalf("应只出 enabled kubeconfig 实例: %v", clusters)
	}
}
