package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// network is where the speakers really are: address to id. It stands in for
// asking a speaker who it is, and counts the refreshes.
type network struct {
	ids       map[string]string // "id" or "id other-id"
	nameless  map[string]bool   // answers, but gives no id
	mu        sync.Mutex
	asked     map[string]int
	refreshes int
	after     []BoxInfo // the list after a refresh
}

func (n *network) deps(h *restoreHarness) restoreDeps {
	n.asked = map[string]int{}
	d := h.deps()
	d.ask = func(b BoxInfo) whoAnswer {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.asked[b.Host]++
		return whoAnswer{ids: appendIDs(nil, strings.Split(n.ids[b.Host], " ")...), answered: n.ids[b.Host] != "" || n.nameless[b.Host], pi: b.PiSpeaker}
	}
	d.refresh = func() []BoxInfo { n.refreshes++; return n.after }
	return d
}

// knownHousehold is household with the firmware's id, as a probe fills it in.
func knownHousehold() []BoxInfo {
	hh := household()
	for i := range hh {
		hh[i].BoxDeviceID = hh[i].DeviceID
	}
	return hh
}

func swapped(hh []BoxInfo) []BoxInfo {
	out := append([]BoxInfo{}, hh...)
	out[0].Host, out[1].Host = hh[1].Host, hh[0].Host
	return out
}

func twoSpeakerBackup() backupFile {
	return backupFile{Speakers: []backupSpeaker{
		{Name: "Küche", DeviceID: idKitchen, Presets: []Preset{{Slot: 1, Name: "Kitchen key"}}},
		{Name: "Schlafzimmer", DeviceID: idBedroom, Presets: []Preset{{Slot: 1, Name: "Bedroom key"}}},
	}}
}

func ownRows() []restoreRow {
	return []restoreRow{
		{Index: 0, Host: "192.0.2.10", DeviceID: idKitchen, Presets: true},
		{Index: 1, Host: "192.0.2.11", DeviceID: idBedroom, Presets: true},
	}
}

func writtenNames(h *restoreHarness) map[string]string {
	out := map[string]string{}
	for host, ps := range h.written {
		for _, p := range ps {
			out[host] += p.Name
		}
	}
	return out
}

// The router handed out new addresses while the restore dialog was open, and
// the two speakers swapped theirs: each one's keys went onto the other.
func TestARestoreFollowsTwoSpeakersThatSwappedAddresses(t *testing.T) {
	want := map[string]string{"192.0.2.11": "Kitchen key", "192.0.2.10": "Bedroom key"}
	really := map[string]string{"192.0.2.10": idBedroom, "192.0.2.11": idKitchen}
	for name, c := range map[string]struct {
		boxes     []BoxInfo
		refreshes int
	}{
		"the list knows":        {swapped(knownHousehold()), 0},
		"the list is old still": {knownHousehold(), 1},
	} {
		h := &restoreHarness{}
		n := &network{ids: really, after: swapped(knownHousehold())}
		res := restoreBackup(twoSpeakerBackup(), ownRows(), c.boxes, n.deps(h))
		if got := writtenNames(h); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: written %v, want %v", name, got, want)
		}
		if len(res) != 2 || res[0].Error != "" || res[1].Error != "" || res[0].Transfer || res[1].Transfer {
			t.Errorf("%s: result %+v", name, res)
		}
		if n.refreshes != c.refreshes {
			t.Errorf("%s: %d refreshes, want %d", name, n.refreshes, c.refreshes)
		}
	}
}

