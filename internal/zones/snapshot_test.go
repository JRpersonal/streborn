package zones

import (
	"path/filepath"
	"testing"
)

// Restore puts back both records, on disk as well.
func TestRestorePutsBothRecordsBack(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "zones.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	empty := s.Snapshot()
	set := func(master string, permanent bool) {
		t.Helper()
		if err := s.Set(Zone{Master: master, Permanent: permanent}); err != nil {
			t.Fatal(err)
		}
	}
	set("PERM", true)
	set("TEMP", false)
	before := s.Snapshot()
	set("OTHER", true)
	if err := s.Restore(before); err != nil {
		t.Fatal(err)
	}
	for name, st := range map[string]*Store{"memory": s, "disk": reload(t, path)} {
		z, _ := st.Get()
		standing, _ := st.Standing()
		if z.Master != "TEMP" || standing.Master != "PERM" {
			t.Errorf("%s: %q in front of %q, want TEMP in front of PERM", name, z.Master, standing.Master)
		}
	}
	if err := s.Restore(empty); err != nil {
		t.Fatal(err)
	}
	if _, ok := reload(t, path).Get(); ok {
		t.Error("an empty snapshot did not empty the store")
	}
}

func reload(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
