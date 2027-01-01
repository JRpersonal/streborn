package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// strctl mcp: the same commands as tools for AI agents, over the Model Context
// Protocol on stdio (JSON-RPC 2.0, one message per line). A minimal server of
// our own instead of a library: four methods, no network listener, nothing to
// keep up to date, and the whole surface is this file.
//
// The rule that matters (Jens, 2026-12-20, Q19): a write tool needs a plan
// token. The agent calls plan, gets the plan plus a token valid for ten
// minutes, is told to show the plan to its user, and only with that token may
// it install, update or update firmware. The token is bound to the action, the
// --only selection and the plan's id; if the speakers changed in between, the
// write is refused (--plan-id) and nothing is done. A token is used once.

// mcpProtocolVersions are the protocol revisions this server speaks, newest
// first. The client's choice is echoed when known, else the newest.
var mcpProtocolVersions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// planTokenTTL is how long a plan token is valid.
const planTokenTTL = 10 * time.Minute

type planToken struct {
	action  string
	only    []string
	planID  string
	expires time.Time
}

type mcpServer struct {
	env    strctlEnv
	mu     sync.Mutex
	tokens map[string]planToken
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

const showPlanRule = "Show the plan to the speakers' owner in full and wait for their yes before calling a write tool."

// mcpTools is the tools/list answer.
func mcpTools() []map[string]any {
	only := map[string]any{"type": "array", "items": map[string]any{"type": "string"},
		"description": "Speaker names or IP addresses to act on. Empty: every speaker in this computer's network."}
	token := map[string]any{"type": "string", "description": "The plan_token from the plan tool, at most 10 minutes old."}
	obj := func(props map[string]any, required ...string) map[string]any {
		s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(required) > 0 {
			s["required"] = required
		}
		return s
	}
	return []map[string]any{
		{"name": "discover", "description": "List the Bose SoundTouch speakers in this computer's network and whether they run ST Reborn (STR). Read-only.",
			"inputSchema": obj(map[string]any{"only": only})},
		{"name": "status", "description": "What every speaker runs: STR version, Spotify engine, Bose firmware, reachability. Read-only.",
			"inputSchema": obj(map[string]any{"only": only})},
		{"name": "plan", "description": "Work out what install, update or firmware would do, without changing anything. Returns the plan and a plan_token for the matching write tool. " + showPlanRule,
			"inputSchema": obj(map[string]any{
				"action": map[string]any{"type": "string", "enum": []string{"install", "update", "firmware"}},
				"only":   only,
			}, "action")},
		{"name": "install", "description": "Install STR on the stock speakers of a plan made with action install. Each speaker restarts. " + showPlanRule,
			"inputSchema": obj(map[string]any{"plan_token": token}, "plan_token")},
		{"name": "update", "description": "Update STR on the speakers of a plan made with action update. Speakers restart and music stops. " + showPlanRule,
			"inputSchema": obj(map[string]any{"plan_token": token}, "plan_token")},
		{"name": "firmware", "description": "Update the Bose firmware of the speakers of a plan made with action firmware, one at a time, stopping at the first failure. Only on the owner's explicit request; a speaker must never be unplugged while it updates. " + showPlanRule,
			"inputSchema": obj(map[string]any{"plan_token": token,
				"confirm_firmware": map[string]any{"type": "boolean", "description": "Must be true: the owner explicitly asked for the firmware update."}},
				"plan_token", "confirm_firmware")},
		{"name": "diag", "description": "Save a diagnostic file (the same as the app's Save diagnostic logs) and return its path, for a bug report.",
			"inputSchema": obj(map[string]any{"only": only, "out": map[string]any{"type": "string", "description": "File path for the zip; default in the current folder."}})},
	}
}

// runMCP serves until in closes. It answers the exit code for strctl.
func runMCP(in io.Reader, out io.Writer, env strctlEnv) int {
	s := &mcpServer{env: env, tokens: map[string]planToken{}}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64*1024), 4<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error"}})
			continue
		}
		res, rerr := s.handle(req)
		if len(req.ID) == 0 {
			continue // a notification gets no answer
		}
		_ = enc.Encode(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: res, Error: rerr})
	}
	return exitOK
}

func (s *mcpServer) handle(req rpcRequest) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		version := mcpProtocolVersions[0]
		for _, v := range mcpProtocolVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "strctl", "version": appVersion},
			"instructions": "strctl installs and updates ST Reborn (STR) on Bose SoundTouch speakers in this computer's network. " +
				"Only act on the user's own speakers. Always call plan first, show the plan to the user and act only after they agree. " +
				"Firmware updates only on the user's explicit request; never tell anyone to unplug a speaker while it updates. " +
				"When a result says needsPerson, pass its 'say' sentence on to the user word for word.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "notifications/initialized", "notifications/cancelled":
		return nil, nil
	case "tools/list":
		return map[string]any{"tools": mcpTools()}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{Code: -32602, Message: "invalid params"}
		}
		return s.callTool(p.Name, p.Arguments), nil
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + req.Method}
}

