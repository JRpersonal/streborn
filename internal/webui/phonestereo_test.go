package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/JRpersonal/streborn/internal/boxapi"
	"github.com/JRpersonal/streborn/internal/zones"
)

const (
	psSelfHost = "127.0.0.1"
	psSelfIP   = "192.168.1.10"
	psPartner  = "192.168.1.20"
	psOther    = "192.168.1.30"
	psSelfID   = "AABBCCDDEE01"
	psPartID   = "AABBCCDDEE02"
)

// psRig is a SoundTouch 10 next to another SoundTouch 10 and a SoundTouch 30.
type psRig struct {
	s      *Server
	infos  map[string]boxapi.Info
	groups map[string]boxapi.Group
	formed []zoneFormReq
	set    []string
	clears int
}

func newPSRig(t *testing.T) *psRig {
	t.Helper()
	rig := &psRig{
		infos: map[string]boxapi.Info{
			psSelfHost: {DeviceID: psSelfID, Type: "SoundTouch 10"},
			psPartner:  {DeviceID: psPartID, Type: "SoundTouch 10"},
			psOther:    {DeviceID: "AABBCCDDEE03", Type: "SoundTouch 30"},
		},
		groups: map[string]boxapi.Group{},
	}
	s := quietServer(psSelfHost)
	s.zones = zones.New()
	s.boxNameFn = func() (string, string) { return "Kitchen", "SoundTouch 10" }
	s.fetchInfoFn = func(_ context.Context, h string) (boxapi.Info, error) {
		if i, ok := rig.infos[h]; ok {
			return i, nil
		}
		return boxapi.Info{}, errors.New("no answer")
	}
	s.fetchGroupFn = func(_ context.Context, h string) (boxapi.Group, error) {
		if _, ok := rig.infos[h]; !ok {
			return boxapi.Group{}, errors.New("no answer")
		}
		return rig.groups[h], nil
	}
	s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) { return boxapi.Zone{}, nil }
	s.peersFn = func(context.Context) []PeerLink {
		return []PeerLink{
			{Name: "Office", IP: psPartner, URL: "http://" + psPartner + ":8888/"}, // two SoundTouch 10s never reach each other's web port
			{Name: "Lounge", IP: psOther, URL: "http://" + psOther + ":8888/", Reachable: true},
		}
	}
	s.margeGroupSet = func(doc string) error { rig.set = append(rig.set, doc); return nil }
	s.margeGroupClear = func(string) { rig.clears++ }
	s.formZoneFn = func(_ context.Context, req zoneFormReq) *zoneFormAnswer {
		rig.formed = append(rig.formed, req)
		return zoneFormOK(map[string]any{"ok": true, "stereo": true})
	}
	rig.s = s
	return rig
}

func psPair(master string) boxapi.Group {
	return boxapi.Group{ID: "1", Name: "Den", MasterDeviceID: master, Status: "GROUP_OK", Members: []boxapi.ZoneMember{
		{DeviceID: psSelfID, IP: psSelfIP}, {DeviceID: psPartID, IP: psPartner},
	}}
}

func (rig *psRig) do(t *testing.T, method, query, body, origin string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, "http://"+psSelfIP+":8888"+phoneStereoPath+query, strings.NewReader(body))
	r.RemoteAddr = "192.168.1.99:50000"
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	rig.s.handlePhoneStereo(rec, r)
	out := map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestPhoneStereoOffersOnlyTheOtherSoundTouch10(t *testing.T) {
	rig := newPSRig(t)
	_, got := rig.do(t, http.MethodGet, "?candidates=1", "", "")
	cands, _ := got["candidates"].([]any)
	if got["canPair"] != true || len(cands) != 1 || cands[0].(map[string]any)["ip"] != psPartner {
		t.Fatalf("want exactly the other SoundTouch 10, got %v", got)
	}
}

func TestPhoneStereoAsksNobodyOnAnotherModel(t *testing.T) {
	rig := newPSRig(t)
	rig.s.boxNameFn = func() (string, string) { return "Lounge", "SoundTouch 30" }
	rig.s.fetchInfoFn = func(context.Context, string) (boxapi.Info, error) {
		t.Error("a SoundTouch 30 must not ask any speaker")
		return boxapi.Info{}, nil
	}
	if _, got := rig.do(t, http.MethodGet, "?candidates=1", "", ""); got["canPair"] != false || got["block"] != "model" {
		t.Fatalf("got %v", got)
	}
}

