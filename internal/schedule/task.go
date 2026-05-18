package schedule

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/yjwong/lark-cli/internal/config"
	timex "github.com/yjwong/lark-cli/internal/time"
)

const (
	statusPending    = "pending"
	statusProcessing = "processing"
	statusCompleted  = "completed"
	statusFailed     = "failed"

	ModeAgent   = "agent"
	ModeDesktop = "desktop"
)

type Task struct {
	ID           string `json:"id"`
	FileKey      string `json:"file_key"`
	Status       string `json:"status"`
	Mode         string `json:"mode"`
	CreatedAt    string `json:"created_at"`
	TriggerAt    string `json:"trigger_at"`
	ClaimedAt    string `json:"claimed_at,omitempty"`
	FinishedAt   string `json:"finished_at,omitempty"`
	MessageID    string `json:"message_id"`
	RootID       string `json:"root_id,omitempty"`
	ChatID       string `json:"chat_id"`
	SenderOpenID string `json:"sender_open_id,omitempty"`
	SenderUserID string `json:"sender_user_id,omitempty"`
	OriginalText string `json:"original_text"`
	RequestText  string `json:"request_text"`
	Result       string `json:"result,omitempty"`
	Error        string `json:"error,omitempty"`
}

type ScheduledEvent struct {
	MessageID    string
	RootID       string
	ChatID       string
	SenderOpenID string
	SenderUserID string
}

type ParsedRequest struct {
	TriggerAt    time.Time
	RequestText  string
	OriginalText string
}

type Queue struct {
	rootDir string
}

func NewQueue(rootDir string) *Queue {
	return &Queue{rootDir: rootDir}
}

func DefaultQueue() *Queue {
	return NewQueue(config.GetGatewayScheduleDir())
}

func ParseRequest(message string, now time.Time, loc *time.Location) (*ParsedRequest, bool) {
	text := strings.TrimSpace(message)
	if text == "" {
		return nil, false
	}
	if loc == nil {
		loc = time.Local
	}

	for _, prefix := range []string{"稍后 ", "稍后\n", "later "} {
		if strings.HasPrefix(strings.ToLower(text), strings.ToLower(prefix)) {
			rest := strings.TrimSpace(text[len(prefix):])
			parts := strings.Fields(rest)
			if len(parts) < 2 {
				return nil, false
			}
			duration, err := timex.ParseDuration(parts[0])
			if err != nil {
				return nil, false
			}
			requestText := strings.TrimSpace(strings.TrimPrefix(rest, parts[0]))
			if requestText == "" {
				return nil, false
			}
			return &ParsedRequest{
				TriggerAt:    now.In(loc).Add(duration),
				RequestText:  requestText,
				OriginalText: text,
			}, true
		}
	}

	for _, prefix := range []string{"定时 ", "定时\n", "schedule "} {
		if strings.HasPrefix(strings.ToLower(text), strings.ToLower(prefix)) {
			rest := strings.TrimSpace(text[len(prefix):])
			for _, layoutLen := range []int{19, 16, 10} {
				if len(rest) < layoutLen {
					continue
				}
				rawTime := strings.TrimSpace(rest[:layoutLen])
				triggerAt, err := timex.Parse(rawTime, loc)
				if err != nil {
					continue
				}
				requestText := strings.TrimSpace(rest[layoutLen:])
				if requestText == "" {
					return nil, false
				}
				return &ParsedRequest{
					TriggerAt:    triggerAt,
					RequestText:  requestText,
					OriginalText: text,
				}, true
			}
		}
	}

	return nil, false
}

func (q *Queue) Enqueue(triggerAt time.Time, mode, originalText, requestText string, event ScheduledEvent) (*Task, error) {
	if strings.TrimSpace(requestText) == "" {
		return nil, fmt.Errorf("scheduled request is empty")
	}
	if err := q.ensureDirs(); err != nil {
		return nil, err
	}

	fileKey := fmt.Sprintf("%d-%s", triggerAt.UTC().Unix(), uuid.NewString())
	task := &Task{
		ID:           uuid.NewString(),
		FileKey:      fileKey,
		Status:       statusPending,
		Mode:         strings.TrimSpace(mode),
		CreatedAt:    time.Now().Format(time.RFC3339Nano),
		TriggerAt:    triggerAt.Format(time.RFC3339),
		MessageID:    event.MessageID,
		RootID:       event.RootID,
		ChatID:       event.ChatID,
		SenderOpenID: event.SenderOpenID,
		SenderUserID: event.SenderUserID,
		OriginalText: strings.TrimSpace(originalText),
		RequestText:  strings.TrimSpace(requestText),
	}

	if err := q.writeTask(filepath.Join(q.pendingDir(), fileKey+".json"), task); err != nil {
		return nil, err
	}
	return task, nil
}

