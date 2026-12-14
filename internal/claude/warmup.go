package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"
)

// WarmUpArgs send one minimal prompt, the least a request to the model can
// cost, to start the five-hour limit's period (see package warmup):
//
//   - Haiku, the cheapest model.
//   - --system-prompt replaces Claude Code's own system prompt and --tools ""
//     removes every tool: those two alone are thousands of tokens.
//   - --strict-mcp-config starts no MCP servers; --no-session-persistence
//     leaves no transcript.
//   - The prompt asks for a one-word answer.
var WarmUpArgs = []string{
	"-p",
	"--model", "haiku",
	"--no-session-persistence",
	"--strict-mcp-config",
	"--tools", "",
	"--system-prompt", "Answer in one word.",
	"--output-format", "json",
	"Reply with 'hi' only.",
}

// WarmUpTimeout is how long the prompt may take.
var WarmUpTimeout = 90 * time.Second

// WarmUpResult is what claude said about the prompt.
type WarmUpResult struct {
	Reply   string          `json:"reply"`
	CostUSD float64         `json:"cost_usd"`
	Usage   json.RawMessage `json:"usage,omitempty"`
	Model   json.RawMessage `json:"model_usage,omitempty"`
}

// WarmUp sends the minimal prompt with the claude at path, in dir, and
// returns what claude reports about it.
func WarmUp(ctx context.Context, path, dir string, env []string) (WarmUpResult, error) {
	ctx, cancel := context.WithTimeout(ctx, WarmUpTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, WarmUpArgs...)
	cmd.Dir = dir
	cmd.Env = env
	prepare(cmd)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	errOut := &tail{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = &out, errOut
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return WarmUpResult{}, fmt.Errorf("no answer within %s", WarmUpTimeout)
		}
		return WarmUpResult{}, fmt.Errorf("%v: %s", err, truncate(errOut.String(), 300))
	}
	var res struct {
		IsError    bool            `json:"is_error"`
		Subtype    string          `json:"subtype"`
		Result     string          `json:"result"`
		CostUSD    float64         `json:"total_cost_usd"`
		Usage      json.RawMessage `json:"usage"`
		ModelUsage json.RawMessage `json:"modelUsage"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		return WarmUpResult{}, fmt.Errorf("reading claude's answer: %v: %s", err, truncate(out.String(), 300))
	}
	r := WarmUpResult{Reply: truncate(res.Result, 200), CostUSD: res.CostUSD, Usage: res.Usage, Model: res.ModelUsage}
	if res.IsError {
		return r, fmt.Errorf("claude reported an error (subtype %q): %s", res.Subtype, truncate(res.Result, 300))
	}
	// Only an answer from the model starts the period. A prompt turned down
	// (the limit still reached, say) may still come back without an error
	// flag, but then nothing was generated.
	var usage struct {
		OutputTokens int `json:"output_tokens"`
	}
	json.Unmarshal(res.Usage, &usage)
	if usage.OutputTokens < 1 {
		return r, fmt.Errorf("the model did not answer (no output tokens): %s", truncate(res.Result, 300))
	}
	return r, nil
}
