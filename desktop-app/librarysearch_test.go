package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JRpersonal/streborn/dlna"
	"github.com/JRpersonal/streborn/dlna/dlnatest"
)

// #1325: one search across every media server the app knows, merged, each hit
// naming its server, and a server that fails or hangs only drops out of the
// result instead of holding it back.
func TestSearchServersMergesEveryServerAndNamesTheMissingOnes(t *testing.T) {
	old := librarySearchFn
	t.Cleanup(func() { librarySearchFn = old })
	// Written by every server's goroutine at once, so it needs the lock or the
	// race detector flags the test itself.
	var mu sync.Mutex
	var gotField string
	librarySearchFn = func(ctx context.Context, srv dlna.Server, query, field string) serverSearch {
		mu.Lock()
		gotField = field
		mu.Unlock()
		switch srv.FriendlyName {
		case "Zeta NAS":
			// More matches than handed over: the list is not the whole answer.
			return serverSearch{Path: searchPathSearch, Truncated: true, Items: []dlna.Item{
				{ID: "z1", Title: "Tom Sawyer", Class: "object.item.audioItem.musicTrack", StreamURL: "http://192.0.2.2/z1.flac"},
			}}
		case "Alpha NAS":
			return serverSearch{Path: searchPathWalk, Items: []dlna.Item{
				{ID: "a1", Title: "Limelight", Class: "object.item.audioItem.musicTrack", StreamURL: "http://192.0.2.1/a1.flac"},
				{ID: "a2", Title: "cover.jpg", Class: "object.item.imageItem.photo", StreamURL: "http://192.0.2.1/a2.jpg"},
			}}
		case "Sleepy NAS":
			<-ctx.Done()
			return serverSearch{Path: searchPathWalk, Err: ctx.Err()}
		}
		return serverSearch{Path: searchPathWalk, Err: errors.New("connection refused")}
	}
	parent, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	out := searchServers(parent, nil, []dlna.Server{
		{FriendlyName: "Zeta NAS"}, {FriendlyName: "Dead NAS"}, {FriendlyName: "Alpha NAS"}, {FriendlyName: "Sleepy NAS"},
	}, "rush", dlna.SearchArtist)

	if gotField != dlna.SearchArtist {
		t.Errorf("field = %q, want artist passed through", gotField)
	}
	if out.Searched != 4 {
		t.Errorf("searched = %d, want 4", out.Searched)
	}
	if len(out.Items) != 2 || out.Items[0].Title != "Limelight" || out.Items[1].Title != "Tom Sawyer" {
		t.Fatalf("items = %+v, want the two tracks, Alpha's first, the image dropped", out.Items)
	}
	if out.Items[0].Server != "Alpha NAS" || out.Items[1].Server != "Zeta NAS" {
		t.Errorf("servers = %q, %q", out.Items[0].Server, out.Items[1].Server)
	}
	if len(out.Unanswered) != 2 || out.Unanswered[0] != "Dead NAS" || out.Unanswered[1] != "Sleepy NAS" {
		t.Errorf("unanswered = %v, want Dead NAS and Sleepy NAS", out.Unanswered)
	}
	if !out.Partial {
		t.Error("a server with more matches than it handed over must mark the list partial")
	}
}

func TestSearchLibraryIgnoresAnEmptyQuery(t *testing.T) {
	a := &App{}
	out, err := a.SearchLibrary("   ", dlna.SearchAny, "")
	if err != nil || len(out.Items) != 0 || out.Searched != 0 {
		t.Fatalf("got %+v, %v; want nothing asked", out, err)
	}
}

// Discussion #2967: with one server opened in the Library, a hit from another
// server showed up. The search asks only the server it is given; without one
// it asks all of them.
func TestSearchLibraryAsksOnlyTheChosenServer(t *testing.T) {
	old := librarySearchFn
	t.Cleanup(func() { librarySearchFn = old })
	var mu sync.Mutex
	var asked []string
	librarySearchFn = func(_ context.Context, srv dlna.Server, _, _ string) serverSearch {
		mu.Lock()
		asked = append(asked, srv.FriendlyName)
		mu.Unlock()
		return serverSearch{Path: searchPathSearch, Items: []dlna.Item{
			{ID: "1", Title: "Limelight", Class: "object.item.audioItem.musicTrack", StreamURL: "http://192.0.2.1/" + srv.UDN},
		}}
	}
	a := &App{libraryServers: map[string]dlna.Server{
		"uuid:nas":       {UDN: "uuid:nas", FriendlyName: "NAS"},
		"uuid:soundbar":  {UDN: "uuid:soundbar", FriendlyName: "Soundbar"},
		"uuid:media-box": {UDN: "uuid:media-box", FriendlyName: "Media box"},
	}}
	out, err := a.SearchLibrary("limelight", dlna.SearchAny, "uuid:nas")
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0] != "NAS" || out.Searched != 1 || len(out.Items) != 1 || out.Items[0].Server != "NAS" {
		t.Fatalf("asked %v, got %+v; want the NAS only", asked, out)
	}
	asked = nil
	out, err = a.SearchLibrary("limelight", dlna.SearchAny, "")
	if err != nil || len(asked) != 3 || out.Searched != 3 || len(out.Items) != 3 {
		t.Fatalf("asked %v, got %+v, %v; want all three", asked, out, err)
	}
	// A server that is gone is an error, never a silent search of the others.
	asked = nil
	if _, err = a.SearchLibrary("limelight", dlna.SearchAny, "uuid:gone"); err == nil || len(asked) != 0 {
		t.Fatalf("asked %v, err %v; want an error and nothing asked", asked, err)
	}
}

