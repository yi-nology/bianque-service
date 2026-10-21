package repo

// 会话产物域数据访问的行为判定（覆盖率补齐批次）：
//
// 钉的是**产物头/版本的一致性语义**：
//  1. UpsertArtifact 按 (session_id, kind, title) 认同一产物：同键复用既有头
//     （created=false），异键新建（created=true，latest_seq=0）；
//  2. AppendArtifactVersion 的 seq = 头 latest_seq+1，且头 latest_seq 同步推进
//     （版本号单调，不复用）；
//  3. ListArtifactsWithVersions：头按 id 升序、版本按 (artifact_id, seq 倒序)
//     ——最新版本在前；无产物 ⇒ (nil, nil, nil)（不是空切片错误）；
//  4. GetArtifact 无行 ⇒ (nil, nil)（无记录降级口径，不是 404）；
//  5. GetArtifactVersion：seq=0 取最新（seq 倒序），seq>0 取指定版本。

import (
	"testing"
	"time"

	"git.enjoye.top/enjoydream/bianque/internal/model"
)

// 判据 1：UpsertArtifact 的「同键复用 / 异键新建」判定。
func TestUpsertArtifactReusesSameKey(t *testing.T) {
	db, ctx := repoFixture(t)
	first := &model.Artifact{ArtifactID: "art-1", SessionID: "s1", Kind: "script", Title: "清理脚本"}
	got, created, err := UpsertArtifact(ctx, db, first)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("首次登记应判为新建")
	}
	if got.ID == 0 || got.LatestSeq != 0 {
		t.Fatalf("新建头应落库且 latest_seq=0: %+v", got)
	}

	// 同 (session, kind, title) ⇒ 复用既有头，不新建
	dup := &model.Artifact{ArtifactID: "art-2", SessionID: "s1", Kind: "script", Title: "清理脚本"}
	got2, created2, err := UpsertArtifact(ctx, db, dup)
	if err != nil {
		t.Fatal(err)
	}
	if created2 {
		t.Fatal("同键重复登记不得新建产物头")
	}
	if got2.ID != got.ID || got2.ArtifactID != "art-1" {
		t.Fatalf("应复用既有头: %+v", got2)
	}

	// 换 kind ⇒ 新头
	other := &model.Artifact{ArtifactID: "art-3", SessionID: "s1", Kind: "report", Title: "清理脚本"}
	got3, created3, err := UpsertArtifact(ctx, db, other)
	if err != nil {
		t.Fatal(err)
	}
	if !created3 || got3.ID == got.ID {
		t.Fatalf("换 kind 应新建头: %+v", got3)
	}
	// 换会话 ⇒ 新头
	otherSess := &model.Artifact{ArtifactID: "art-4", SessionID: "s2", Kind: "script", Title: "清理脚本"}
	if _, created4, err := UpsertArtifact(ctx, db, otherSess); err != nil || !created4 {
		t.Fatalf("换会话应新建头: created=%v err=%v", created4, err)
	}
}

