package schedule

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseRequestLater(t *testing.T) {
	now := time.Date(2026, 5, 18, 10, 0, 0, 0, time.Local)
	got, ok := ParseRequest("稍后 30m 帮我检查 README", now, time.Local)
	if !ok {
		t.Fatalf("expected later request to parse")
	}
	if got.RequestText != "帮我检查 README" {
		t.Fatalf("unexpected request text: %q", got.RequestText)
	}
	if got.TriggerAt.Sub(now) != 30*time.Minute {
		t.Fatalf("unexpected trigger delay: %s", got.TriggerAt.Sub(now))
	}
}

func TestParseRequestSchedule(t *testing.T) {
	got, ok := ParseRequest("定时 2026-05-18 20:30 打开飞书并回复群消息", time.Now(), time.Local)
	if !ok {
		t.Fatalf("expected schedule request to parse")
	}
	if got.RequestText != "打开飞书并回复群消息" {
		t.Fatalf("unexpected request text: %q", got.RequestText)
	}
	if got.TriggerAt.Hour() != 20 || got.TriggerAt.Minute() != 30 {
		t.Fatalf("unexpected trigger time: %s", got.TriggerAt)
	}
}

func TestQueuePopDue(t *testing.T) {
	q := NewQueue(filepath.Join(t.TempDir(), "scheduled"))
	now := time.Now()

	_, err := q.Enqueue(now.Add(-time.Minute), ModeAgent, "稍后 1m foo", "foo", ScheduledEvent{
		MessageID: "om_1",
		ChatID:    "oc_1",
	})
	if err != nil {
		t.Fatalf("enqueue past task: %v", err)
	}
	_, err = q.Enqueue(now.Add(time.Hour), ModeAgent, "稍后 1h bar", "bar", ScheduledEvent{
		MessageID: "om_2",
		ChatID:    "oc_1",
	})
	if err != nil {
		t.Fatalf("enqueue future task: %v", err)
	}

	task, err := q.PopDue(now)
	if err != nil {
		t.Fatalf("pop due: %v", err)
	}
	if task == nil || task.RequestText != "foo" {
		t.Fatalf("unexpected due task: %+v", task)
	}
}
