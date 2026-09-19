package platform

import (
	"encoding/json"
	"reflect"
	"testing"
)

// 移植真相源：ask-ops/tools.py:20-57（_RPM_IDS/_DEBIAN_IDS/_FAMILY_LIKE_HINTS/_parse_platform）。
func TestParseOSRelease(t *testing.T) {
	tests := []struct {
		name string
		text string
		want *Profile
	}{
		{
			name: "Kylin 大写 ID 归一小写 + 带引号 ID_LIKE 剥引号 → rpm",
			text: `NAME="Kylin Linux Advanced Server"
ID=Kylin
PRETTY_NAME="Kylin Linux Advanced Server V10"
VERSION_ID="V10"
ID_LIKE="rhel fedora centos"
VARIANT="Server"`,
			want: &Profile{
				DistroID:   "kylin",
				IDLike:     "rhel fedora centos",
				PrettyName: "Kylin Linux Advanced Server V10",
				Version:    "V10",
				Variant:    "Server",
				Family:     "rpm",
			},
		},
		{
			name: "Ubuntu → debian",
			text: "ID=ubuntu\nVERSION_ID=\"22.04\"\n",
			want: &Profile{DistroID: "ubuntu", Version: "22.04", Family: "debian"},
		},
		{
			name: "未知 ID + ID_LIKE=debian → debian（子串兜底）",
			text: "ID=mysuperdistro\nID_LIKE=debian\n",
			want: &Profile{DistroID: "mysuperdistro", IDLike: "debian", Family: "debian"},
		},
		{
			name: "扩充发行版：SLES（带引号 ID_LIKE）→ rpm",
			text: "ID=\"sles\"\nID_LIKE=\"suse opensuse\"\n",
			want: &Profile{DistroID: "sles", IDLike: "suse opensuse", Family: "rpm"},
		},
		{
			name: "扩充发行版：Alibaba Cloud Linux → rpm",
			text: "ID=alinux\nID_LIKE=\"rhel fedora centos anolis\"\nVERSION_ID=\"V3\"\n",
			want: &Profile{DistroID: "alinux", IDLike: "rhel fedora centos anolis", Version: "V3", Family: "rpm"},
		},
		{
			name: "扩充发行版：TencentOS（tlinux）→ rpm",
			text: "ID=tlinux\n", want: &Profile{DistroID: "tlinux", Family: "rpm"},
		},
		{
			name: "扩充发行版：openCloudOS 显式 ID → rpm",
			text: "ID=opencloudos\nID_LIKE=rhel\n",
			want: &Profile{DistroID: "opencloudos", IDLike: "rhel", Family: "rpm"},
		},
		{
			name: "扩充发行版：Amazon Linux ID_LIKE 兜底 → rpm",
			text: "ID=amzn\nID_LIKE=\"centos rhel fedora\"\n",
			want: &Profile{DistroID: "amzn", IDLike: "centos rhel fedora", Family: "rpm"},
		},
		{
			name: "扩充发行版：NeoKylin（中标麒麟）→ rpm",
			text: "ID=NeoKylin\n",
			want: &Profile{DistroID: "neokylin", Family: "rpm"},
		},
		{
			name: "扩充发行版：Kali → debian",
			text: "ID=kali\nID_LIKE=debian\n",
			want: &Profile{DistroID: "kali", IDLike: "debian", Family: "debian"},
		},
		{
			name: "完全未知发行版 → unknown",
			text: "ID=somerandomos\n",
			want: &Profile{DistroID: "somerandomos", Family: "unknown"},
		},
		{
			name: "单引号值剥引号",
			text: "ID='rocky'\n",
			want: &Profile{DistroID: "rocky", Family: "rpm"},
		},
		{
			name: "注释行与无等号行跳过",
			text: "# comment line\nno equals sign here\nID=fedora\n   # indented comment\n",
			want: &Profile{DistroID: "fedora", Family: "rpm"},
		},
		{
			name: "空输入 → nil",
			text: "",
			want: nil,
		},
		{
			name: "无任何目标字段 → nil",
			text: "HOME_URL=\"https://example.com\"\n\n",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseOSRelease(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v want %+v", got, tt.want)
			}
		})
	}
}

// JSON 键契约：distro_id,id_like,pretty_name,version,variant,family。
func TestProfileJSONKeys(t *testing.T) {
	b, err := json.Marshal(&Profile{
		DistroID: "kylin", IDLike: "rhel", PrettyName: "p",
		Version: "v", Variant: "Server", Family: "rpm",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"distro_id":"kylin","id_like":"rhel","pretty_name":"p","version":"v","variant":"Server","family":"rpm"}`
	if string(b) != want {
		t.Fatalf("got %s want %s", b, want)
	}
}

// 移植真相源：ask-ops/common.py:376-382（_detect_system_type）。
func TestDetectSystemType(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"Kylin Linux Advanced Server V10", "server"},
		{"Ubuntu Desktop 22.04", "desktop"},
		{"Ubuntu 22.04.3 LTS", "unknown"},
		{"统信 UOS 服务器版 V20", "server"},
		{"银河麒麟桌面操作系统 V10", "desktop"},
		{"", "unknown"},
	}
	for _, tt := range tests {
		if got := DetectSystemType(tt.raw); got != tt.want {
			t.Fatalf("DetectSystemType(%q) = %q, want %q", tt.raw, got, tt.want)
		}
	}
}
