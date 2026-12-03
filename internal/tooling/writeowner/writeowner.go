// Package writeowner 是「状态列写者单源」门禁的判定实现（批次五百一十四）。
//
// # 为什么需要它
//
// 本仓反复记录的同族病是「声明面 ≠ 执行面」：权限矩阵声明了能力词但无人消费
// （批次四百三十八）、架构 policy 的 requires 是死条文（批次三百五十四）、
// 事件词表登记了但发布点写裸字符串（批次五百一十）。**状态列的写者**属于这一族，
// 只是症状更隐蔽：
//
//   - 会话状态机有 model.SessionTransitions 白名单，迁移合法性校验在 repo 层单点
//     （repo.TransitionSessionStatus）——但「谁可以调它」此前**没有任何判据**；
//   - 一旦某个 service 或 engine 簇为了省一次往返直接
//     db.Model(&model.Session{}).Update("status", ...)，白名单**照样被绕过**：它只拦
//     「from→to 不合法」，不拦「谁来改」。状态机有两道门，此前只钉了一道；
//   - 写者分散的后果是不可复盘：状态被改坏时无法回答「哪个包有权改」，因为答案
//     从来不存在，只有「今天恰好写在哪里」的现状。
//
// # 判定口径
//
// 本门禁消费一份**声明**（缺省 docs/write-owners.yaml）：每个 <表>.<列> 只准列出的
// 包写。声明是**意图**，扫描是**事实**，二者不符即红——方向与 rbac-check 同：放过
// 一个多出来的写者只是噪声，漏掉一个才是缺口的来源。
//
// 四条判据：
//
//  1. write-owner-unlisted：写了已登记列，但包不在该列的 writers 里；
//  2. write-owner-unobserved：登记的列**一次可识别的写都没有**——要么列名写错（那
//     条声明是死的），要么写点全落在扫描看不见的形态里（形同没有门禁）。两者都必须
//     显形，不能「登记了就以为管住了」（同 docs/VULN_ALLOWLIST.txt 豁免过期即红）；
//  3. write-owner-empty-scan：扫描面为空（0 个非测试 .go 文件）即失败——门禁最安静
//     的死法是「扫到 0 个文件然后说没问题」；
//  4. write-owner-schema：声明自身不合法（列名形态、writers 空、无理由、重复登记）
//     一律失败，不静默降级——写错一条声明会让「谁可以写」变成永远为真的判定。
//
// # 已知盲区（写在这里而不是藏着）
//
// AST 只能认**结构可判**的写点。以下形态不判：裸 SQL
// （db.Exec("UPDATE bq_x SET ...")）、Updates(结构体) / Save(&model.X{})（列由零值
// 与显式赋值共同决定，静态不可知）、表名经变量传递、GORM 钩子内的写。盲区不假装能
// 判，但扫描会把**认不出的写调用逐条登记**（--dump 打印），让盲区规模可见——盲区
// 不可见才是真危险。
package writeowner

// Owner 一条声明：某列只准这些包（目录前缀）写。
type Owner struct {
	// Column <表>.<列> 形态，表名与 model 包 TableName 的返回值逐字一致。
	Column string `yaml:"column"`
	// Writers 允许写的包（相对仓根的目录，如 internal/repo）。按目录前缀匹配到
	// 子目录，故 internal/repo 同时覆盖 internal/repo/xxx。
	Writers []string `yaml:"writers"`
	// Why 为什么要单源。**必填**：不带理由的登记会变成事实上的永久豁免，下一个人
	// 无法判断它还是不是当前意图（同 docs/PKGCOV_NO_TEST.txt 纪律）。
	Why string `yaml:"why"`
}

// Registry 声明文件形态。
type Registry struct {
	Version int     `yaml:"version"`
	Owners  []Owner `yaml:"owners"`
}

// Write 一次可识别的写点。
type Write struct {
	Table  string
	Column string
	Pkg    string
	File   string
	Line   int
	// Form 写点形态（update / update_column / updates_map），仅供排障。
	Form string
}

// Scan 扫描结果：事实面 + 盲区面。
type Scan struct {
	Writes []Write
	// Files 解析过的非测试文件数（空扫描面判据用）。
	Files int
	// WriteCalls 见到的写调用总数（含认不出表/列的）——与 Writes 的差即盲区规模。
	WriteCalls int
	// Unresolved 认不出的写点（"文件:行 原因"）。
	Unresolved []string
}
