package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yjwong/lark-cli/internal/inbound"
)

func TestTrimForFeishu(t *testing.T) {
	got := trimForFeishu("abcdef", 4)
	if !strings.Contains(got, "[已截断]") {
		t.Fatalf("expected truncation marker, got %q", got)
	}
}

func TestBuildPromptIncludesMessage(t *testing.T) {
	prompt := buildPrompt(inbound.LoggedEvent{
		ChatID:       "oc_123",
		SenderOpenID: "ou_123",
		MessageID:    "om_123",
		MessageText:  "请帮我查看仓库状态",
	}, sessionState{
		RecentTurns: []sessionTurn{{
			User:      "上次让我检查 gateway",
			Assistant: "已经检查过",
		}},
	}, promptContext{
		Memories: []memoryRecord{{
			Summary: "用户之前确认先做 Hermes-lite 记忆层。",
		}},
		ProjectContext: "AGENTS.md: 这是项目级说明。",
	}, 1200)

	if !strings.Contains(prompt, "请帮我查看仓库状态") {
		t.Fatalf("prompt did not include message text: %q", prompt)
	}
	if !strings.Contains(prompt, "oc_123") {
		t.Fatalf("prompt did not include chat id: %q", prompt)
	}
	if !strings.Contains(prompt, "上次让我检查 gateway") {
		t.Fatalf("prompt did not include session context: %q", prompt)
	}
	if !strings.Contains(prompt, "Hermes-lite 记忆层") {
		t.Fatalf("prompt did not include retrieved memory: %q", prompt)
	}
	if !strings.Contains(prompt, "项目级说明") {
		t.Fatalf("prompt did not include project context: %q", prompt)
	}
}

func TestSessionKeyUsesThreadRoot(t *testing.T) {
	got := sessionKey(inbound.LoggedEvent{
		ChatID:    "oc chat",
		RootID:    "om/root",
		MessageID: "om_123",
	})
	if got != "oc_chat__om_root" {
		t.Fatalf("unexpected session key: %q", got)
	}
}

func TestSaveSessionTrimsRecentTurns(t *testing.T) {
	dir := t.TempDir()
	runner := NewRunner(Config{
		Enabled:      true,
		SessionDir:   dir,
		HistoryTurns: 2,
	}, nil)

	entry := inbound.LoggedEvent{
		ChatID:      "oc_123",
		MessageID:   "om_123",
		MessageText: "第三轮",
	}
	state := sessionState{
		RecentTurns: []sessionTurn{
			{User: "第一轮", Assistant: "A"},
			{User: "第二轮", Assistant: "B"},
		},
	}
	if err := runner.saveSession(entry, state, "C"); err != nil {
		t.Fatalf("saveSession failed: %v", err)
	}

	loaded, err := runner.loadSession(entry)
	if err != nil {
		t.Fatalf("loadSession failed: %v", err)
	}
	if len(loaded.RecentTurns) != 2 {
		t.Fatalf("expected 2 recent turns, got %d", len(loaded.RecentTurns))
	}
	if loaded.RecentTurns[0].User != "第二轮" || loaded.RecentTurns[1].User != "第三轮" {
		t.Fatalf("unexpected recent turns: %+v", loaded.RecentTurns)
	}
	if want := filepath.Join(dir, "oc_123.json"); runner.sessionFile(entry) != want {
		t.Fatalf("unexpected session file path: %q", runner.sessionFile(entry))
	}
}

func TestRetrieveMemoriesPrefersSameSenderAndKeywordOverlap(t *testing.T) {
	dir := t.TempDir()
	runner := NewRunner(Config{
		Enabled:     true,
		SessionDir:  filepath.Join(dir, "sessions"),
		MemoryDir:   filepath.Join(dir, "memory"),
		MemoryLimit: 3,
	}, nil)

	records := []memoryRecord{
		{
			ChatID:       "oc_a",
			SenderOpenID: "ou_1",
			User:         "请继续做 Hermes agent 的记忆层",
			Assistant:    "已开始实现记忆检索",
			Summary:      "用户要求继续实现 Hermes agent 记忆层。",
			Keywords:     []string{"hermes", "记忆", "agent"},
			RecordedAt:   "2026-05-18T10:00:00Z",
		},
		{
			ChatID:       "oc_b",
			SenderOpenID: "ou_other",
			User:         "帮我看日历",
			Assistant:    "已查看",
			Summary:      "无关记忆。",
			Keywords:     []string{"日历"},
			RecordedAt:   "2026-05-18T09:00:00Z",
		},
	}
	for _, record := range records {
		if err := runner.appendMemory(record); err != nil {
			t.Fatalf("appendMemory failed: %v", err)
		}
	}

	got, err := runner.retrieveMemories(inbound.LoggedEvent{
		ChatID:       "oc_a",
		SenderOpenID: "ou_1",
		MessageText:  "继续把 Hermes 记忆做好",
	})
	if err != nil {
		t.Fatalf("retrieveMemories failed: %v", err)
	}
	if len(got) == 0 {
		t.Fatalf("expected at least one memory")
	}
	if got[0].SenderOpenID != "ou_1" || !strings.Contains(got[0].Summary, "Hermes") {
		t.Fatalf("unexpected top memory: %+v", got[0])
	}
}

func TestLoadProjectContextReadsKnownFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("仓库规则"), 0600); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".lark-agent-context.md"), []byte("项目背景"), 0600); err != nil {
		t.Fatalf("write context file: %v", err)
	}

	runner := NewRunner(Config{
		Enabled:   true,
		Workspace: dir,
	}, nil)
	got := runner.loadProjectContext()
	if !strings.Contains(got, "仓库规则") {
		t.Fatalf("expected AGENTS.md content, got %q", got)
	}
	if !strings.Contains(got, "项目背景") {
		t.Fatalf("expected custom context content, got %q", got)
	}
}