// The chosen speaker is gone and another one has its address: nothing is
// written, and the result says so.
func TestARestoreWritesNothingWhenAnotherSpeakerHasTheAddress(t *testing.T) {
	for name, c := range map[string]struct {
		ids  map[string]string
		want string
	}{
		"another speaker":    {map[string]string{"192.0.2.10": idNew}, restoreNotFound},
		"it does not answer": {map[string]string{}, restoreOffline},
	} {
		h := &restoreHarness{}
		n := &network{ids: c.ids, after: knownHousehold()}
		res := restoreBackup(twoSpeakerBackup(), ownRows()[:1], knownHousehold(), n.deps(h))
		if len(res) != 1 || res[0].Error != c.want || res[0].Target != "Küche" || len(h.written) != 0 {
			t.Errorf("%s: result %+v, written %v", name, res, h.written)
		}
	}
	// It is not on the list at all any more, and its address is another's.
	h := &restoreHarness{}
	n := &network{ids: map[string]string{"192.0.2.10": idBedroom}}
	n.after = []BoxInfo{{Host: "192.0.2.10", DeviceID: idBedroom, BoxDeviceID: idBedroom, FriendlyName: "Schlafzimmer"}}
	res := restoreBackup(twoSpeakerBackup(), ownRows()[:1], n.after, n.deps(h))
	if len(res) != 1 || res[0].Error != restoreNotFound || len(h.written) != 0 {
		t.Errorf("gone: result %+v, written %v", res, h.written)
	}
}

func TestADeliberateTransferOntoAnotherSpeakerStillWorks(t *testing.T) {
	h := &restoreHarness{}
	n := &network{ids: map[string]string{"192.0.2.10": idKitchen, "192.0.2.11": idBedroom}}
	row := []restoreRow{{Index: 0, Host: "192.0.2.11", DeviceID: idBedroom, Presets: true}}
	res := restoreBackup(twoSpeakerBackup(), row, knownHousehold(), n.deps(h))
	if len(res) != 1 || res[0].Error != "" || !res[0].Transfer || n.refreshes != 0 ||
		!reflect.DeepEqual(writtenNames(h), map[string]string{"192.0.2.11": "Kitchen key"}) {
		t.Fatalf("result %+v, written %v", res, h.written)
	}
}

// A speaker that has no id, or whose agent gives none, and what it takes to
// write to one that is on the list with an id.
func TestARestoreOntoASpeakerThatGivesNoID(t *testing.T) {
	at := func(b BoxInfo) BoxInfo { b.Host = "192.0.2.10"; return b }
	for name, c := range map[string]struct {
		box  BoxInfo
		row  string
		ids  string
		want string
	}{
		"never had an id":         {at(BoxInfo{FriendlyName: "Küche"}), "", "", ""},
		"the Raspberry Pi":        {at(BoxInfo{DeviceID: idKitchen, PiSpeaker: true}), idKitchen, "", ""},
		"only the agent's on it":  {at(BoxInfo{DeviceID: idKitchen}), idKitchen, "", restoreNoAnswer},
		"two ids, one confirmed":  {at(BoxInfo{DeviceID: idKitchen, BoxDeviceID: idNew}), idKitchen, strings.ToLower(idNew), restoreNoAnswer},
		"two ids, both confirmed": {at(BoxInfo{DeviceID: idKitchen, BoxDeviceID: idNew}), idKitchen, idNew + " " + idKitchen, ""},
	} {
		h := &restoreHarness{}
		n := &network{ids: map[string]string{"192.0.2.10": c.ids}, nameless: map[string]bool{"192.0.2.10": true}, after: []BoxInfo{c.box}}
		res := restoreBackup(twoSpeakerBackup(), []restoreRow{{Host: "192.0.2.10", DeviceID: c.row, Presets: true}}, []BoxInfo{c.box}, n.deps(h))
		if len(res) != 1 || res[0].Error != c.want || (len(h.written) > 0) != (c.want == "") {
			t.Errorf("%s: result %+v, want error %q", name, res, c.want)
		}
	}
}

