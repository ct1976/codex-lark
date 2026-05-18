package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yjwong/lark-cli/internal/inbound"
)

func TestShouldOrchestrate(t *testing.T) {
	cases := map[string]bool{
		"请帮我检查 README":                      false,
		"先看 README，再跑测试，最后总结风险":             true,
		"/delegate 检查网关 || 检查 agent":        true,
		"1. 检查 gateway\n2. 检查 agent\n3. 总结": true,
	}
	for input, want := range cases {
		if got := shouldOrchestrate(input); got != want {
			t.Fatalf("shouldOrchestrate(%q)=%v want %v", input, got, want)
		}
	}
}

func TestParseExecutionPlanStripsMarkdownFence(t *testing.T) {
	raw := "```json\n{\"goal\":\"处理仓库\",\"steps\":[{\"title\":\"看 README\",\"prompt\":\"检查 README 的现状\"},{\"title\":\"跑测试\",\"prompt\":\"运行 go test ./... 并总结\"}]}\n```"
	plan, err := parseExecutionPlan(raw, 3)
	if err != nil {
		t.Fatalf("parseExecutionPlan failed: %v", err)
	}
	if len(plan.Steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(plan.Steps))
	}
	if plan.Steps[0].Title != "看 README" {
		t.Fatalf("unexpected first step: %+v", plan.Steps[0])
	}
}

func TestExecuteOrchestratedRunsPlannerStepsAndSynthesis(t *testing.T) {
	dir := t.TempDir()
	runner := NewRunner(Config{
		Enabled:        true,
		SessionDir:     filepath.Join(dir, "sessions"),
		MemoryDir:      filepath.Join(dir, "memory"),
		Orchestrate:    true,
		MaxSteps:       3,
		ResultMaxChars: 1800,
	}, nil)

	var prompts []string
	responses := []string{
		`{"goal":"完成仓库检查","steps":[{"title":"查看 README","prompt":"检查 README 中关于 gateway 的描述"},{"title":"运行测试","prompt":"运行 go test ./... 并记录结果"}]}`,
		"README 描述基本完整，但缺少编排层说明。",
		"go test ./... 通过。",
		"已完成检查：README 需要补充编排层说明，测试已通过。",
	}
	runner.execPromptFn = func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		if len(prompts) > len(responses) {
			t.Fatalf("unexpected prompt count: %d", len(prompts))
		}
		return responses[len(prompts)-1], nil
	}

	result, err := runner.execute(inbound.LoggedEvent{
		ChatID:       "oc_123",
		SenderOpenID: "ou_123",
		MessageID:    "om_123",
		MessageText:  "先检查 README，再跑测试，最后给我结论",
	})
	if err != nil {
		t.Fatalf("execute failed: %v", err)
	}
	if result != "已完成检查：README 需要补充编排层说明，测试已通过。" {
		t.Fatalf("unexpected result: %q", result)
	}
	if len(prompts) != 4 {
		t.Fatalf("expected 4 prompt executions, got %d", len(prompts))
	}
	if !strings.Contains(prompts[0], "仅输出 JSON") {
		t.Fatalf("expected planner prompt first, got %q", prompts[0])
	}
	if !strings.Contains(prompts[3], "子任务结果") {
		t.Fatalf("expected synthesis prompt last, got %q", prompts[3])
	}
}
