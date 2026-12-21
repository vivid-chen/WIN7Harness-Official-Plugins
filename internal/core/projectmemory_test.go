package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUserMemoryCRUDAndIsolation(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	work := t.TempDir()

	if got := LoadUserMemory(); len(got) != 0 {
		t.Fatalf("user memory should start empty: %+v", got)
	}
	if _, err := AppendMemory(work, "build", "项目构建用 build.bat"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendUserMemory("pref", "回答先给结论"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendMemoryScoped(MemoryScopeUser, "", "env", "常用编辑器是 VS Code"); err != nil {
		t.Fatal(err)
	}

	project := LoadMemory(work)
	if len(project) != 1 || project[0].Scope != MemoryScopeProject || project[0].Text != "项目构建用 build.bat" || project[0].ID == "" {
		t.Fatalf("project memory = %+v", project)
	}
	user := LoadUserMemory()
	if len(user) != 2 {
		t.Fatalf("user memory = %+v", user)
	}
	if user[0].Text != "常用编辑器是 VS Code" || user[0].Scope != MemoryScopeUser || user[1].Text != "回答先给结论" || user[0].ID == "" || user[1].ID == "" {
		t.Fatalf("user memory order/metadata wrong: %+v", user)
	}
	if _, err := os.Stat(UserMemoryFile()); err != nil {
		t.Fatalf("user memory file missing: %v", err)
	}

	allHits, err := SearchMemories(MemoryScopeAll, work, []string{"结论"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(allHits) != 1 || allHits[0].Scope != MemoryScopeUser || allHits[0].Text != "回答先给结论" {
		t.Fatalf("search all = %+v", allHits)
	}
	projHits, err := SearchMemories(MemoryScopeProject, work, []string{"build"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(projHits) != 1 || projHits[0].Scope != MemoryScopeProject {
		t.Fatalf("search project = %+v", projHits)
	}
	listed, err := LoadMemories(MemoryScopeAll, work)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 3 {
		t.Fatalf("LoadMemories(all) len = %d: %+v", len(listed), listed)
	}

	oldID := user[0].ID
	if err := UpdateMemory(MemoryScopeUser, "", oldID, "editor", "常用编辑器是 GoLand"); err != nil {
		t.Fatal(err)
	}
	user = LoadUserMemory()
	if len(user) != 2 || user[0].Text != "常用编辑器是 GoLand" || user[0].Tag != "editor" {
		t.Fatalf("updated user memory = %+v", user)
	}
	if user[0].ID == oldID {
		t.Fatalf("entry id should change after edit: %q", user[0].ID)
	}
	if err := UpdateMemory(MemoryScopeUser, "", oldID, "editor", "过期更新"); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("stale update err = %v, want ErrMemoryNotFound", err)
	}

	newID := user[0].ID
	if err := DeleteMemory(MemoryScopeUser, "", newID); err != nil {
		t.Fatal(err)
	}
	if got := LoadUserMemory(); len(got) != 1 || got[0].Text != "回答先给结论" {
		t.Fatalf("after delete user memory = %+v", got)
	}
	if err := DeleteMemory(MemoryScopeUser, "", newID); !errors.Is(err, ErrMemoryNotFound) {
		t.Fatalf("repeat delete err = %v", err)
	}

	if err := ClearMemories(MemoryScopeUser, ""); err != nil {
		t.Fatal(err)
	}
	if got := LoadUserMemory(); len(got) != 0 {
		t.Fatalf("after clear user memory = %+v", got)
	}
	if _, err := os.Stat(UserMemoryFile()); !os.IsNotExist(err) {
		t.Fatalf("cleared user memory file should be removed, stat err = %v", err)
	}
	if got := LoadMemory(work); len(got) != 1 {
		t.Fatalf("clearing user memory must not touch project memory: %+v", got)
	}
	if err := ClearMemories(MemoryScopeProject, work); err != nil {
		t.Fatal(err)
	}
	if got := LoadMemory(work); len(got) != 0 {
		t.Fatalf("after clear project memory = %+v", got)
	}
}

func TestMemoryRejectsSecrets(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())

	secrets := []string{
		"api_key=sk-1234567890abcdef1234",
		"password: hunter2secret",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz123456",
		"密钥：abcdef123456",
		"-----BEGIN OPENSSH PRIVATE KEY-----",
		"token ghp_abcdefghijklmnopqrstuvwxyz123456",
	}
	for _, s := range secrets {
		if _, err := AppendUserMemory("note", s); err == nil {
			t.Fatalf("secret should be rejected: %q", s)
		}
	}
	if got := LoadUserMemory(); len(got) != 0 {
		t.Fatalf("rejected secrets should not persist: %+v", got)
	}

	safe := []string{
		"构建用 GOOS=windows GOARCH=386 ./build.sh，产物在 output/",
		"密码策略要求至少 8 位",
		"密钥轮换周期是 90 天",
		"password rotation is quarterly",
	}
	for _, s := range safe {
		if _, err := AppendMemoryScoped(MemoryScopeUser, "", "note", s); err != nil {
			t.Fatalf("safe note rejected %q: %v", s, err)
		}
	}
	entries := LoadUserMemory()
	if len(entries) != len(safe) {
		t.Fatalf("safe entries = %+v", entries)
	}
	if err := UpdateMemory(MemoryScopeUser, "", entries[0].ID, "note", "password=supersecure123"); err == nil {
		t.Fatal("secret text should be rejected on update")
	}
	if got := LoadUserMemory(); got[0].Text != safe[len(safe)-1] {
		t.Fatalf("failed update should not change entry: %+v", got[0])
	}
}

func TestMemoryEntryCapTrimsOldest(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	old := memoryEntryLimit
	memoryEntryLimit = 3
	defer func() { memoryEntryLimit = old }()

	for i := 0; i < 4; i++ {
		if _, err := AppendUserMemory("note", "记忆条目 "+string(rune('0'+i))); err != nil {
			t.Fatal(err)
		}
	}
	got := LoadUserMemory()
	if len(got) != 3 {
		t.Fatalf("cap not enforced: %+v", got)
	}
	if got[0].Text != "记忆条目 3" || got[1].Text != "记忆条目 2" || got[2].Text != "记忆条目 1" {
		t.Fatalf("oldest should be trimmed: %+v", got)
	}
}

func TestMemoryFilePreservesNonEntryLines(t *testing.T) {
	work := t.TempDir()
	path := MemoryFile(work)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := "# 项目笔记\n- 2026-01-01 [a] first\n\n- 2026-01-02 [b] second\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	entries := LoadMemory(work)
	if len(entries) != 2 || entries[0].Text != "second" || entries[1].Text != "first" {
		t.Fatalf("parsed entries = %+v", entries)
	}
	if err := UpdateMemory(MemoryScopeProject, work, entries[0].ID, "b", "second updated"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteMemory(MemoryScopeProject, work, entries[1].ID); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "# 项目笔记") || strings.Contains(text, "first") || !strings.Contains(text, "second updated") {
		t.Fatalf("rewrite should preserve header and apply edit/delete: %q", text)
	}
	if got := LoadMemory(work); len(got) != 1 || got[0].Text != "second updated" {
		t.Fatalf("memory after edit/delete = %+v", got)
	}
}

func TestRecallMemoriesRanksByRelevance(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	work := t.TempDir()
	if _, err := AppendUserMemory("pref", "回答先给结论，部署脚本要用 rsync 上传"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendUserMemory("note", "常用编辑器是 VS Code"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendMemory(work, "build", "构建用 GOOS=windows GOARCH=386 ./build.sh"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendMemory(work, "deploy", "部署流程：先跑 go test，再用 deploy.sh 发布"); err != nil {
		t.Fatal(err)
	}
	hits := RecallMemories(work, "部署脚本怎么发布", 4, 500)
	if len(hits) < 2 {
		t.Fatalf("recall hits = %+v", hits)
	}
	if hits[0].Text != "回答先给结论，部署脚本要用 rsync 上传" || hits[0].Scope != MemoryScopeUser {
		t.Fatalf("top recall hit = %+v", hits[0])
	}
	if one := RecallMemories(work, "部署", 1, 500); len(one) != 1 {
		t.Fatalf("limit=1 hits = %+v", one)
	}
	if none := RecallMemories(work, "zzzz-no-match-xyz", 4, 500); len(none) != 0 {
		t.Fatalf("unrelated query hits = %+v", none)
	}
	if got := RecallMemories(work, "   ", 4, 500); len(got) != 0 {
		t.Fatalf("empty query hits = %+v", got)
	}
	if got := RecallMemories(work, "构建 GOARCH", 4, 1); len(got) > 1 {
		t.Fatalf("maxChars should limit hits: %+v", got)
	}
}

func TestMemorySimilarity(t *testing.T) {
	if got := MemorySimilarity("回答先给结论", "回答先给结论"); got != 1 {
		t.Fatalf("identical similarity = %v", got)
	}
	if got := MemorySimilarity("包管理用 pnpm", "包管理用 pnpm，不要用 npm"); got < 0.89 {
		t.Fatalf("superset similarity = %v", got)
	}
	if got := MemorySimilarity("构建用 go build", "编辑器是 VS Code"); got >= 0.3 {
		t.Fatalf("unrelated similarity = %v", got)
	}
}

func TestApplyMemoryCandidatesDedupeAndReplace(t *testing.T) {
	t.Setenv("WIN7HARNESS_HOME", t.TempDir())
	work := t.TempDir()
	if _, err := AppendUserMemory("pref", "回答先给结论"); err != nil {
		t.Fatal(err)
	}
	if _, err := AppendMemory(work, "build", "构建命令：go build ./..."); err != nil {
		t.Fatal(err)
	}

	added, updated, skipped := ApplyMemoryCandidates(work, []MemoryCandidate{
		{Scope: "user", Tag: "pref", Text: "回答先给结论"},
		{Scope: "user", Tag: "pref", Text: "常用语言是 Go"},
		{Scope: "user", Tag: "pref", Text: "回答先给结论。"},
		{Scope: "user", Tag: "pref", Text: "回答先给结论，并尽量使用中文"},
		{Scope: "user", Tag: "pref", Text: "api_key=sk-1234567890abcdef1234"},
		{Scope: "user", Text: strings.Repeat("长", 401)},
		{Scope: "all", Text: "非法作用域"},
	})
	if added != 1 || updated != 1 || skipped != 5 {
		t.Fatalf("apply counts = added:%d updated:%d skipped:%d", added, updated, skipped)
	}
	user := LoadUserMemory()
	if len(user) != 2 {
		t.Fatalf("user memory = %+v", user)
	}
	seenSuperset := false
	for _, e := range user {
		if strings.Contains(e.Text, "api_key") || strings.Contains(e.Text, "长发") {
			t.Fatalf("bad candidate persisted: %+v", e)
		}
		if e.Text == "回答先给结论，并尽量使用中文" {
			seenSuperset = true
		}
	}
	if !seenSuperset {
		t.Fatalf("superset merge missing: %+v", user)
	}

	// 同作用域按 replace_id 更新。
	project := LoadMemory(work)
	if len(project) != 1 {
		t.Fatalf("project memory = %+v", project)
	}
	pid := project[0].ID
	added, updated, skipped = ApplyMemoryCandidates(work, []MemoryCandidate{{
		Scope: "project", Tag: "build", Text: "构建命令：go build -trimpath ./...", ReplaceID: pid,
	}})
	if added != 0 || updated != 1 || skipped != 0 {
		t.Fatalf("same-scope replace counts = %d/%d/%d", added, updated, skipped)
	}
	project = LoadMemory(work)
	if len(project) != 1 || project[0].Text != "构建命令：go build -trimpath ./..." {
		t.Fatalf("replaced project memory = %+v", project)
	}

	// 跨作用域迁移：把项目条目改为用户级。
	pid = project[0].ID
	added, updated, skipped = ApplyMemoryCandidates(work, []MemoryCandidate{{
		Scope: "user", Tag: "build", Text: "跨项目构建约定：go build -trimpath ./...", ReplaceID: pid,
	}})
	if added != 0 || updated != 1 || skipped != 0 {
		t.Fatalf("cross-scope replace counts = %d/%d/%d", added, updated, skipped)
	}
	if len(LoadMemory(work)) != 0 {
		t.Fatalf("old project entry should be removed: %+v", LoadMemory(work))
	}
	found := false
	for _, e := range LoadUserMemory() {
		if e.Text == "跨项目构建约定：go build -trimpath ./..." {
			found = true
		}
	}
	if !found {
		t.Fatalf("migrated user memory missing: %+v", LoadUserMemory())
	}
}
