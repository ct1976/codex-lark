package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yjwong/lark-cli/internal/api"
	"github.com/yjwong/lark-cli/internal/inbound"
)

type Config struct {
	Enabled        bool
	CodexBinary    string
	Workspace      string
	Model          string
	AckText        string
	ResultMaxChars int
	Timeout        time.Duration
	SessionDir     string
	HistoryTurns   int
	MemoryDir      string
	MemoryLimit    int
	Orchestrate    bool
	MaxSteps       int
}

type Runner struct {
	cfg          Config
	client       *api.Client
	logger       *log.Logger
	mu           sync.Mutex
	execPromptFn func(context.Context, string) (string, error)
}

func NewRunner(cfg Config, logger *log.Logger) *Runner {
	if logger == nil {
		logger = log.New(os.Stderr, "lark-agent: ", log.LstdFlags)
	}
	if cfg.CodexBinary == "" {
		cfg.CodexBinary = "codex"
	}
	if cfg.AckText == "" {
		cfg.AckText = "收到，开始处理。"
	}
	if cfg.ResultMaxChars <= 0 {
		cfg.ResultMaxChars = 1800
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Minute
	}
	if strings.TrimSpace(cfg.SessionDir) == "" {
		cfg.SessionDir = ".lark/agent-sessions"
	}
	if cfg.HistoryTurns <= 0 {
		cfg.HistoryTurns = 6
	}
	if strings.TrimSpace(cfg.MemoryDir) == "" {
		cfg.MemoryDir = filepath.Join(filepath.Dir(cfg.SessionDir), "agent-memory")
	}
	if cfg.MemoryLimit <= 0 {
		cfg.MemoryLimit = 5
	}
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 3
	}

	return &Runner{
		cfg:    cfg,
		client: api.NewClient(),
		logger: logger,
	}
}

func (r *Runner) Enabled() bool {
	return r != nil && r.cfg.Enabled
}

func (r *Runner) Dispatch(entry inbound.LoggedEvent) {
	if !r.Enabled() {
		return
	}
	if !inbound.ShouldAutoReply(entry) {
		return
	}
	if strings.TrimSpace(entry.MessageText) == "" {
		return
	}

	go r.run(entry)
}

func (r *Runner) DispatchScheduled(entry inbound.LoggedEvent) {
	if !r.Enabled() {
		return
	}
	go r.runWithAck(entry, "定时任务到时，开始处理。")
}

func (r *Runner) run(entry inbound.LoggedEvent) {
	r.runWithAck(entry, r.cfg.AckText)
}

func (r *Runner) runWithAck(entry inbound.LoggedEvent, ackText string) {
	if err := r.reply(entry, ackText); err != nil {
		r.logger.Printf("failed to send ack for message_id=%s: %v", entry.MessageID, err)
	}

	result, err := r.execute(entry)
	if err != nil {
		r.logger.Printf("codex task failed for message_id=%s: %v", entry.MessageID, err)
		result = "处理失败：" + trimForFeishu(err.Error(), r.cfg.ResultMaxChars)
	}

	if err := r.reply(entry, result); err != nil {
		r.logger.Printf("failed to send final reply for message_id=%s: %v", entry.MessageID, err)
	}
}

func (r *Runner) execute(entry inbound.LoggedEvent) (string, error) {
	state, err := r.loadSession(entry)
	if err != nil {
		return "", err
	}
	memories, err := r.retrieveMemories(entry)
	if err != nil {
		r.logger.Printf("failed to retrieve memories for message_id=%s: %v", entry.MessageID, err)
	}
	prompt := buildPrompt(entry, state, promptContext{
		Memories:       memories,
		ProjectContext: r.loadProjectContext(),
	}, r.cfg.ResultMaxChars)

	ctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout)
	defer cancel()

	var result string
	if r.cfg.Orchestrate && shouldOrchestrate(entry.MessageText) {
		result, err = r.executeOrchestrated(ctx, entry, state, promptContext{
			Memories:       memories,
			ProjectContext: r.loadProjectContext(),
		})
	}
	if err != nil {
		return "", err
	}
	if result == "" {
		result, err = r.executePrompt(ctx, prompt)
		if err != nil {
			return "", err
		}
	}

	if err := r.saveSession(entry, state, result); err != nil {
		r.logger.Printf("failed to persist session for message_id=%s: %v", entry.MessageID, err)
	}

	return trimForFeishu(result, r.cfg.ResultMaxChars), nil
}