// Discussion #2967: MinimServer searched its whole library and had nothing for
// "Xz"; the walk after it stopped at its read budget, and the app said that
// MinimServer cannot search by itself. Its own empty answer is complete, that
// of any other server is not (the FRITZ!Box quirk of #666).
func TestLibrarySearchOneEmptyMinimServerAnswerIsComplete(t *testing.T) {
	children := map[string]dlnatest.Container{}
	var root dlnatest.Container
	for i := 0; i < librarySearchMaxBrowses+10; i++ {
		id := fmt.Sprintf("c%d", i)
		root.Folders = append(root.Folders, dlnatest.Folder{ID: id, Title: id})
		children[id] = dlnatest.Container{Tracks: []dlnatest.Track{{ID: "t" + id, Title: "Filler", URL: "http://192.0.2.10/" + id}}}
	}
	children["0"] = root
	for _, c := range []struct {
		model      string
		faults     bool
		wideFaults bool
		incomplete bool
	}{
		{"MinimServer", false, false, false},
		{"MinimServer", true, false, true}, // no answer from its Search: the walk is all there is
		{"MinimServer", false, true, true}, // only the title-only retry answered
		{"FRITZ!Box", false, false, true},
	} {
		srv := fakeLibraryServer(t, "server", &dlnatest.FakeCDS{SearchFaults: c.faults, WideSearchFaults: c.wideFaults, Children: children})
		srv.ModelName = c.model
		res := librarySearchOne(context.Background(), srv, "xz", dlna.SearchAny)
		if res.Err != nil || len(res.Items) != 0 || res.Path != searchPathWalk || res.Incomplete != c.incomplete {
			t.Errorf("%+v: got %+v", c, res)
		}
	}
}

func fakeLibraryServer(t *testing.T, name string, f *dlnatest.FakeCDS) dlna.Server {
	t.Helper()
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	return dlna.Server{UDN: "uuid:" + name, FriendlyName: name, CDSControlURL: ts.URL, Address: "192.0.2.10"}
}

// #1705: a Synology NAS and a Windows Media Player share both answered the
// Search action with "UPnP error 501 (Action Failed)". The app found nothing
// and said neither server had answered, while the phone page walked the same
// NAS and found the songs. The app now walks too: the hits come back, the
// server is not listed as unanswered, and the log names the path and the
// Search error.
func TestSearchServersWalksAServerWhoseSearchFaults(t *testing.T) {
	f := &dlnatest.FakeCDS{
		SearchFaults: true,
		Children: map[string]dlnatest.Container{
			"0":     {Folders: []dlnatest.Folder{{ID: "music", Title: "Music"}}},
			"music": {Folders: []dlnatest.Folder{{ID: "album", Title: "Moving Pictures"}}},
			"album": {Tracks: []dlnatest.Track{
				{ID: "t1", Title: "Limelight", Artist: "Rush", Album: "Moving Pictures", URL: "http://192.0.2.10/1.mp3"},
				{ID: "t2", Title: "YYZ", Artist: "Rush", Album: "Moving Pictures", URL: "http://192.0.2.10/2.mp3"},
			}},
		},
	}
	srv := fakeLibraryServer(t, "Synology", f)
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))

	out := searchServers(context.Background(), log, []dlna.Server{srv}, "limelight", dlna.SearchAny)

	if len(out.Unanswered) != 0 {
		t.Fatalf("a server that refuses Search but browses fine was reported unanswered: %v", out.Unanswered)
	}
	if len(out.Items) != 1 || out.Items[0].Title != "Limelight" || out.Items[0].Server != "Synology" {
		t.Fatalf("items = %+v, want Limelight from Synology", out.Items)
	}
	if out.Partial {
		t.Error("a walk that covered the whole tree must not be partial")
	}
	if searches, _ := f.Counts(); searches != 2 {
		t.Errorf("want the widened Search and the title-only retry before the walk, got %d Search calls", searches)
	}
	got := logBuf.String()
	for _, want := range []string{"library search: server answered", "server=Synology", "path=walk", "hits=1",
		"UPnP error 501", "titleOnlyErr="} {
		if !strings.Contains(got, want) {
			t.Errorf("log line misses %q:\n%s", want, got)
		}
	}
}

