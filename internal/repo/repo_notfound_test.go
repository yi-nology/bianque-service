package repo

// 批次五百三十九：IsNotFound 是「资源不存在 vs 读瞬时失败」的唯一判据。
//
// 它存在的原因：扫描兜底类调用方读一行有两种失败，代价完全相反——永久缺失的行每轮
// 重新占一次扫描窗口（攒够 Limit 条整条扫描停摆且零痕迹），瞬时失败却必须留给下一轮
// （标记了等于永久放弃一次补推）。判据落在**结构字段** BizCode 上，不是错误文本。

import (
	"errors"
	"fmt"
	"testing"

	ekiterrors "github.com/oekit/pkg/errors"
)

func TestIsNotFound(t *testing.T) {
	typedNil := (*ekiterrors.BizError)(nil)
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil 不是找不到", nil, false},
		{"getOr404 的 404 业务错误", notFoundf("会话 %s 不存在", "s1"), true},
		{"NewBizError(404) 也算（HTTPCode 留 0，故判 BizCode）", ekiterrors.NewBizError(404, "项目不存在"), true},
		{"被 %w 包一层仍然认得出", fmt.Errorf("读会话失败: %w", notFoundf("会话不存在")), true},
		{"400 不是找不到", ekiterrors.NewBadRequestError("参数非法"), false},
		{"409 不是找不到", ekiterrors.NewConflictError("状态冲突"), false},
		{"业务码 1001 不是找不到", ekiterrors.NewBizError(1001, "余额不足"), false},
		{"普通错误不是找不到（瞬时故障必须走重试）", errors.New("connection reset by peer"), false},
		{"typed-nil 不算命中（取 BizCode 就是空指针解引用）", error(typedNil), false},
	}
	for _, c := range cases {
		if got := IsNotFound(c.err); got != c.want {
			t.Errorf("%s: IsNotFound(%v) = %v, want %v", c.name, c.err, got, c.want)
		}
	}
}