// 判据 2：版本 seq 单调递增，头 latest_seq 同步推进。
func TestAppendArtifactVersionAdvancesSeq(t *testing.T) {
	db, ctx := repoFixture(t)
	head, _, err := UpsertArtifact(ctx, db, &model.Artifact{ArtifactID: "art-1", SessionID: "s1", Kind: "script", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		v := &model.ArtifactVersion{MimeType: "text/plain", Size: i, Content: "v", Reason: "export", CreatedAt: time.Now()}
		if err := AppendArtifactVersion(ctx, db, head.ID, v); err != nil {
			t.Fatalf("追加版本 %d 失败: %v", i, err)
		}
		if v.Seq != i {
			t.Fatalf("第 %d 版 seq 应为 %d: %d", i, i, v.Seq)
		}
		if v.ArtifactID != "art-1" {
			t.Fatalf("版本应回填 artifact_id: %q", v.ArtifactID)
		}
	}
	got, err := GetArtifact(ctx, db, "art-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.LatestSeq != 3 {
		t.Fatalf("头 latest_seq 应推进到 3: %d", got.LatestSeq)
	}
}

// 判据 3：聚合列表的排序契约；无产物 ⇒ (nil, nil, nil)。
func TestListArtifactsWithVersionsOrdering(t *testing.T) {
	db, ctx := repoFixture(t)
	// 空会话 ⇒ (nil, nil, nil)
	heads, versions, err := ListArtifactsWithVersions(ctx, db, "s-empty")
	if err != nil {
		t.Fatal(err)
	}
	if heads != nil || versions != nil {
		t.Fatalf("无产物应返 (nil, nil, nil): %v %v", heads, versions)
	}

	h1, _, err := UpsertArtifact(ctx, db, &model.Artifact{ArtifactID: "art-1", SessionID: "s1", Kind: "script", Title: "a"})
	if err != nil {
		t.Fatal(err)
	}
	h2, _, err := UpsertArtifact(ctx, db, &model.Artifact{ArtifactID: "art-2", SessionID: "s1", Kind: "report", Title: "b"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if err := AppendArtifactVersion(ctx, db, h1.ID, &model.ArtifactVersion{Seq: 0, MimeType: "t", Content: "x", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := AppendArtifactVersion(ctx, db, h2.ID, &model.ArtifactVersion{MimeType: "t", Content: "y", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	heads, versions, err = ListArtifactsWithVersions(ctx, db, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != 2 || heads[0].ArtifactID != "art-1" {
		t.Fatalf("产物头应按 id 升序: %+v", heads)
	}
	if len(versions) != 3 {
		t.Fatalf("应返 3 个版本: %d", len(versions))
	}
	// 版本按 (artifact_id 升序, seq 倒序)：art-1 的 v2 在 v1 之前
	if versions[0].ArtifactID != "art-1" || versions[0].Seq != 2 {
		t.Fatalf("版本排序应为最新在前: %+v", versions)
	}
	if versions[1].ArtifactID != "art-1" || versions[1].Seq != 1 {
		t.Fatalf("版本排序应 seq 倒序: %+v", versions)
	}
	if versions[2].ArtifactID != "art-2" {
		t.Fatalf("版本应按 artifact_id 升序分组: %+v", versions)
	}
}

// 判据 4：GetArtifact 无行 ⇒ (nil, nil)（无记录降级口径）。
func TestGetArtifactMissingReturnsNilNil(t *testing.T) {
	db, ctx := repoFixture(t)
	got, err := GetArtifact(ctx, db, "ghost")
	if err != nil {
		t.Fatalf("无产物应为降级而非报错: %v", err)
	}
	if got != nil {
		t.Fatalf("无产物应返 nil: %+v", got)
	}
}

// 判据 5：GetArtifactVersion 的 seq=0（最新）与 seq>0（指定版本）分支。
func TestGetArtifactVersionLatestAndPinned(t *testing.T) {
	db, ctx := repoFixture(t)
	head, _, err := UpsertArtifact(ctx, db, &model.Artifact{ArtifactID: "art-1", SessionID: "s1", Kind: "script", Title: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := AppendArtifactVersion(ctx, db, head.ID, &model.ArtifactVersion{MimeType: "t", Content: string(rune('a' + i - 1)), CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := GetArtifactVersion(ctx, db, "art-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if latest == nil || latest.Seq != 3 {
		t.Fatalf("seq=0 应取最新版本: %+v", latest)
	}
	pinned, err := GetArtifactVersion(ctx, db, "art-1", 2)
	if err != nil {
		t.Fatal(err)
	}
	if pinned == nil || pinned.Seq != 2 {
		t.Fatalf("seq=2 应取指定版本: %+v", pinned)
	}
	missing, err := GetArtifactVersion(ctx, db, "art-1", 99)
	if err != nil {
		t.Fatalf("不存在版本应为降级而非报错: %v", err)
	}
	if missing != nil {
		t.Fatalf("不存在版本应返 nil: %+v", missing)
	}
}