// A stale announcement and a live answer at one address made a record with the
// ids of two speakers. The bedroom speaker lives there, and must not get the
// kitchen's keys, while the bedroom's own row still works.
func TestARestoreDoesNotTrustARecordThatMixesTwoSpeakers(t *testing.T) {
	old := readSpeakerID
	readSpeakerID = func(context.Context, string) string { return idBedroom }
	t.Cleanup(func() { readSpeakerID = old })
	for name, c := range map[string]struct {
		version map[string]string
		row     string
		want    string
	}{
		"the agent says who it is": {map[string]string{"version": "1.2.3", "deviceID": idBedroom}, idKitchen, restoreNotFound},
		"an agent with both ids":   {map[string]string{"version": "1.2.3", "deviceID": idNew, "boxDeviceID": idBedroom}, idKitchen, restoreNotFound},
		"an old agent":             {map[string]string{"version": "0.9.0"}, idKitchen, restoreNoAnswer},
		"the speaker itself":       {map[string]string{"version": "0.9.0"}, idBedroom, ""},
	} {
		box := answeringSpeaker(t, c.version)
		box.DeviceID, box.BoxDeviceID = idKitchen, idBedroom
		a := fastTestApp()
		h := &restoreHarness{}
		d := h.deps()
		d.ask = a.askWhoItIs
		d.refresh = func() []BoxInfo { return []BoxInfo{box} }
		row := restoreRow{Host: box.Host, DeviceID: c.row, Presets: true}
		if c.row == idBedroom {
			row.Index = 1
		}
		res := restoreBackup(twoSpeakerBackup(), []restoreRow{row}, []BoxInfo{box}, d)
		if len(res) != 1 || res[0].Error != c.want || (len(h.written) > 0) != (c.want == "") {
			t.Errorf("%s: result %+v, written %v; want error %q", name, res, h.written, c.want)
		}
	}
	// What is written by id names the speaker that is there.
	box := BoxInfo{Host: "192.0.2.10", DeviceID: idKitchen, BoxDeviceID: idBedroom}
	got, _, why := restoreTarget(restoreRow{Host: box.Host, DeviceID: idBedroom}, []BoxInfo{box},
		&whoMemo{got: map[string]whoEntry{}, ask: func(BoxInfo) whoAnswer { return whoAnswer{ids: []string{idBedroom}, answered: true} }})
	if why != "" || got.DeviceID != idBedroom {
		t.Errorf("target %+v, %q", got, why)
	}
}

// One speaker on the list with two addresses, picked for two rows under its
// two ids: the second must not undo the first.
func TestASpeakerListedTwiceIsWrittenOnce(t *testing.T) {
	h := &restoreHarness{}
	both := idBedroom + " " + idNew
	n := &network{ids: map[string]string{"192.0.2.10": both, "192.0.2.11": both}}
	n.after = []BoxInfo{{Host: "192.0.2.10", DeviceID: idBedroom}, {Host: "192.0.2.11", DeviceID: idNew}}
	rows := []restoreRow{{Index: 0, Host: "192.0.2.10", DeviceID: idBedroom, Presets: true}, {Index: 1, Host: "192.0.2.11", DeviceID: idNew, Presets: true}}
	res := restoreBackup(twoSpeakerBackup(), rows, n.after, n.deps(h))
	if len(res) != 2 || res[0].Error != "" || res[1].Error != restoreNotFound || !reflect.DeepEqual(writtenNames(h), map[string]string{"192.0.2.10": "Kitchen key"}) {
		t.Fatalf("result %+v, written %v", res, h.written)
	}
}

// However many speakers are silent, the restore waits for them together: once
// before and once after the refresh. A tenth of the real times, so the bound of
// 2 s stands for 20 s.
func TestSilentSpeakersDoNotAddUpInARestore(t *testing.T) {
	if restoreAskBudget != 3*time.Second {
		t.Fatalf("the budget for one answer is %v; this test scales 3 s", restoreAskBudget)
	}
	oldID := readSpeakerID
	readSpeakerID = func(ctx context.Context, _ string) string { <-ctx.Done(); return "" }
	oldFresh := restoreAnswerFresh
	restoreAskBudget = 300 * time.Millisecond
	restoreAnswerFresh = 0 // a silent speaker is remembered however long ago it was asked
	t.Cleanup(func() { readSpeakerID, restoreAskBudget, restoreAnswerFresh = oldID, 3*time.Second, oldFresh })
	for _, silent := range []int{3, 6} {
		var doc backupFile
		var boxes []BoxInfo
		var rows []restoreRow
		for i := range silent {
			// It takes the connection and never answers.
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = l.Close() })
			id := fmt.Sprintf("AABBCCDDEE%02d", 20+i)
			boxes = append(boxes, BoxInfo{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, DeviceID: id, BoxDeviceID: id})
			doc.Speakers = append(doc.Speakers, backupSpeaker{DeviceID: id, Presets: []Preset{{Slot: 1, Name: "key"}}})
			rows = append(rows, restoreRow{Index: i, Host: "127.0.0.1", DeviceID: id, Presets: true})
		}
		a := fastTestApp()
		h := &restoreHarness{}
		d := h.deps()
		d.ask = a.askWhoItIs
		d.refresh = func() []BoxInfo { time.Sleep(600 * time.Millisecond); return boxes }
		start := time.Now()
		res := restoreBackup(doc, rows, boxes, d)
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%d silent speakers: the restore took %v", silent, took)
		}
		for _, r := range res {
			if r.Error != restoreOffline {
				t.Errorf("%d silent speakers: %+v", silent, r)
			}
		}
		if len(res) != silent || len(h.written) != 0 {
			t.Errorf("%d silent speakers: %d results, written %v", silent, len(res), h.written)
		}
	}
}