func TestPhoneStereoStatusNamesWhatIsInTheWay(t *testing.T) {
	for name, tc := range map[string]struct {
		prep func(*psRig)
		want string
	}{
		"pair": {func(r *psRig) { r.groups[psSelfHost] = psPair(psPartID) }, "pair"},
		"live group": {func(r *psRig) {
			r.s.fetchZoneFn = func(context.Context, string) (boxapi.Zone, error) { return boxapi.Zone{Master: "X"}, nil }
		}, "group"},
		"saved group": {func(r *psRig) {
			_ = r.s.zones.Set(zones.Zone{Master: psSelfID, Permanent: true, Slaves: []zones.Member{{IP: psOther}}})
		}, "saved-group"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newPSRig(t)
			tc.prep(rig)
			if _, got := rig.do(t, http.MethodGet, "", "", ""); got["block"] != tc.want || got["canPair"] != false {
				t.Fatalf("want block %q, got %v", tc.want, got)
			}
			code, _ := rig.do(t, http.MethodPost, "", `{"action":"pair","partner":"`+psPartner+`"}`, "")
			if code != http.StatusConflict || len(rig.formed) != 0 {
				t.Fatalf("the pairing went through anyway: %d, %d forms", code, len(rig.formed))
			}
		})
	}
}

func TestPhoneStereoPairsThroughTheSharedForm(t *testing.T) {
	rig := newPSRig(t)
	code, got := rig.do(t, http.MethodPost, "", `{"action":"pair","partner":"`+psPartner+`","name":" Den "}`, "")
	if code != http.StatusOK || got["ok"] != true || len(rig.formed) != 1 {
		t.Fatalf("got %d %v", code, got)
	}
	f := rig.formed[0]
	if !f.Stereo || f.Name != "Den" || len(f.Slaves) != 1 || f.Slaves[0].IP != psPartner || f.Slaves[0].DeviceID != psPartID || f.Master.DeviceID != psSelfID {
		t.Fatalf("wrong form request: %+v", f)
	}
}

func TestPhoneStereoRefusesThePartner(t *testing.T) {
	for name, tc := range map[string]struct {
		partner string
		prep    func(*psRig)
		code    string
	}{
		"not in the peer list": {"192.168.1.77", nil, "unknown-partner"},
		"public address":       {"203.0.113.7", nil, "unknown-partner"},
		"loopback":             {"127.0.0.1", nil, "unknown-partner"},
		"a name":               {"nas.local", nil, "unknown-partner"},
		"another model":        {psOther, nil, "partner-model"},
		"already paired": {psPartner, func(r *psRig) {
			r.groups[psPartner] = boxapi.Group{ID: "9", Members: []boxapi.ZoneMember{{DeviceID: psPartID}, {DeviceID: "F"}}}
		}, "partner-pair"},
		"silent": {psPartner, func(r *psRig) { delete(r.infos, psPartner) }, "partner-no-answer"},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newPSRig(t)
			if tc.prep != nil {
				tc.prep(rig)
			}
			code, got := rig.do(t, http.MethodPost, "", `{"action":"pair","partner":"`+tc.partner+`"}`, "")
			if code != http.StatusConflict || got["code"] != tc.code || len(rig.formed) != 0 {
				t.Fatalf("want 409 %s and no form, got %d %v (%d forms)", tc.code, code, got, len(rig.formed))
			}
		})
	}
}

// A leftover the firmware itself calls broken does not block a new pair: the
// shared form heals it.
func TestPhoneStereoPairsOverABrokenLeftover(t *testing.T) {
	rig := newPSRig(t)
	g := psPair(psPartID)
	g.Status = "GROUP_ERROR"
	rig.groups[psPartner] = g
	if code, got := rig.do(t, http.MethodPost, "", `{"action":"pair","partner":"`+psPartner+`"}`, ""); code != http.StatusOK {
		t.Fatalf("got %d %v", code, got)
	}
}

// The RIGHT speaker's page asks the LEFT one, which need not know it.
func TestPhoneStereoTakesTheSpeakerWhosePageAsks(t *testing.T) {
	rig := newPSRig(t)
	rig.s.peersFn = func(context.Context) []PeerLink { return nil }
	body := `{"action":"pair","partner":"` + psPartner + `"}`
	if code, _ := rig.do(t, http.MethodPost, "", body, "http://"+psOther+":8888"); code != http.StatusConflict {
		t.Fatalf("a page of a third device paired two others: %d", code)
	}
	if code, _ := rig.do(t, http.MethodPost, "", body, "https://example.org"); code != http.StatusForbidden {
		t.Fatalf("a public page was not refused: %d", code)
	}
	if len(rig.formed) != 0 {
		t.Fatal("a refused request formed a pair")
	}
	if code, got := rig.do(t, http.MethodPost, "", body, "http://"+psPartner+":8888"); code != http.StatusOK || len(rig.formed) != 1 {
		t.Fatalf("got %d %v", code, got)
	}
}

func TestPhoneStereoRunsOnePairingAtATime(t *testing.T) {
	rig := newPSRig(t)
	rig.s.phoneStereoMu.Lock()
	defer rig.s.phoneStereoMu.Unlock()
	if code, got := rig.do(t, http.MethodPost, "", `{"action":"clear"}`, ""); code != http.StatusConflict || got["code"] != "busy" {
		t.Fatalf("got %d %v", code, got)
	}
}