type toolArgs struct {
	Action          string   `json:"action"`
	Only            []string `json:"only"`
	PlanToken       string   `json:"plan_token"`
	ConfirmFirmware bool     `json:"confirm_firmware"`
	Out             string   `json:"out"`
}

// toolResult is a tools/call answer: the command's JSON as text, structured
// as well, and isError for a run that did not do what was asked.
func toolResult(text string, structured any, isError bool) map[string]any {
	r := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
	if structured != nil {
		r["structuredContent"] = structured
	}
	return r
}

func toolError(msg string) map[string]any { return toolResult(msg, nil, true) }

// runCLI runs one strctl command with the server's environment, JSON output.
func (s *mcpServer) runCLI(args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	env := s.env
	env.out, env.errOut, env.isTTY, env.collected = &out, &errOut, false, true
	code := runStrctl(append(args, "--json"), env)
	return code, out.String(), strings.TrimSpace(errOut.String())
}

func onlyArgs(only []string) []string {
	var a []string
	for _, o := range only {
		if o = strings.TrimSpace(o); o != "" {
			a = append(a, "--only", o)
		}
	}
	return a
}

func (s *mcpServer) callTool(name string, raw json.RawMessage) map[string]any {
	var a toolArgs
	if len(raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&a); err != nil {
			return toolError("invalid arguments: " + err.Error())
		}
	}
	switch name {
	case "discover", "status":
		code, out, errText := s.runCLI(append([]string{name}, onlyArgs(a.Only)...)...)
		return s.wrap(code, out, errText)
	case "diag":
		args := append([]string{"diag"}, onlyArgs(a.Only)...)
		if a.Out != "" {
			args = append(args, "--out", a.Out)
		}
		code, out, errText := s.runCLI(args...)
		return s.wrap(code, out, errText)
	case "plan":
		switch a.Action {
		case "install", "update", "firmware":
		default:
			return toolError("action must be install, update or firmware")
		}
		code, out, errText := s.runCLI(append([]string{"plan", a.Action}, onlyArgs(a.Only)...)...)
		var p Plan
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			return s.wrap(code, out, errText)
		}
		res := map[string]any{"plan": p, "exitCode": code}
		if len(p.Targets) > 0 {
			tok := s.issue(a.Action, a.Only, p.PlanID)
			res["plan_token"] = tok
			res["plan_token_expires_in_seconds"] = int(planTokenTTL / time.Second)
			res["next"] = fmt.Sprintf("Show this plan to the owner. After they agree, call %s with plan_token %q.", a.Action, tok)
		} else {
			res["next"] = "Nothing to carry out."
		}
		b, _ := json.MarshalIndent(res, "", "  ")
		return toolResult(string(b), res, false)
	case "install", "update", "firmware":
		if name == "firmware" && !a.ConfirmFirmware {
			return toolError("firmware needs confirm_firmware=true: the owner must explicitly ask for a firmware update.")
		}
		tok, err := s.redeem(a.PlanToken, name)
		if err != "" {
			return toolError(err)
		}
		args := append([]string{name, "--yes", "--plan-id", tok.planID}, onlyArgs(tok.only)...)
		if name == "firmware" {
			args = append(args, "--firmware")
		}
		code, out, errText := s.runCLI(args...)
		return s.wrap(code, out, errText)
	}
	return toolError("unknown tool: " + name)
}

// wrap turns a command's output into a tool result. Exit codes 0, 3, 5 and 6
// carry a full JSON answer and are reported as results; the rest as errors.
func (s *mcpServer) wrap(code int, out, errText string) map[string]any {
	var structured any
	if json.Unmarshal([]byte(out), &structured) != nil {
		structured = nil
	}
	text := strings.TrimSpace(out)
	if errText != "" {
		text = strings.TrimSpace(text + "\n" + errText)
	}
	if text == "" {
		text = fmt.Sprintf("exit code %d", code)
	}
	isErr := code != exitOK && code != exitPartial && code != exitNeedsPerson && code != exitRefused
	if m, ok := structured.(map[string]any); ok {
		m["exitCode"] = code
	}
	return toolResult(text, structured, isErr)
}

// issue makes a plan token.
func (s *mcpServer) issue(action string, only []string, planID string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens[tok] = planToken{action: action, only: append([]string(nil), only...), planID: planID, expires: s.env.now().Add(planTokenTTL)}
	return tok
}

// redeem takes a token out for action, or says why it cannot.
func (s *mcpServer) redeem(tok, action string) (planToken, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tokens[tok]
	if !ok {
		return planToken{}, "unknown or already used plan_token: call plan first and show the plan to the owner."
	}
	delete(s.tokens, tok)
	if s.env.now().After(t.expires) {
		return planToken{}, "the plan_token has expired (10 minutes): call plan again and show the new plan to the owner."
	}
	if t.action != action {
		return planToken{}, fmt.Sprintf("this plan_token is for %s, not %s.", t.action, action)
	}
	return t, ""
}
