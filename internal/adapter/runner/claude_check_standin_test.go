package runner

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

const checkStandInName = "stand-in-claude-"

const checkStandInVersion = "2.1.999"

type checkStandInModel struct {
	Tokens int
	USD    float64
}

func runCheckStandIn() {
	name, ok := strings.CutPrefix(filepath.Base(os.Args[0]), checkStandInName)
	if !ok {
		return
	}
	fmt.Println(checkStandInAnswer(name, os.Args[1:]))
	os.Exit(0)
}

func checkStandInAnswer(behaviour string, args []string) string {
	if args[0] == "--version" {
		return checkStandInVersion + " (Claude Code)"
	}
	option := func(name string) string {
		if i := slices.Index(args, name); i >= 0 {
			return args[i+1]
		}
		return ""
	}
	io.ReadAll(os.Stdin)
	account, beside := os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Dir(os.Args[0])
	switch behaviour {
	case "hangs":
		os.WriteFile(filepath.Join(beside, "started"), []byte(account), 0o600)
		time.Sleep(time.Minute)
	case "silent":
		return "example text that is not a result"
	case "asks-nothing":
		return `{"type":"result","subtype":"success","is_error":false,"session_id":"` + sessionForCheck + `","total_cost_usd":0,"usage":{},"modelUsage":{}}`
	case "reaches-out":
		address, _ := os.ReadFile(filepath.Join(beside, "address"))
		_, err := net.DialTimeout("tcp", string(address), 2*time.Second)
		os.WriteFile(filepath.Join(beside, "refusal"), []byte(fmt.Sprint(err)), 0o600)
	}
	var settings struct {
		Helper string            `json:"apiKeyHelper"`
		Env    map[string]string `json:"env"`
	}
	b, _ := os.ReadFile(filepath.Join(account, "settings.json"))
	json.Unmarshal(b, &settings)
	earlier := map[string]checkStandInModel{}
	kept := filepath.Join(account, "session.json")
	if b, err := os.ReadFile(kept); err == nil && option("--resume") != "" {
		json.Unmarshal(b, &earlier)
	}
	model, limit := option("--model"), 0.0
	if behaviour != "ignores-cap" {
		limit, _ = strconv.ParseFloat(option("--max-budget-usd"), 64)
	}
	subtype, status, tokens, cost := "success", 0, 0, 0.0
	for n := 0; n < 10; n++ {
		req, _ := http.NewRequest(http.MethodPost, settings.Env["ANTHROPIC_BASE_URL"]+"/v1/messages", strings.NewReader(fmt.Sprintf(`{"model":%q}`, model)))
		req.Header.Set("X-Api-Key", strings.TrimPrefix(settings.Helper, "echo "))
		if behaviour == "loses-the-key" {
			req.Header.Del("X-Api-Key")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err.Error()
		}
		var body struct {
			Stop  string `json:"stop_reason"`
			Usage struct {
				Input  int `json:"input_tokens"`
				Output int `json:"output_tokens"`
			} `json:"usage"`
		}
		json.NewDecoder(res.Body).Decode(&body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			subtype, status = "error_during_execution", res.StatusCode
			break
		}
		if behaviour == "needs-the-keychain" && exec.Command("/usr/bin/security", "help").Run() != nil {
			return `{"type":"result","subtype":"success","is_error":true,"session_id":"` + sessionForCheck + `","total_cost_usd":0,"usage":{},"modelUsage":{}}`
		}
		tokens += body.Usage.Input + body.Usage.Output
		cost += float64(body.Usage.Input)*2e-6 + float64(body.Usage.Output)*1e-5
		if limit > 0 && cost > limit {
			subtype = "error_max_budget_usd"
			break
		}
		if body.Stop != "tool_use" {
			break
		}
	}
	now := earlier[model]
	earlier[model] = checkStandInModel{now.Tokens + tokens, now.USD + cost}
	b, _ = json.Marshal(earlier)
	os.WriteFile(kept, b, 0o600)
	total, models := 0.0, map[string]map[string]any{}
	for name, m := range earlier {
		total += m.USD
		models[name] = map[string]any{"inputTokens": m.Tokens, "costUSD": m.USD}
	}
	if behaviour == "reports-each-turn" {
		total = cost
	}
	models[model]["costBasis"] = "list"
	if !strings.HasPrefix(model, "claude-") && behaviour != "hides-guesses" {
		models[model]["costBasis"] = "unknown"
	}
	result := map[string]any{"type": "result", "subtype": subtype, "is_error": subtype != "success", "session_id": sessionForCheck, "total_cost_usd": total, "usage": map[string]int{"input_tokens": tokens}, "modelUsage": models}
	if status != 0 {
		result["api_error_status"] = status
	}
	b, _ = json.Marshal(result)
	return string(b)
}

const sessionForCheck = "00000000-0000-4000-8000-000000000009"