// A search narrowed to the artist never retries title-only (that would list
// songs whose TITLE matches), and the walk matches the artist alone.
func TestLibrarySearchOneArtistWalkWithoutTitleRetry(t *testing.T) {
	f := &dlnatest.FakeCDS{
		SearchFaults: true,
		Children: map[string]dlnatest.Container{
			"0": {Tracks: []dlnatest.Track{
				{ID: "t1", Title: "Rush Hour", Artist: "Jane Wiedlin", URL: "http://192.0.2.10/1.mp3"},
				{ID: "t2", Title: "Limelight", Artist: "Rush", URL: "http://192.0.2.10/2.mp3"},
			}},
		},
	}
	srv := fakeLibraryServer(t, "WMP", f)
	res := librarySearchOne(context.Background(), srv, "rush", dlna.SearchArtist)
	if res.Err != nil || res.Path != searchPathWalk {
		t.Fatalf("got path=%q err=%v, want a walk", res.Path, res.Err)
	}
	if len(res.Items) != 1 || res.Items[0].Title != "Limelight" {
		t.Fatalf("items = %+v, want only Limelight", res.Items)
	}
	if res.SearchErr == nil || res.TitleOnlyErr != nil {
		t.Errorf("searchErr=%v titleOnlyErr=%v, want only the Search error", res.SearchErr, res.TitleOnlyErr)
	}
	if searches, _ := f.Counts(); searches != 1 {
		t.Errorf("want one Search call and no title-only retry, got %d", searches)
	}
}

// A server that answers Search is used as it is: no walk.
func TestLibrarySearchOneUsesSearchWhenItAnswers(t *testing.T) {
	f := &dlnatest.FakeCDS{SearchHits: []dlnatest.Track{
		{ID: "t1", Title: "Limelight", Artist: "Rush", URL: "http://192.0.2.10/1.mp3"},
	}}
	res := librarySearchOne(context.Background(), fakeLibraryServer(t, "NAS", f), "limelight", dlna.SearchAny)
	if res.Path != searchPathSearch || len(res.Items) != 1 || res.Err != nil {
		t.Fatalf("got %+v, want the Search answer", res)
	}
	if _, browses := f.Counts(); browses != 0 {
		t.Errorf("the tree was walked although Search answered: %d browses", browses)
	}
}

// A 200 with zero hits is not proof of absence (the FRITZ!Box quirk): the walk
// runs and finds the track.
func TestLibrarySearchOneWalksWhenSearchFindsNothing(t *testing.T) {
	f := &dlnatest.FakeCDS{Children: map[string]dlnatest.Container{
		"0": {Tracks: []dlnatest.Track{{ID: "t1", Title: "Fly FRITZ!", URL: "http://192.0.2.10/1.mp3"}}},
	}}
	res := librarySearchOne(context.Background(), fakeLibraryServer(t, "FRITZ", f), "fly fritz!", dlna.SearchAny)
	if res.Path != searchPathWalk || len(res.Items) != 1 {
		t.Fatalf("got %+v, want the walk to find the track", res)
	}
}

// A speaker's music stick searches its own folders (discussion #1136): no hits
// from it is the whole answer, so neither the title-only retry nor the walk
// runs, and the speaker is not made to read every folder over SOAP again.
func TestLibrarySearchOneTrustsTheStickWhenItFindsNothing(t *testing.T) {
	f := &dlnatest.FakeCDS{Children: map[string]dlnatest.Container{
		"0": {Tracks: []dlnatest.Track{{ID: "t1", Title: "elsewhere", URL: "http://192.0.2.10/usb/file/elsewhere.mp3"}}},
	}}
	srv := fakeLibraryServer(t, "str-usb-aabbccddeeff", f)
	res := librarySearchOne(context.Background(), srv, "beatles", dlna.SearchAny)
	if res.Path != searchPathSearch || len(res.Items) != 0 || res.Err != nil || res.Incomplete {
		t.Fatalf("got %+v, want the stick's empty answer as it is", res)
	}
	if searches, browses := f.Counts(); searches != 1 || browses != 0 {
		t.Errorf("searches %d, browses %d: want one Search and no walk", searches, browses)
	}
	// An agent from before the stick's Search refuses it, and is walked.
	old := fakeLibraryServer(t, "str-usb-112233445566", &dlnatest.FakeCDS{SearchFaults: true, Children: map[string]dlnatest.Container{
		"0": {Tracks: []dlnatest.Track{{ID: "t1", Title: "Beatles song", URL: "http://192.0.2.10/usb/file/b.mp3"}}},
	}})
	if res := librarySearchOne(context.Background(), old, "beatles", dlna.SearchAny); res.Path != searchPathWalk || len(res.Items) != 1 {
		t.Fatalf("old agent: %+v", res)
	}
}