func (r *Runner) executePrompt(ctx context.Context, prompt string) (string, error) {
	if r.execPromptFn != nil {
		return r.execPromptFn(ctx, prompt)
	}

	tempDir, err := os.MkdirTemp("", "lark-codex-agent-*")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tempDir)

	outputFile := filepath.Join(tempDir, "last-message.txt")
	bin, args := r.buildCommand(outputFile, prompt)

	r.logger.Printf("executing: %s %v", bin, args)

	cmd := exec.CommandContext(ctx, bin, args...)
	output, err := cmd.CombinedOutput()

	if len(output) > 0 {
		preview := string(output)
		if len(preview) > 300 {
			preview = preview[:300] + "..."
		}
		r.logger.Printf("codex output: %s", preview)
	}

	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("任务超时，超过 %s", r.cfg.Timeout)
	}
	if err != nil {
		r.logger.Printf("codex exec error: %T - %v", err, err)
		msg := strings.TrimSpace(string(output))
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", trimForFeishu(msg, r.cfg.ResultMaxChars))
	}

	data, err := os.ReadFile(outputFile)
	if err != nil {
		return "", fmt.Errorf("读取 Codex 输出失败: %w", err)
	}

	result := strings.TrimSpace(string(data))
	if result == "" {
		return "", fmt.Errorf("Codex 没有返回结果")
	}
	return result, nil
}

// buildCommand returns the binary and arguments for executing codex.
// On Windows, bypass .cmd wrappers by running node.exe directly to avoid
// cmd.exe code-page and argument-escaping issues with multi-line Chinese prompts.
func (r *Runner) buildCommand(outputFile, prompt string) (string, []string) {
	codexArgs := []string{
		"-a", "never",
		"-s", "workspace-write",
		"exec",
		"-C", r.cfg.Workspace,
		"--skip-git-repo-check",
		"--output-last-message", outputFile,
		prompt,
	}
	if strings.TrimSpace(r.cfg.Model) != "" {
		codexArgs = append([]string{"-m", strings.TrimSpace(r.cfg.Model)}, codexArgs...)
	}

	// Try to resolve codex.js for direct Node.js invocation (avoids cmd.exe issues).
	if script, err := resolveCodexScript(r.cfg.CodexBinary); err == nil {
		nodeExe := resolveNodeExe()
		args := append([]string{script}, codexArgs...)
		return nodeExe, args
	}

	return r.cfg.CodexBinary, codexArgs
}

// resolveCodexScript finds the codex.js entry point adjacent to a codex binary.
func resolveCodexScript(binary string) (string, error) {
	dir := filepath.Dir(binary)
	candidate := filepath.Join(dir, "node_modules", "@openai", "codex", "bin", "codex.js")
	if _, err := os.Stat(candidate); err == nil {
		return candidate, nil
	}
	return "", fmt.Errorf("codex.js not found")
}

