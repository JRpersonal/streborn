package main

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// mcpSession sends requests to a server and reads its answers by id.
type mcpSession struct {
	t      *testing.T
	srv    *mcpServer
	clock  *time.Time
	nextID int
}

func newMCPSession(t *testing.T, ops strctlOps) (*mcpSession, *testRun) {
	r := &testRun{}
	clock := time.Unix(1_800_000_000, 0)
	env := r.env(ops)
	env.now = func() time.Time { return clock }
	return &mcpSession{t: t, srv: &mcpServer{env: env, tokens: map[string]planToken{}}, clock: &clock}, r
}

func (m *mcpSession) call(method string, params any) map[string]any {
	m.t.Helper()
	m.nextID++
	raw, _ := json.Marshal(params)
	res, rerr := m.srv.handle(rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: method, Params: raw})
	if rerr != nil {
		m.t.Fatalf("%s: rpc error %+v", method, rerr)
	}
	b, _ := json.Marshal(res)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func (m *mcpSession) tool(name string, args map[string]any) (text string, isError bool, structured map[string]any) {
	m.t.Helper()
	res := m.call("tools/call", map[string]any{"name": name, "arguments": args})
	content := res["content"].([]any)
	text = content[0].(map[string]any)["text"].(string)
	isError, _ = res["isError"].(bool)
	structured, _ = res["structuredContent"].(map[string]any)
	return text, isError, structured
}

func TestMCPInitializeAndListTools(t *testing.T) {
	m, _ := newMCPSession(t, &fakeOps{})
	init := m.call("initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if init["protocolVersion"] != "2025-03-26" {
		t.Errorf("protocol = %v", init["protocolVersion"])
	}
	if !strings.Contains(init["instructions"].(string), "plan") {
		t.Error("instructions do not tell the agent to plan first")
	}
	tools := m.call("tools/list", nil)["tools"].([]any)
	names := map[string]map[string]any{}
	for _, tl := range tools {
		tm := tl.(map[string]any)
		names[tm["name"].(string)] = tm
	}
	for _, want := range []string{"discover", "status", "plan", "install", "update", "firmware", "diag"} {
		if _, ok := names[want]; !ok {
			t.Errorf("tool %s missing", want)
		}
	}
	for _, w := range []string{"install", "update", "firmware", "plan"} {
		if !strings.Contains(names[w]["description"].(string), "Show the plan") {
			t.Errorf("%s description does not ask to show the plan", w)
		}
	}
}

func TestMCPWriteNeedsAFreshMatchingToken(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox}, installRes: map[string]InstallSpeakerOutcome{stockBox.Host: {Installed: true}}}
	m, _ := newMCPSession(t, ops)

	if _, isErr, _ := m.tool("install", map[string]any{"plan_token": "made-up"}); !isErr {
		t.Error("install ran with a made-up token")
	}
	if len(ops.installs) != 0 {
		t.Fatal("something was installed without a plan")
	}

	_, isErr, st := m.tool("plan", map[string]any{"action": "install"})
	if isErr {
		t.Fatal("plan failed")
	}
	tok, _ := st["plan_token"].(string)
	if tok == "" {
		t.Fatalf("no token: %v", st)
	}
	if len(ops.installs) != 0 {
		t.Fatal("plan installed something")
	}
	// A token for install does not unlock update.
	if _, isErr, _ := m.tool("update", map[string]any{"plan_token": tok}); !isErr {
		t.Error("an install token was accepted by update")
	}
	// It was used up by that attempt; a fresh plan is needed.
	_, _, st = m.tool("plan", map[string]any{"action": "install"})
	tok = st["plan_token"].(string)
	text, isErr, _ := m.tool("install", map[string]any{"plan_token": tok})
	if isErr || len(ops.installs) != 1 {
		t.Fatalf("install with a fresh token: err=%v installs=%v\n%s", isErr, ops.installs, text)
	}
	// Used once.
	if _, isErr, _ := m.tool("install", map[string]any{"plan_token": tok}); !isErr {
		t.Error("a token was used twice")
	}
}

func TestMCPTokenExpires(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox}}
	m, _ := newMCPSession(t, ops)
	_, _, st := m.tool("plan", map[string]any{"action": "install"})
	tok := st["plan_token"].(string)
	*m.clock = m.clock.Add(planTokenTTL + time.Second)
	text, isErr, _ := m.tool("install", map[string]any{"plan_token": tok})
	if !isErr || !strings.Contains(text, "expired") || len(ops.installs) != 0 {
		t.Fatalf("expired token: err=%v installs=%v %s", isErr, ops.installs, text)
	}
}

func TestMCPRefusesWhenTheSpeakersChanged(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{stockBox}}
	m, _ := newMCPSession(t, ops)
	_, _, st := m.tool("plan", map[string]any{"action": "install"})
	tok := st["plan_token"].(string)
	// A second stock speaker shows up between plan and install.
	ops.boxes = append(ops.boxes, BoxInfo{Host: "192.0.2.15", Kind: "stock", FriendlyName: "New"})
	text, _, _ := m.tool("install", map[string]any{"plan_token": tok})
	if len(ops.installs) != 0 || !strings.Contains(text, "plan changed") {
		t.Fatalf("installed against a changed plan: %v\n%s", ops.installs, text)
	}
}

func TestMCPFirmwareNeedsConfirmation(t *testing.T) {
	ops := &fakeOps{boxes: []BoxInfo{strBox}}
	m, _ := newMCPSession(t, ops)
	text, isErr, _ := m.tool("firmware", map[string]any{"plan_token": "x"})
	if !isErr || !strings.Contains(text, "confirm_firmware") || len(ops.flashes) != 0 {
		t.Fatalf("firmware without confirmation: %v %s", isErr, text)
	}
}

func TestMCPRejectsUnknownArguments(t *testing.T) {
	m, _ := newMCPSession(t, &fakeOps{})
	if _, isErr, _ := m.tool("discover", map[string]any{"ssid": "home"}); !isErr {
		t.Error("an unknown argument was accepted")
	}
}

func TestMCPOverStdio(t *testing.T) {
	r := &testRun{}
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
not json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"discover","arguments":{}}}
{"jsonrpc":"2.0","id":3,"method":"nope"}
`)
	var out strings.Builder
	env := r.env(&fakeOps{boxes: []BoxInfo{stockBox}})
	if code := runMCP(in, &out, env); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	var lines []map[string]any
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("not one JSON message per line: %q", sc.Text())
		}
		lines = append(lines, m)
	}
	if len(lines) != 4 { // initialize, parse error, discover, method not found
		t.Fatalf("%d answers:\n%s", len(lines), out.String())
	}
	if lines[1]["error"] == nil || lines[3]["error"] == nil {
		t.Errorf("errors not reported: %v %v", lines[1], lines[3])
	}
	if !strings.Contains(out.String(), stockBox.Host) {
		t.Error("discover answer missing")
	}
}

// An agent reads the answer after the install has ended; "unplug it now" would
// be wrong by then.
func TestMCPInstallDoesNotAskToUnplugAfterwards(t *testing.T) {
	m, _ := newMCPSession(t, &fakeOps{boxes: []BoxInfo{stockBox}, unplug: []bool{true},
		installRes: map[string]InstallSpeakerOutcome{stockBox.Host: {Installed: true}}})
	_, _, st := m.tool("plan", map[string]any{"action": "install"})
	text, _, _ := m.tool("install", map[string]any{"plan_token": st["plan_token"]})
	if strings.Contains(text, "Unplug it") || !strings.Contains(text, "done") {
		t.Errorf("answer: %s", text)
	}
}