// An answer is good for a moment only: a speaker written after the others is
// asked again, since the addresses may have changed meanwhile.
func TestAnOldAnswerIsAskedForAgain(t *testing.T) {
	old := restoreAnswerFresh
	t.Cleanup(func() { restoreAnswerFresh = old })
	for name, c := range map[string]struct {
		fresh time.Duration
		want  string
	}{"old": {0, restoreNotFound}, "fresh": {time.Hour, ""}} {
		restoreAnswerFresh = c.fresh
		h := &restoreHarness{}
		n := &network{ids: map[string]string{"192.0.2.10": idKitchen, "192.0.2.11": idBedroom}, after: knownHousehold()}
		d := n.deps(h)
		write := d.writePresets
		d.writePresets = func(b BoxInfo, ps []Preset) (int, error) {
			n.ids["192.0.2.11"] = idNew // another speaker has the address now
			return write(b, ps)
		}
		res := restoreBackup(twoSpeakerBackup(), ownRows(), knownHousehold(), d)
		if len(res) != 2 || res[0].Error != "" || res[1].Error != c.want {
			t.Errorf("%s: result %+v", name, res)
		}
	}
}

// One row goes by an address, the other's speaker turned up there: the second
// must not undo the first.
func TestTwoRowsNeverEndOnOneSpeaker(t *testing.T) {
	h := &restoreHarness{}
	n := &network{ids: map[string]string{"192.0.2.10": idBedroom}}
	n.after = []BoxInfo{{Host: "192.0.2.10", DeviceID: idBedroom, BoxDeviceID: idBedroom}}
	rows := []restoreRow{{Index: 0, Host: "192.0.2.10", Presets: true}, {Index: 1, Host: "192.0.2.11", DeviceID: idBedroom, Presets: true}}
	res := restoreBackup(twoSpeakerBackup(), rows, n.after, n.deps(h))
	if len(res) != 2 || res[1].Error != restoreNotFound || writtenNames(h)["192.0.2.10"] != "Kitchen key" {
		t.Fatalf("result %+v, written %v", res, h.written)
	}
}

