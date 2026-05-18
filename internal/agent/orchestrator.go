package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/yjwong/lark-cli/internal/inbound"
)

type executionPlan struct {
	Goal  string          `json:"goal"`
	Steps []executionStep `json:"steps"`
}

type executionStep struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

type stepResult struct {
	Title  string
	Result string
}

var numberedTaskPattern = regexp.MustCompile(`(?m)^\s*(\d+[.)]|[-*])\s+\S`)

func shouldOrchestrate(message string) bool {
	text := strings.TrimSpace(strings.ToLower(message))
	if text == "" {
		return false
	}
	if strings.HasPrefix(text, "/delegate ") || strings.HasPrefix(text, "/orchestrate ") {
		return true
	}
	if numberedTaskPattern.MatchString(text) {
		return true
	}
	if strings.Contains(text, "分步") || strings.Contains(text, "拆成") || strings.Contains(text, "一步步") || strings.Contains(text, "分别") {
		return true
	}
	return strings.Contains(text, "先") && (strings.Contains(text, "再") || strings.Contains(text, "然后") || strings.Contains(text, "最后"))
}

func (r *Runner) executeOrchestrated(ctx context.Context, entry inbound.LoggedEvent, state sessionState, promptCtx promptContext) (string, error) {
	planPrompt := buildPlanPrompt(entry, state, promptCtx, r.cfg.MaxSteps)
	rawPlan, err := r.executePrompt(ctx, planPrompt)
	if err != nil {
		return "", err
	}

	plan, err := parseExecutionPlan(rawPlan, r.cfg.MaxSteps)
	if err != nil {
		r.logger.Printf("orchestration plan parse failed for message_id=%s: %v", entry.MessageID, err)
		return "", nil
	}
	if len(plan.Steps) < 2 {
		return "", nil
	}

	results := make([]stepResult, 0, len(plan.Steps))
	for i, step := range plan.Steps {
		stepPrompt := buildStepPrompt(entry, plan, results, i, step)
		result, err := r.executePrompt(ctx, stepPrompt)
		if err != nil {
			return "", fmt.Errorf("子任务 %d 失败：%w", i+1, err)
		}
		results = append(results, stepResult{
			Title:  step.Title,
			Result: trimForFeishu(result, 600),
		})
	}

	finalPrompt := buildSynthesisPrompt(entry, plan, results, r.cfg.ResultMaxChars)
	finalResult, err := r.executePrompt(ctx, finalPrompt)
	if err != nil {
		r.logger.Printf("orchestration synthesis failed for message_id=%s: %v", entry.MessageID, err)
		return renderFallbackSynthesis(plan, results, r.cfg.ResultMaxChars), nil
	}
	return finalResult, nil
}

func buildPlanPrompt(entry inbound.LoggedEvent, state sessionState, ctx promptContext, maxSteps int) string {
	if maxSteps <= 0 {
		maxSteps = 3
	}
	return strings.TrimSpace(fmt.Sprintf(`
你是本地任务编排器，要把一条飞书请求拆成最多 %d 个可执行子任务。

要求：
- 仅输出 JSON，不要 Markdown，不要解释。
- 如果不需要拆分，返回 1 个 step。
- 每个 step 都必须是可以独立交给子代理执行的中文 prompt。
- step.prompt 必须直接描述要做什么、要产出什么，不要写“参考上文”。
- 不要生成 GUI/桌面步骤；这类任务已在更外层路由。

会话上下文：
%s

长期记忆：
%s

项目上下文：
%s

用户请求：
%s

输出格式：
{"goal":"...","steps":[{"title":"...","prompt":"..."},{"title":"...","prompt":"..."}]}
`, maxSteps, renderSessionContext(state), renderMemoryContext(ctx.Memories), renderProjectContext(ctx.ProjectContext), strings.TrimSpace(entry.MessageText)))
}

func parseExecutionPlan(raw string, maxSteps int) (executionPlan, error) {
	if maxSteps <= 0 {
		maxSteps = 3
	}
	jsonText, err := extractJSONObject(raw)
	if err != nil {
		return executionPlan{}, err
	}
	var plan executionPlan
	if err := json.Unmarshal([]byte(jsonText), &plan); err != nil {
		return executionPlan{}, err
	}
	plan.Goal = strings.TrimSpace(plan.Goal)
	steps := make([]executionStep, 0, len(plan.Steps))
	for _, step := range plan.Steps {
		step.Title = strings.TrimSpace(step.Title)
		step.Prompt = strings.TrimSpace(step.Prompt)
		if step.Title == "" || step.Prompt == "" {
			continue
		}
		steps = append(steps, step)
		if len(steps) >= maxSteps {
			break
		}
	}
	plan.Steps = steps
	if len(plan.Steps) == 0 {
		return executionPlan{}, fmt.Errorf("empty steps")
	}
	return plan, nil
}

func extractJSONObject(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	start := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return "", fmt.Errorf("json object not found")
	}
	return text[start : end+1], nil
}

func buildStepPrompt(entry inbound.LoggedEvent, plan executionPlan, completed []stepResult, idx int, step executionStep) string {
	var done strings.Builder
	if len(completed) == 0 {
		done.WriteString("暂无已完成子任务。")
	} else {
		for i, item := range completed {
			done.WriteString(fmt.Sprintf("%d. %s\n%s\n", i+1, item.Title, item.Result))
		}
	}
	return strings.TrimSpace(fmt.Sprintf(`
你是主代理拆分出来的子代理，当前处理飞书任务中的一个阶段。

总目标：
%s

原始用户请求：
%s

已完成子任务：
%s

当前子任务 %d/%d：
标题：%s
要求：%s

输出要求：
- 直接执行或分析当前子任务。
- 只返回当前子任务的结果，不要解释编排过程。
- 默认中文，简洁，适合后续由主代理汇总。
`, strings.TrimSpace(plan.Goal), strings.TrimSpace(entry.MessageText), strings.TrimSpace(done.String()), idx+1, len(plan.Steps), step.Title, step.Prompt))
}

func buildSynthesisPrompt(entry inbound.LoggedEvent, plan executionPlan, results []stepResult, resultMaxChars int) string {
	var body strings.Builder
	for i, item := range results {
		body.WriteString(fmt.Sprintf("%d. %s\n%s\n\n", i+1, item.Title, item.Result))
	}
	return strings.TrimSpace(fmt.Sprintf(`
你是主代理，下面是多个子代理对同一飞书请求的执行结果。请汇总成最终回复。

要求：
- 直接给最终结论或结果。
- 默认中文，适合直接回飞书。
- 不要暴露“子代理”“编排器”“阶段执行”等内部术语。
- 最终回复控制在 %d 个字符以内。

原始用户请求：
%s

任务目标：
%s

子任务结果：
%s
`, resultMaxChars, strings.TrimSpace(entry.MessageText), strings.TrimSpace(plan.Goal), strings.TrimSpace(body.String())))
}

func renderFallbackSynthesis(plan executionPlan, results []stepResult, resultMaxChars int) string {
	lines := []string{"已按分阶段方式处理。"}
	for i, item := range results {
		lines = append(lines, fmt.Sprintf("%d. %s：%s", i+1, item.Title, strings.TrimSpace(item.Result)))
	}
	if strings.TrimSpace(plan.Goal) != "" {
		lines = append(lines, "结论："+strings.TrimSpace(plan.Goal))
	}
	return trimForFeishu(strings.Join(lines, "\n"), resultMaxChars)
}