func (q *Queue) PopDue(now time.Time) (*Task, error) {
	if err := q.ensureDirs(); err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(q.pendingDir())
	if err != nil {
		return nil, fmt.Errorf("read scheduled tasks: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}

		src := filepath.Join(q.pendingDir(), entry.Name())
		task, err := q.readTask(src)
		if err != nil {
			return nil, err
		}
		triggerAt, err := time.Parse(time.RFC3339, task.TriggerAt)
		if err != nil {
			return nil, fmt.Errorf("parse scheduled trigger time: %w", err)
		}
		if triggerAt.After(now) {
			continue
		}

		dst := filepath.Join(q.processingDir(), entry.Name())
		if err := os.Rename(src, dst); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("claim scheduled task: %w", err)
		}

		task.Status = statusProcessing
		task.ClaimedAt = time.Now().Format(time.RFC3339Nano)
		if err := q.writeTask(dst, task); err != nil {
			return nil, err
		}
		return task, nil
	}

	return nil, nil
}

func (q *Queue) Complete(task *Task, result string) error {
	return q.finishTask(task, statusCompleted, result, "")
}

func (q *Queue) Fail(task *Task, errorText string) error {
	return q.finishTask(task, statusFailed, "", errorText)
}

func DescribeTask(task *Task) string {
	if task == nil {
		return ""
	}
	return fmt.Sprintf("已记录定时任务，将在 %s 触发：%s", task.TriggerAt, task.RequestText)
}

func (q *Queue) finishTask(task *Task, status, result, errorText string) error {
	if task == nil {
		return fmt.Errorf("scheduled task is nil")
	}
	if err := q.ensureDirs(); err != nil {
		return err
	}

	filename := task.FileKey + ".json"
	src := filepath.Join(q.processingDir(), filename)
	current, err := q.readTask(src)
	if err != nil {
		return err
	}
	current.Status = status
	current.FinishedAt = time.Now().Format(time.RFC3339Nano)
	current.Result = strings.TrimSpace(result)
	current.Error = strings.TrimSpace(errorText)

	var dst string
	switch status {
	case statusCompleted:
		dst = filepath.Join(q.completedDir(), filename)
	case statusFailed:
		dst = filepath.Join(q.failedDir(), filename)
	default:
		return fmt.Errorf("unsupported scheduled task status: %s", status)
	}
	if err := q.writeTask(dst, current); err != nil {
		return err
	}
	if err := os.Remove(src); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove processing scheduled task: %w", err)
	}
	return nil
}

func (q *Queue) ensureDirs() error {
	for _, dir := range []string{q.pendingDir(), q.processingDir(), q.completedDir(), q.failedDir()} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return fmt.Errorf("create scheduled task directory %s: %w", dir, err)
		}
	}
	return nil
}

func (q *Queue) pendingDir() string    { return filepath.Join(q.rootDir, statusPending) }
func (q *Queue) processingDir() string { return filepath.Join(q.rootDir, statusProcessing) }
func (q *Queue) completedDir() string  { return filepath.Join(q.rootDir, statusCompleted) }
func (q *Queue) failedDir() string     { return filepath.Join(q.rootDir, statusFailed) }

func (q *Queue) writeTask(path string, task *Task) error {
	data, err := json.MarshalIndent(task, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal scheduled task: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write scheduled task: %w", err)
	}
	return nil
}

func (q *Queue) readTask(path string) (*Task, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read scheduled task: %w", err)
	}
	var task Task
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, fmt.Errorf("parse scheduled task: %w", err)
	}
	return &task, nil
}