// The whole way through the app, from the opened file to the keys on the
// speakers, with a list that is still the one from before the swap.
func TestTheAppRestoresOntoTheChosenSpeakerAfterASwap(t *testing.T) {
	isolateConfigDir(t)
	ownJournal(t)
	var mu sync.Mutex
	written := map[string]string{} // speaker id to the names of its keys
	speaker := func(host, id, name string) BoxInfo {
		l, err := net.Listen("tcp", host+":0")
		if err != nil {
			t.Skipf("this system has no address %s: %v", host, err)
		}
		srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut || !strings.HasPrefix(r.URL.Path, presetAPIPath+"/") {
				http.NotFound(w, r)
				return
			}
			var p Preset
			_ = json.NewDecoder(r.Body).Decode(&p)
			mu.Lock()
			written[id] += p.Name
			mu.Unlock()
		})}
		go func() { _ = srv.Serve(l) }()
		t.Cleanup(func() { _ = srv.Close() })
		return BoxInfo{Host: host, Port: l.Addr().(*net.TCPAddr).Port, PortVerified: true, Kind: "str",
			DeviceID: id, BoxDeviceID: id, FriendlyName: name, Model: "SoundTouch 10", SerialNumber: "serial-" + id}
	}
	// Where they are now: the kitchen speaker at .3, the bedroom one at .2.
	kitchen := speaker("127.0.0.3", idKitchen, "Küche")
	bedroom := speaker("127.0.0.2", idBedroom, "Schlafzimmer")
	at := map[string]BoxInfo{kitchen.Host: kitchen, bedroom.Host: bedroom}
	old := readSpeakerID
	readSpeakerID = func(_ context.Context, host string) string { return at[host].DeviceID }
	t.Cleanup(func() { readSpeakerID = old })

	a := fastTestApp()
	a.peerCatchupAt = time.Now()
	a.portOpenFn = func(string, int, int) bool { return false }
	a.probeSTRFn = func(_ context.Context, host string) (BoxInfo, bool) { b, ok := at[host]; return b, ok }
	oldKitchen, oldBedroom := kitchen, bedroom
	oldKitchen.Host, oldKitchen.Port = bedroom.Host, bedroom.Port
	oldBedroom.Host, oldBedroom.Port = kitchen.Host, kitchen.Port
	a.discCache = map[string]discEntry{
		oldKitchen.Host: {box: oldKitchen, seen: time.Now()},
		oldBedroom.Host: {box: oldBedroom, seen: time.Now()},
	}

	blob, _ := json.Marshal(func() backupFile {
		d := twoSpeakerBackup()
		d.Kind, d.Version = backupKind, backupVersion
		return d
	}())
	path := filepath.Join(t.TempDir(), "backup.json")
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.openBackupFile(path); err != nil {
		t.Fatal(err)
	}
	res, err := a.RestoreBackup(fmt.Sprintf(`[{"index":0,"host":%q,"deviceId":%q,"presets":true},{"index":1,"host":%q,"deviceId":%q,"presets":true}]`,
		oldKitchen.Host, idKitchen, oldBedroom.Host, idBedroom))
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := map[string]string{idKitchen: "Kitchen key", idBedroom: "Bedroom key"}; !reflect.DeepEqual(written, want) {
		t.Fatalf("written %v, want %v; result %+v", written, want, res)
	}
}

// Opening a backup asks the speakers again as well: a running speaker with an
// old mark is offered as a target like any other.
func TestOpeningABackupDoesNotCallARunningSpeakerOffline(t *testing.T) {
	box, _ := runningSpeaker(t)
	a, _ := appKnowing(t, offEntry(), box, true)
	path := filepath.Join(t.TempDir(), "backup.json")
	blob, _ := json.Marshal(backupFile{Kind: backupKind, Version: backupVersion})
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	preview, err := a.openBackupFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if v := preview["boxes"].([]backupBoxView); len(v) != 1 || v[0].Offline {
		t.Fatalf("targets %+v", v)
	}
}

// answeringSpeaker is an agent that answers /api/agent/version with v, on the
// one address a test may use, and a record of it.
func answeringSpeaker(t *testing.T, v map[string]string) BoxInfo {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/agent/version" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(srv.Close)
	host, port := hostPort(t, srv)
	return BoxInfo{Host: host, Port: port, PortVerified: true, Kind: "str", DeviceID: idKitchen, BoxDeviceID: idKitchen, FriendlyName: "Küche"}
}

func hostPort(t *testing.T, srv *httptest.Server) (string, int) {
	t.Helper()
	addr := srv.Listener.Addr().(*net.TCPAddr)
	return addr.IP.String(), addr.Port
}