// resolveNodeExe finds the real Node.js executable, avoiding Windows Store
// app aliases (e.g. OpenAI.Codex) that are sandboxed and inaccessible.
func resolveNodeExe() string {
	pathEnv := os.Getenv("PATH")
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.Contains(strings.ToLower(dir), "windowsapps") {
			continue
		}
		candidate := filepath.Join(dir, "node.exe")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	// Fallback: common install locations.
	for _, base := range []string{
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramW6432"),
		"D:\\Program Files",
	} {
		candidate := filepath.Join(base, "nodejs", "node.exe")
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return "node"
}

func (r *Runner) reply(entry inbound.LoggedEvent, text string) error {
	content, err := buildTextContent(trimForFeishu(text, r.cfg.ResultMaxChars))
	if err != nil {
		return err
	}
	_, err = r.client.ReplyMessage(entry.MessageID, "text", content, entry.RootID, true)
	return err
}

type sessionState struct {
	SessionKey  string        `json:"session_key"`
	ChatID      string        `json:"chat_id,omitempty"`
	RootID      string        `json:"root_id,omitempty"`
	UpdatedAt   string        `json:"updated_at,omitempty"`
	RecentTurns []sessionTurn `json:"recent_turns,omitempty"`
}

type sessionTurn struct {
	At        string `json:"at,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	User      string `json:"user,omitempty"`
	Assistant string `json:"assistant,omitempty"`
}

type promptContext struct {
	Memories       []memoryRecord
	ProjectContext string
}

type memoryRecord struct {
	ChatID       string   `json:"chat_id,omitempty"`
	SenderOpenID string   `json:"sender_open_id,omitempty"`
	MessageID    string   `json:"message_id,omitempty"`
	User         string   `json:"user,omitempty"`
	Assistant    string   `json:"assistant,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	Keywords     []string `json:"keywords,omitempty"`
	RecordedAt   string   `json:"recorded_at,omitempty"`
}

func buildPrompt(entry inbound.LoggedEvent, state sessionState, ctx promptContext, resultMaxChars int) string {
	sessionContext := renderSessionContext(state)
	memoryContext := renderMemoryContext(ctx.Memories)
	projectContext := renderProjectContext(ctx.ProjectContext)
	return strings.TrimSpace(fmt.Sprintf(`
你是一个本地 Codex 执行代理，这次任务来自飞书聊天消息。

要求：
- 直接处理用户请求，尽量少讲方案、多做事。
- 默认使用中文回复，输出要适合直接发回飞书。
- 如果任务能执行，就执行后汇报结果。
- 如果缺少关键信息或存在明显风险，只说最关键的阻塞点。
- 最终回复尽量控制在 %d 个字符以内。

上下文：
- chat_id: %s
- sender_open_id: %s
- message_id: %s

当前会话上下文：
%s

长期记忆检索：
%s

项目/仓库上下文：
%s

用户消息：
%s
`, resultMaxChars, entry.ChatID, entry.SenderOpenID, entry.MessageID, sessionContext, memoryContext, projectContext, entry.MessageText))
}

func renderSessionContext(state sessionState) string {
	if len(state.RecentTurns) == 0 {
		return "这是这个 chat/thread 的第一轮任务，没有可复用的历史上下文。"
	}

	lines := make([]string, 0, len(state.RecentTurns)*3+1)
	lines = append(lines, "以下是同一 chat/thread 最近几轮已确认的上下文，请延续它而不是把每条消息当成全新任务：")
	for i, turn := range state.RecentTurns {
		lines = append(lines, fmt.Sprintf("%d. 用户：%s", i+1, strings.TrimSpace(turn.User)))
		if strings.TrimSpace(turn.Assistant) != "" {
			lines = append(lines, fmt.Sprintf("   助手：%s", strings.TrimSpace(turn.Assistant)))
		}
	}
	return strings.Join(lines, "\n")
}

func renderMemoryContext(memories []memoryRecord) string {
	if len(memories) == 0 {
		return "暂无可复用的长期记忆。"
	}

	lines := make([]string, 0, len(memories))
	for i, memory := range memories {
		text := strings.TrimSpace(memory.Summary)
		if text == "" {
			text = strings.TrimSpace(strings.Join([]string{memory.User, memory.Assistant}, " / "))
		}
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, text))
	}
	return strings.Join(lines, "\n")
}

func renderProjectContext(projectContext string) string {
	projectContext = strings.TrimSpace(projectContext)
	if projectContext == "" {
		return "暂无额外项目上下文文件。"
	}
	return projectContext
}