func TestPhoneStereoRecordIsWrittenOnlyWhenBothFirmwaresAgree(t *testing.T) {
	rig := newPSRig(t)
	if code, _ := rig.do(t, http.MethodPost, "", `{"action":"record"}`, ""); code != http.StatusConflict {
		t.Fatalf("a record was written without a pair: %d", code)
	}
	rig.groups[psSelfHost] = psPair(psPartID)
	rig.groups[psPartner] = psPair(psSelfID) // the other one says WE lead
	if code, _ := rig.do(t, http.MethodPost, "", `{"action":"record"}`, ""); code != http.StatusConflict || len(rig.set) != 0 {
		t.Fatalf("a record was written against the other firmware: %d", code)
	}
	rig.groups[psPartner] = psPair(psPartID)
	if code, _ := rig.do(t, http.MethodPost, "", `{"action":"record"}`, "http://"+psPartner+":8888"); code != http.StatusOK || len(rig.set) != 1 {
		t.Fatalf("the confirmed record was not written: %d %v", code, rig.set)
	}
	if doc := rig.set[0]; !strings.Contains(doc, "<masterDeviceId>"+psPartID) || !strings.Contains(doc, "Den") {
		t.Fatalf("wrong record: %s", doc)
	}
}

func TestPhoneStereoClearKeepsALivePair(t *testing.T) {
	rig := newPSRig(t)
	_ = rig.s.zones.Set(zones.Zone{Master: psSelfID, Stereo: true, Slaves: []zones.Member{{IP: psPartner}}})
	rig.groups[psSelfHost] = psPair(psSelfID)
	if code, _ := rig.do(t, http.MethodPost, "", `{"action":"clear"}`, ""); code != http.StatusConflict || rig.clears != 0 {
		t.Fatalf("a live pair lost its record: %d", code)
	}
	rig.groups[psSelfHost] = boxapi.Group{}
	if code, _ := rig.do(t, http.MethodPost, "", `{"action":"clear"}`, ""); code != http.StatusOK || rig.clears != 1 {
		t.Fatalf("the leftover record was kept: %d", code)
	}
	if _, ok := rig.s.zones.Get(); ok {
		t.Error("the pair document is still stored")
	}
}

// Another speaker's page gets through the chain on this path and no other one
// near it; a public page never does.
func TestPhoneStereoPathIsOpenToSpeakerPagesOnly(t *testing.T) {
	hdr := map[string]string{"Origin": "http://192.168.1.11:8888", "Sec-Fetch-Site": "cross-site"}
	if code, ran := guardProbe(t, http.MethodPost, "192.168.1.10:8888", phoneStereoPath, hdr); code != http.StatusOK || !ran {
		t.Fatalf("a speaker page was refused: %d", code)
	}
	if code, ran := guardProbe(t, http.MethodPost, "192.168.1.10:8888", "/api/box/zone", hdr); code != http.StatusForbidden || ran {
		t.Fatalf("/api/box/zone opened up too: %d", code)
	}
	if code, _ := guardProbe(t, http.MethodOptions, "192.168.1.10:8888", phoneStereoPath, map[string]string{"Origin": "https://example.org"}); code != http.StatusForbidden {
		t.Fatalf("a public page passed the preflight: %d", code)
	}
}

// Every language of the page has every text of the card, with its placeholders.
func TestPhoneStereoTextsAreCompleteInEveryLanguage(t *testing.T) {
	page := readIndexHTML(t)
	block := func(name string) map[string]string {
		_, rest, ok := strings.Cut(page, "var "+name+" = {\n")
		if !ok {
			t.Fatalf("%s not found", name)
		}
		rest, _, _ = strings.Cut(rest, "\n};")
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`(?m)^  ([a-z]{2}|'zh-Hant'):\{(.*)$`).FindAllStringSubmatch(rest, -1) {
			out[m[1]] = m[2]
		}
		return out
	}
	texts := func(line string) map[string]string {
		out := map[string]string{}
		for _, m := range regexp.MustCompile(`(stp[A-Za-z]+):"([^"]*)"`).FindAllStringSubmatch(line, -1) {
			out[m[1]] = m[2]
		}
		return out
	}
	got := block("I18NST")
	en := texts(got["en"])
	if len(en) != 21 {
		t.Fatalf("English has %d texts, want 21", len(en))
	}
	for lang := range block("I18N") {
		have := texts(got[lang])
		for key, want := range en {
			v := have[key]
			if v == "" || (lang != "en" && v == want) {
				t.Errorf("%s: %s is missing or English", lang, key)
			}
			for _, ph := range []string{"{{name}}", "{{left}}", "{{right}}"} {
				if strings.Contains(want, ph) != strings.Contains(v, ph) {
					t.Errorf("%s: %s has different placeholders than English: %q", lang, key, v)
				}
			}
			if regexp.MustCompile(`[\x{2013}\x{2014}]| - `).MatchString(v) {
				t.Errorf("%s: %s uses a dash as punctuation", lang, key)
			}
		}
	}
}
