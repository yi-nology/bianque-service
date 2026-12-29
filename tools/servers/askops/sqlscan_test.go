// sqlWriteScan/sqlTokens 单元测试：语句体写形态扫描（引号/注释/括号深度感知）
// 的全量用例——2026-10-02 安全批。
package askops

import "testing"

func TestSqlWriteScan(t *testing.T) {
	accepted := []string{
		// 纯读
		"SELECT * FROM users WHERE id = 1",
		"SELECT count(*) FROM pg_stat_activity",
		"SHOW GLOBAL STATUS LIKE 'Threads%'",
		// 函数调用形 INSERT()/REPLACE() 豁免（parenNext 判别）
		"SELECT INSERT('abc', 1, 2, 'x')",
		"SELECT REPLACE(name, 'a', 'b') FROM users",
		"WITH x AS (SELECT 1 AS deleted_flag) SELECT deleted_flag FROM x",
		// 字符串字面量/反引号标识符里的写关键词不构成语句
		"SELECT 'DELETE FROM users' AS note",
		"SELECT `delete_at`, `update_by` FROM t",
		"SELECT * FROM t /* INSERT INTO x */ WHERE id=1",
		"SELECT 1 -- DELETE FROM users\nFROM dual",
		// INTO @var（mysql 会话变量）
		"SELECT * FROM t INTO @v",
		"SELECT count(*) INTO @c FROM users",
		// EXPLAIN ANALYZE 只读执行
		"EXPLAIN ANALYZE SELECT * FROM users",
		"EXPLAIN (ANALYZE, BUFFERS) SELECT * FROM users",
		// PG 数据修改 CTE 的只读对照
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"WITH RECURSIVE t(n) AS (VALUES (1) UNION ALL SELECT n+1 FROM t WHERE n < 100) SELECT sum(n) FROM t",
		// 合法只读 CTE 任意深度都不应误拒
		"WITH a AS (SELECT 1), b AS (SELECT 2) SELECT * FROM a, b",
		"WITH a AS (SELECT * FROM (SELECT 1) s) SELECT * FROM a",
		"SELECT * FROM (SELECT INSERT('a', 1, 2, 'b')) x",
	}
	for _, sql := range accepted {
		if r := sqlWriteScan(sql); r != "" {
			t.Errorf("sqlWriteScan(%q) 应放行, got %v", sql, r)
		}
	}
	rejected := map[string]string{
		// INTO 落盘/建表（含 PG 裸标识符表名与关键字形态）
		"SELECT * FROM users INTO OUTFILE '/tmp/x'":         "mysql 落盘",
		"SELECT * FROM users INTO OUTFILE '/tmp/x' FROM t":  "mysql 落盘(尾置)",
		"SELECT * FROM users INTO DUMPFILE '/tmp/x'":        "mysql DUMPFILE",
		"SELECT * INTO newtable FROM users":                 "PG SELECT INTO 裸表名",
		"SELECT * INTO TABLE newtable FROM users":           "PG SELECT INTO TABLE",
		"SELECT * INTO TEMPORARY TABLE tmpx FROM users":     "PG 临时表",
		"WITH x AS (SELECT 1) SELECT * INTO y FROM x":       "CTE 主句 INTO",
		"SELECT * FROM (SELECT 1) AS t INTO OUTFILE '/tmp'": "子查询外 INTO",
		// 锁读
		"SELECT * FROM users WHERE id=1 FOR UPDATE":       "FOR UPDATE",
		"SELECT * FROM users FOR SHARE":                   "FOR SHARE",
		"SELECT * FROM users LOCK IN SHARE MODE":          "LOCK IN SHARE MODE",
		"WITH x AS (SELECT 1) SELECT * FROM x FOR UPDATE": "CTE 主句锁读",
		// EXPLAIN ANALYZE 真执行 DML / 数据修改 CTE / 顶层写动词
		"EXPLAIN ANALYZE INSERT INTO t VALUES (1)":            "PG EXPLAIN 执行 INSERT",
		"EXPLAIN ANALYZE DELETE FROM users":                   "PG EXPLAIN 执行 DELETE",
		"EXPLAIN (ANALYZE, BUFFERS) UPDATE t SET a=1":         "PG EXPLAIN 括号选项后 DML",
		"WITH x AS (SELECT 1) DELETE FROM t":                  "PG 数据修改 CTE",
		"WITH x AS (SELECT 1) UPDATE t SET a=1":               "数据修改 CTE UPDATE",
		"WITH x AS (SELECT 1) REPLACE INTO t SELECT * FROM x": "数据修改 CTE REPLACE",
		"WITH x AS (SELECT 1) MERGE INTO t USING x ON (true)": "数据修改 CTE MERGE",
		// PG 数据修改 CTE：写动词藏在括号内 depth>=1（旧实现只判 depth==0 会放行）
		"WITH d AS (DELETE FROM users WHERE id = 1 RETURNING *) SELECT * FROM d":                                            "PG 数据修改 CTE DELETE（depth=1）",
		"WITH u AS (UPDATE t SET a=1 RETURNING *) SELECT * FROM u":                                                          "PG 数据修改 CTE UPDATE（depth=1）",
		"WITH i AS (INSERT INTO t VALUES (1) RETURNING *) SELECT * FROM i":                                                  "PG 数据修改 CTE INSERT（depth=1）",
		"WITH a AS (SELECT 1), d AS (DELETE FROM t RETURNING *) SELECT * FROM a, d":                                         "多 CTE 中后置 DELETE（depth=1）",
		"SELECT * FROM (WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d) s":                                           "子查询内数据修改 CTE DELETE（depth=2）",
		"SELECT * FROM (SELECT (WITH d AS (DELETE FROM t WHERE (id IN (SELECT id FROM u)) RETURNING *) SELECT * FROM d)) x": "嵌套子查询数据修改 CTE（depth=3）",
		"EXPLAIN ANALYZE WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d":                                             "EXPLAIN ANALYZE 包裹数据修改 CTE",
		"WITH d AS (UPDATE t SET a = (SELECT max(x) FROM u) WHERE id = 1 RETURNING *) SELECT * FROM d":                      "UPDATE 叠嵌套子查询",
		// 大小写/注释边界不豁免真语句
		"select * from users into outfile '/tmp/x'": "小写 INTO OUTFILE",
		"SELECT 1; DELETE FROM users":               "分号后写句（首词表不拦这里，示例语义完整性）",
	}
	for sql, why := range rejected {
		if r := sqlWriteScan(sql); r == "" {
			t.Errorf("sqlWriteScan(%q) 应拒绝（%s）", sql, why)
		}
	}
}

func TestSqlTokens(t *testing.T) {
	// 括号深度与 parenNext 判别钉点
	toks := sqlTokens("WITH x AS (SELECT INSERT('a',1,2,'b')) INSERT INTO t SELECT * FROM x")
	// 期望：WITH(0) X(0) AS(0) SELECT(1) INSERT(1,parenNext=true) A... INSERT(0,非paren)
	var insertTop, insertInner bool
	for _, tk := range toks {
		if tk.word == "INSERT" {
			if tk.depth == 0 && !tk.parenNext {
				insertTop = true
			}
			if tk.depth == 1 && tk.parenNext {
				insertInner = true
			}
		}
	}
	if !insertTop || !insertInner {
		t.Fatalf("INSERT 词元形态不符: %+v", toks)
	}
	// 深度计数：未闭合括号不越界
	if toks := sqlTokens("SELECT ((1)"); len(toks) == 0 {
		t.Fatal("不应为空")
	}
}
