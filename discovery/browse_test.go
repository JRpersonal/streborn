package discovery

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/grandcat/zeroconf"
)

// stubBrowseService replaces browseService for the test: it records every
// service type a browse asks for, hands back one entry named after the service
// and closes the channel the way zeroconf does when its context ends.
func stubBrowseService(t *testing.T) func() []string {
	t.Helper()
	var (
		mu    sync.Mutex
		asked []string
	)
	orig := browseService
	browseService = func(_ context.Context, _ *slog.Logger, svc string, entries chan<- *zeroconf.ServiceEntry) error {
		mu.Lock()
		asked = append(asked, svc)
		mu.Unlock()
		e := zeroconf.NewServiceEntry("box "+svc, svc, Domain)
		e.HostName = "host-" + svc
		go func() {
			entries <- e
			close(entries)
		}()
		return nil
	}
	t.Cleanup(func() { browseService = orig })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

func drainKinds(t *testing.T, ch <-chan Instance) map[string]Kind {
	t.Helper()
	got := map[string]Kind{}
	for inst := range ch {
		got[inst.Name] = inst.Kind
	}
	return got
}

// The background peer search on every speaker must not query the stock Bose
// service types: the firmware on every SoundTouch on the network answers them.
func TestBrowseSTRQueriesOnlySTRServiceTypes(t *testing.T) {
	asked := stubBrowseService(t)

	ch, err := BrowseSTR(context.Background(), nil)
	if err != nil {
		t.Fatalf("BrowseSTR: %v", err)
	}
	kinds := drainKinds(t, ch)

	want := []string{"_streborn._tcp", "_soundtouchstick._tcp"}
	if got := asked(); !slices.Equal(got, want) {
		t.Fatalf("BrowseSTR queried %v, want exactly %v", got, want)
	}
	for _, stock := range stockServiceTypes() {
		if slices.Contains(asked(), stock) {
			t.Errorf("BrowseSTR queried stock service type %q", stock)
		}
	}
	if len(kinds) != 2 {
		t.Fatalf("BrowseSTR returned %d instances, want 2: %v", len(kinds), kinds)
	}
	for name, kind := range kinds {
		if kind != KindSTR {
			t.Errorf("BrowseSTR returned %q as %q, want %q", name, kind, KindSTR)
		}
	}
}

// The full browse the desktop app relies on keeps asking for every STR and
// every stock spelling, and reports stock answers as KindStock.
func TestBrowseQueriesSTRAndStockServiceTypes(t *testing.T) {
	asked := stubBrowseService(t)

	ch, err := Browse(context.Background(), nil)
	if err != nil {
		t.Fatalf("Browse: %v", err)
	}
	kinds := drainKinds(t, ch)

	want := []string{"_streborn._tcp", "_soundtouchstick._tcp", "_soundtouch._tcp", "_bose-soundtouch._tcp"}
	if got := asked(); !slices.Equal(got, want) {
		t.Fatalf("Browse queried %v, want %v", got, want)
	}
	wantKinds := map[string]Kind{
		"box _streborn._tcp":        KindSTR,
		"box _soundtouchstick._tcp": KindSTR,
		"box _soundtouch._tcp":      KindStock,
		"box _bose-soundtouch._tcp": KindStock,
	}
	for name, k := range wantKinds {
		if kinds[name] != k {
			t.Errorf("Browse returned %q as %q, want %q (all: %v)", name, kinds[name], k, kinds)
		}
	}
}
