package repo

// 工单取单源与链路的持久化行为判定（覆盖率补齐批次）：
//
// 钉的是**去重锚点与在途口径**：
//  1. GetTicketSource 无行 ⇒ 域内哨兵 ErrTicketSourceNotFound；
//  2. EnabledTicketSources 只取启用中的源；ListTicketSources 按 id 倒序；
//  3. DeleteTicketSource 返回是否命中；TouchTicketSourcePoll 刷最近轮询时刻；
//  4. TicketLinkExists 是**去重锚点**（同 source + 同 issue_key 不得重复建链）；
//  5. RunningTicketLinks 只取该源下 status=running 的在途链路（上限 50）；
//  6. SetTicketLinkStatus 推进 status/error 两列。

import (
	"errors"
	"testing"
	"time"

	"gorm.io/gorm"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

func seedTicketSource(t *testing.T, db *gorm.DB, slug string, enabled bool) *model.TicketSource {
	t.Helper()
	s := &model.TicketSource{
		Slug: slug, CredentialRef: "cred-" + slug, JQL: "created > -1d",
		Entry: "query", Enabled: enabled, PollIntervalSec: 300,
	}
	if err := CreateTicketSource(t.Context(), db, s); err != nil {
		t.Fatalf("建取单源失败: %v", err)
	}
	return s
}

// 判据 1：域内哨兵 + 启用集口径 + 删除命中语义。
func TestTicketSourceDomainBasics(t *testing.T) {
	db, ctx := repoFixture(t)
	if _, err := GetTicketSource(ctx, db, "ghost"); !errors.Is(err, ErrTicketSourceNotFound) {
		t.Fatalf("无取单源应返 ErrTicketSourceNotFound: %v", err)
	}
	seedTicketSource(t, db, "jira", true)
	seedTicketSource(t, db, "zentao", false)

	got, err := GetTicketSource(ctx, db, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if got.CredentialRef != "cred-jira" {
		t.Fatalf("取单源应如实返回: %+v", got)
	}
	enabled, err := EnabledTicketSources(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 1 || enabled[0].Slug != "jira" {
		t.Fatalf("启用集应只含启用源: %+v", enabled)
	}
	all, err := ListTicketSources(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].Slug != "zentao" {
		t.Fatalf("全量应按 id 倒序: %+v", all)
	}
	ok, err := DeleteTicketSource(ctx, db, "jira")
	if err != nil || !ok {
		t.Fatalf("删取单源应命中: ok=%v err=%v", ok, err)
	}
	if ok, err := DeleteTicketSource(ctx, db, "jira"); err != nil || ok {
		t.Fatalf("重复删应返回 false: ok=%v err=%v", ok, err)
	}
}

// 判据 2：轮询时刻刷新（列级写）。
func TestTouchTicketSourcePoll(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTicketSource(t, db, "jira", true)
	at := time.Now().Truncate(time.Second)
	if err := TouchTicketSourcePoll(ctx, db, "jira", at); err != nil {
		t.Fatal(err)
	}
	got, err := GetTicketSource(ctx, db, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if got.LastPollAt == nil || !got.LastPollAt.Equal(at) {
		t.Fatalf("轮询时刻应落库: %v", got.LastPollAt)
	}
}

// 判据 3：链路去重锚点 + 在途口径 + 状态推进。
func TestTicketLinkDedupeAndInFlight(t *testing.T) {
	db, ctx := repoFixture(t)
	seedTicketSource(t, db, "jira", true)

	exists, err := TicketLinkExists(ctx, db, "jira", "ISSUE-1")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("尚未建链时不得判重")
	}
	if err := CreateTicketLink(ctx, db, &model.TicketLink{
		SourceSlug: "jira", IssueKey: "ISSUE-1", SessionID: "s1", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	exists, err = TicketLinkExists(ctx, db, "jira", "ISSUE-1")
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("同源同 issue 应判重（防重复建链）")
	}
	exists, err = TicketLinkExists(ctx, db, "jira", "ISSUE-2")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("换 issue 不得判重")
	}
	exists, err = TicketLinkExists(ctx, db, "other", "ISSUE-1")
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("换源不得判重")
	}

	// 在途只取 running
	if err := CreateTicketLink(ctx, db, &model.TicketLink{
		SourceSlug: "jira", IssueKey: "ISSUE-2", SessionID: "s2", Status: "commented",
	}); err != nil {
		t.Fatal(err)
	}
	running, err := RunningTicketLinks(ctx, db, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 1 || running[0].IssueKey != "ISSUE-1" {
		t.Fatalf("在途应只含 running: %+v", running)
	}

	// 状态推进
	if err := SetTicketLinkStatus(ctx, db, running[0].ID, "failed", "回写失败"); err != nil {
		t.Fatal(err)
	}
	var link model.TicketLink
	if err := db.Where("id = ?", running[0].ID).First(&link).Error; err != nil {
		t.Fatal(err)
	}
	if link.Status != "failed" || link.Error != "回写失败" {
		t.Fatalf("状态与原因应落库: %+v", link)
	}
	running, err = RunningTicketLinks(ctx, db, "jira")
	if err != nil {
		t.Fatal(err)
	}
	if len(running) != 0 {
		t.Fatalf("推进后不得仍在途清单: %+v", running)
	}
}