// Only a server whose root cannot be read is unanswered, and the log says why.
func TestSearchServersUnansweredOnlyWhenTheRootCannotBeRead(t *testing.T) {
	srv := fakeLibraryServer(t, "Broken", &dlnatest.FakeCDS{SearchFaults: true, BrowseFaults: true})
	var logBuf bytes.Buffer
	out := searchServers(context.Background(), slog.New(slog.NewTextHandler(&logBuf, nil)),
		[]dlna.Server{srv}, "anything", dlna.SearchAny)
	if len(out.Unanswered) != 1 || out.Unanswered[0] != "Broken" {
		t.Fatalf("unanswered = %v, want Broken", out.Unanswered)
	}
	got := logBuf.String()
	for _, want := range []string{"library search: server could not be searched", "server=Broken", "err=", "readErrors="} {
		if !strings.Contains(got, want) {
			t.Errorf("log line misses %q:\n%s", want, got)
		}
	}
}

// A walk the per-server deadline cuts short after the root was read is a
// partial answer, not an unanswered server.
func TestLibrarySearchOneDeadlineAfterRootIsPartial(t *testing.T) {
	f := &dlnatest.FakeCDS{SearchFaults: true, Children: map[string]dlnatest.Container{
		"0": {Folders: []dlnatest.Folder{{ID: "a", Title: "A"}}},
	}}
	// The root answers; every container below it hangs until the caller gives
	// up, a NAS too slow for the time a search has.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(r.Header.Get("SOAPACTION"), "#Browse") && !strings.Contains(string(body), "<ObjectID>0</ObjectID>") {
			<-r.Context().Done()
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	srv := dlna.Server{FriendlyName: "Slow", CDSControlURL: ts.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	res := librarySearchOne(ctx, srv, "zzz", dlna.SearchAny)
	if res.Err != nil {
		t.Fatalf("a server whose root answered was reported unanswered: %v", res.Err)
	}
	if !res.Incomplete || res.Truncated {
		t.Errorf("a walk cut short by the deadline is incomplete, not a server with too many hits: %+v", res)
	}
}

// #1705, 2026-11-21: Windows Media Player's share never answered the Search
// action, the walk's first folder read then queued behind the abandoned query
// and timed out, and the PC was reported as not answering although browsing
// it worked. A server whose Search ran out of time without an answer is
// walked straight away on the next search, and finds the track.
func TestLibrarySearchWalksAServerWhoseSearchHungBefore(t *testing.T) {
	old := librarySearchActionBudget
	librarySearchActionBudget = 200 * time.Millisecond
	t.Cleanup(func() { librarySearchActionBudget = old })

	f := &dlnatest.FakeCDS{Children: map[string]dlnatest.Container{
		"0": {Tracks: []dlnatest.Track{{ID: "t1", Title: "I Can't Stand The Rain", Artist: "Tina Turner", Album: "Private Dancer", URL: "http://192.0.2.10/1.mp3"}}},
	}}
	searches := 0
	var mu sync.Mutex
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("SOAPACTION"), "#Search") {
			mu.Lock()
			searches++
			mu.Unlock()
			// Never answers, like the WMP share; released at cleanup so the
			// test server can close.
			select {
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(release) }) // runs before ts.Close
	srv := dlna.Server{UDN: "uuid:wmp-hangs-" + t.Name(), FriendlyName: "PCMusic", CDSControlURL: ts.URL}
	t.Cleanup(func() { searchHungServers.Delete(srv.UDN) })

	first := librarySearchOne(context.Background(), srv, "rain", dlna.SearchAny)
	if !errors.Is(first.SearchErr, context.DeadlineExceeded) {
		t.Fatalf("first search: SearchErr = %v, want the action's deadline", first.SearchErr)
	}
	if !searchHungBefore(srv) {
		t.Fatal("a Search that ran out of time was not remembered")
	}
	second := librarySearchOne(context.Background(), srv, "rain", dlna.SearchAny)
	if second.SearchErr != errSearchHungBefore || second.Path != searchPathWalk {
		t.Fatalf("second search did not go straight to the walk: path=%s err=%v", second.Path, second.SearchErr)
	}
	if len(second.Items) != 1 {
		t.Fatalf("the walk found %d items, want the one track", len(second.Items))
	}
	mu.Lock()
	defer mu.Unlock()
	if searches != 1 {
		t.Errorf("the Search action was asked %d times, want once (no title-only retry behind a hung query, none on the second search)", searches)
	}
}