// The firmware's /info hangs on a speaker that is on: the agent says which one
// it is, and an agent too old for that is not called offline.
func TestARestoreAsksTheAgentWhenTheFirmwareIsSilent(t *testing.T) {
	old := readSpeakerID
	readSpeakerID = func(context.Context, string) string { return "" }
	t.Cleanup(func() { readSpeakerID = old })
	for name, c := range map[string]struct {
		version map[string]string
		want    string
	}{
		"the right one":   {map[string]string{"version": "1.2.3", "deviceID": idKitchen}, ""},
		"its firmware id": {map[string]string{"version": "1.2.3", "deviceID": idNew, "boxDeviceID": idKitchen}, ""},
		"another speaker": {map[string]string{"version": "1.2.3", "deviceID": idBedroom}, restoreNotFound},
		"an old agent":    {map[string]string{"version": "0.9.0"}, restoreNoAnswer},
		"nothing answers": {nil, restoreOffline},
	} {
		box := answeringSpeaker(t, c.version)
		if c.version == nil {
			srv := httptest.NewServer(nil)
			box.Host, box.Port = hostPort(t, srv)
			srv.Close()
		}
		a := fastTestApp()
		a.discCache = map[string]discEntry{}
		h := &restoreHarness{}
		d := h.deps()
		d.ask = a.askWhoItIs
		d.refresh = func() []BoxInfo { return []BoxInfo{box} }
		res := restoreBackup(twoSpeakerBackup(), []restoreRow{{Host: box.Host, DeviceID: idKitchen, Presets: true}}, []BoxInfo{box}, d)
		if len(res) != 1 || res[0].Error != c.want || (len(h.written) > 0) != (c.want == "") {
			t.Errorf("%s: result %+v, written %v; want error %q", name, res, h.written, c.want)
		}
	}
}

// A speaker with two network chips has two ids, and the list, the dialog and
// its firmware may each know another one.
func TestARestoreTakesEitherIDOfATwoChipSpeaker(t *testing.T) {
	old := readSpeakerID
	readSpeakerID = func(context.Context, string) string { return idKitchen } // the firmware's
	t.Cleanup(func() { readSpeakerID = old })
	for name, c := range map[string]struct{ record, row string }{
		"the list has the agent's id":     {idNew, idNew},
		"only the dialog has the agent's": {idKitchen, idNew},
		"only the list has the agent's":   {idNew, idKitchen},
	} {
		box := answeringSpeaker(t, map[string]string{"version": "1.2.3", "deviceID": idNew, "boxDeviceID": idKitchen})
		box.DeviceID, box.BoxDeviceID = c.record, ""
		a := fastTestApp()
		h := &restoreHarness{}
		d := h.deps()
		d.ask = a.askWhoItIs
		d.refresh = func() []BoxInfo { return []BoxInfo{box} }
		res := restoreBackup(twoSpeakerBackup(), []restoreRow{{Host: box.Host, DeviceID: c.row, Presets: true}}, []BoxInfo{box}, d)
		if len(res) != 1 || res[0].Error != "" || res[0].PresetsWritten != 1 || res[0].Transfer {
			t.Errorf("%s: result %+v", name, res)
		}
	}
}

// It moved, and nothing answers at its old address: it is looked for once more
// before it is called offline.
func TestARestoreLooksAgainForASpeakerWhoseOldAddressIsSilent(t *testing.T) {
	moved := knownHousehold()[:1]
	moved[0].Host = "192.0.2.77"
	for name, offline := range map[string]bool{"silent": false, "marked off": true} {
		boxes := knownHousehold()[:1]
		boxes[0].Offline = offline
		h := &restoreHarness{}
		n := &network{ids: map[string]string{"192.0.2.77": idKitchen}, after: moved}
		res := restoreBackup(twoSpeakerBackup(), ownRows()[:1], boxes, n.deps(h))
		if len(res) != 1 || res[0].Error != "" || n.refreshes != 1 || writtenNames(h)["192.0.2.77"] != "Kitchen key" {
			t.Errorf("%s: result %+v, written %v, %d refreshes", name, res, h.written, n.refreshes)
		}
	}
	// The list holds both sightings: the one that answers is taken at once.
	h := &restoreHarness{}
	n := &network{ids: map[string]string{"192.0.2.77": idKitchen}}
	res := restoreBackup(twoSpeakerBackup(), ownRows()[:1], append(knownHousehold()[:1], moved...), n.deps(h))
	if len(res) != 1 || res[0].Error != "" || n.refreshes != 0 {
		t.Errorf("both sightings: result %+v, %d refreshes", res, n.refreshes)
	}
}
