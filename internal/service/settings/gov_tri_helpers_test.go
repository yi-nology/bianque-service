package settings

// 三态指针字面量助手（批次四百七十一）：UpdateGovReq 字段全指针化后，
// 测试里显式提交值一律经 pi/pb/pf/ps 构造（nil=缺席=回落文件基座；
// 显式 0/空串/false=该值本身）。

func pi(v int) *int         { return &v }
func pb(v bool) *bool       { return &v }
func pf(v float64) *float64 { return &v }
func ps(v string) *string   { return &v }
