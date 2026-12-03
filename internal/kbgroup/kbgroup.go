// Package kbgroup 知识组键提取与规范化（单源）。案例归档标题行 =「# 案例 <caseID>：<用户输入>」，
// 同输入多案例共享一个知识组（生产实测 4441 份归档仅 259 组、>94% 索引行是重复内容副本，
// 见 docs/RAG_ASSESSMENT_20261008.md）——飞轮饱和去重（写入侧）与 bq-kbclean --dedupe
// （存量压缩）共用同一键语义：两处判定漂移会让写入侧放行/清理侧漏删，键逻辑不得各持副本。
//
// ⭐ 实现单源 = github.com/yi-nology/gopkg/kbgroup（gopkg#10，批次五百七十一收编）：
// 上游实现就是本包原样下沉（KeyFromTitle/TeamSlugOf/KeyFromDoc/InputFromDoc/
// InputFromTitleLine 五个导出面逐一对应）。本包只做再导出（门面零逻辑）——调用方与
// 各处注释里的「键语义单源 internal/kbgroup」继续成立，将来要换实现只动本文件。
package kbgroup

import (
	gk "github.com/yi-nology/gopkg/kbgroup"
)

// KeyFromTitle 归一化用户输入为组键：去全部空白 + 小写（「OOM 排查」≡「oom排查」）。
func KeyFromTitle(title string) string { return gk.KeyFromTitle(title) }

// TeamSlugOf 团队档路径判定：teams/<slug>/… 前缀 → slug，其余返回空。
func TeamSlugOf(rel string) string { return gk.TeamSlugOf(rel) }

// KeyFromDoc 从案例文件标题行提取组键（非案例格式/不可读返回 ""）。
func KeyFromDoc(path string) string { return gk.KeyFromDoc(path) }

// InputFromDoc 从案例文件标题行提取用户输入段（人读形态，未归一化）。
func InputFromDoc(path string) string { return gk.InputFromDoc(path) }

// InputFromTitleLine 从标题行文本提取用户输入段（纯函数，无 IO）。
func InputFromTitleLine(titleLine string) string { return gk.InputFromTitleLine(titleLine) }