func (r *Runner) loadSession(entry inbound.LoggedEvent) (sessionState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := sessionState{
		SessionKey: sessionKey(entry),
		ChatID:     entry.ChatID,
		RootID:     entry.RootID,
	}

	path := r.sessionFile(entry)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return state, nil
		}
		return sessionState{}, fmt.Errorf("读取会话状态失败: %w", err)
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return sessionState{}, fmt.Errorf("解析会话状态失败: %w", err)
	}
	if state.SessionKey == "" {
		state.SessionKey = sessionKey(entry)
	}
	return state, nil
}

func (r *Runner) saveSession(entry inbound.LoggedEvent, state sessionState, result string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := os.MkdirAll(r.cfg.SessionDir, 0700); err != nil {
		return fmt.Errorf("创建会话目录失败: %w", err)
	}

	state.SessionKey = sessionKey(entry)
	state.ChatID = entry.ChatID
	state.RootID = entry.RootID
	state.UpdatedAt = time.Now().Format(time.RFC3339Nano)
	state.RecentTurns = append(state.RecentTurns, sessionTurn{
		At:        state.UpdatedAt,
		MessageID: entry.MessageID,
		User:      trimForFeishu(entry.MessageText, 1200),
		Assistant: trimForFeishu(result, 1200),
	})
	maxTurns := r.cfg.HistoryTurns
	if maxTurns < 1 {
		maxTurns = 1
	}
	if len(state.RecentTurns) > maxTurns {
		state.RecentTurns = append([]sessionTurn(nil), state.RecentTurns[len(state.RecentTurns)-maxTurns:]...)
	}

	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("编码会话状态失败: %w", err)
	}
	if err := os.WriteFile(r.sessionFile(entry), payload, 0600); err != nil {
		return fmt.Errorf("写入会话状态失败: %w", err)
	}
	if err := r.appendMemory(memoryRecord{
		ChatID:       entry.ChatID,
		SenderOpenID: entry.SenderOpenID,
		MessageID:    entry.MessageID,
		User:         trimForFeishu(entry.MessageText, 1200),
		Assistant:    trimForFeishu(result, 1200),
		Summary:      buildMemorySummary(entry.MessageText, result),
		Keywords:     extractKeywords(entry.MessageText + "\n" + result),
		RecordedAt:   state.UpdatedAt,
	}); err != nil {
		return fmt.Errorf("写入长期记忆失败: %w", err)
	}
	return nil
}

func (r *Runner) sessionFile(entry inbound.LoggedEvent) string {
	return filepath.Join(r.cfg.SessionDir, sessionKey(entry)+".json")
}

func sessionKey(entry inbound.LoggedEvent) string {
	base := strings.TrimSpace(entry.ChatID)
	if root := strings.TrimSpace(entry.RootID); root != "" {
		base += "__" + root
	}
	if base == "" {
		base = strings.TrimSpace(entry.MessageID)
	}
	if base == "" {
		base = "default"
	}
	return sanitizeSessionKey(base)
}

var sessionKeySanitizer = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func sanitizeSessionKey(v string) string {
	cleaned := sessionKeySanitizer.ReplaceAllString(v, "_")
	cleaned = strings.Trim(cleaned, "._-")
	if cleaned == "" {
		return "default"
	}
	return cleaned
}

func trimForFeishu(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || len([]rune(s)) <= max {
		return s
	}
	runes := []rune(s)
	return strings.TrimSpace(string(runes[:max])) + "\n\n[已截断]"
}

func buildTextContent(text string) (string, error) {
	payload := map[string]string{"text": text}
	content, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

func (r *Runner) appendMemory(record memoryRecord) error {
	if strings.TrimSpace(r.cfg.MemoryDir) == "" {
		return nil
	}
	if err := os.MkdirAll(r.cfg.MemoryDir, 0700); err != nil {
		return fmt.Errorf("创建记忆目录失败: %w", err)
	}
	path := filepath.Join(r.cfg.MemoryDir, "memory.jsonl")
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("编码长期记忆失败: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return fmt.Errorf("打开长期记忆文件失败: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("追加长期记忆失败: %w", err)
	}
	return nil
}

func (r *Runner) retrieveMemories(entry inbound.LoggedEvent) ([]memoryRecord, error) {
	if strings.TrimSpace(r.cfg.MemoryDir) == "" {
		return nil, nil
	}

	var records []memoryRecord
	err := filepath.WalkDir(r.cfg.MemoryDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(strings.ToLower(d.Name()), ".jsonl") {
			return nil
		}
		fileRecords, err := loadMemoryRecords(path)
		if err != nil {
			return err
		}
		records = append(records, fileRecords...)
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	queryKeywords := extractKeywords(entry.MessageText)
	type scoredMemory struct {
		record memoryRecord
		score  int
	}
	scored := make([]scoredMemory, 0, len(records))
	for _, record := range records {
		if strings.TrimSpace(record.MessageID) != "" && record.MessageID == entry.MessageID {
			continue
		}
		score := scoreMemory(record, entry.ChatID, entry.SenderOpenID, queryKeywords)
		if score <= 0 {
			continue
		}
		scored = append(scored, scoredMemory{record: record, score: score})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].record.RecordedAt > scored[j].record.RecordedAt
	})
	limit := r.cfg.MemoryLimit
	if limit <= 0 {
		limit = 5
	}
	if len(scored) > limit {
		scored = scored[:limit]
	}
	result := make([]memoryRecord, 0, len(scored))
	for _, item := range scored {
		result = append(result, item.record)
	}
	return result, nil
}

func loadMemoryRecords(path string) ([]memoryRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var records []memoryRecord
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var record memoryRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return nil, fmt.Errorf("解析长期记忆失败: %w", err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func (r *Runner) loadProjectContext() string {
	workspace := strings.TrimSpace(r.cfg.Workspace)
	if workspace == "" {
		return ""
	}

	candidates := []string{
		filepath.Join(workspace, "AGENTS.md"),
		filepath.Join(workspace, "CLAUDE.md"),
		filepath.Join(workspace, "GEMINI.md"),
		filepath.Join(workspace, ".lark-agent-context.md"),
	}
	var sections []string
	for _, path := range candidates {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		sections = append(sections, fmt.Sprintf("[%s]\n%s", filepath.Base(path), trimForFeishu(content, 1600)))
	}
	return strings.Join(sections, "\n\n")
}

func buildMemorySummary(user, assistant string) string {
	user = strings.TrimSpace(user)
	assistant = strings.TrimSpace(assistant)
	switch {
	case user == "" && assistant == "":
		return ""
	case assistant == "":
		return trimForFeishu(user, 240)
	case user == "":
		return trimForFeishu(assistant, 240)
	default:
		return trimForFeishu(user+" / "+assistant, 240)
	}
}

var keywordTokenizer = regexp.MustCompile(`[a-zA-Z0-9_]{2,}|[\p{Han}]`)

func extractKeywords(text string) []string {
	matches := keywordTokenizer.FindAllString(strings.ToLower(text), -1)
	seen := make(map[string]struct{}, len(matches))
	keywords := make([]string, 0, len(matches))
	for _, match := range matches {
		if _, ok := seen[match]; ok {
			continue
		}
		seen[match] = struct{}{}
		keywords = append(keywords, match)
	}
	return keywords
}

func scoreMemory(record memoryRecord, chatID, senderOpenID string, queryKeywords []string) int {
	score := 0
	if strings.TrimSpace(record.ChatID) != "" && record.ChatID == chatID {
		score += 5
	}
	if strings.TrimSpace(record.SenderOpenID) != "" && record.SenderOpenID == senderOpenID {
		score += 8
	}
	recordKeywords := record.Keywords
	if len(recordKeywords) == 0 {
		recordKeywords = extractKeywords(strings.Join([]string{record.User, record.Assistant, record.Summary}, "\n"))
	}
	keywordSet := make(map[string]struct{}, len(recordKeywords))
	for _, keyword := range recordKeywords {
		keywordSet[keyword] = struct{}{}
	}
	for _, keyword := range queryKeywords {
		if _, ok := keywordSet[keyword]; ok {
			score += 3
		}
	}
	return score
}
