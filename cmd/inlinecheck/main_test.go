package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

func TestMissing(t *testing.T) {
	names := map[string]bool{"main.main": true, markers[0]: true}
	if got := missing(names); !slices.Equal(got, markers[1:]) {
		t.Errorf("missing = %v, want %v", got, markers[1:])
	}
	names[markers[1]] = true
	if got := missing(names); got != nil {
		t.Errorf("missing = %v, want none", got)
	}
}

func TestFunctionsRefusesWhatIsNoBinary(t *testing.T) {
	if _, err := functions("main.go"); err == nil {
		t.Error("no error for a source file")
	}
}

// The flags are written out in three files. CI runs this command on what the
// two workflows build; this ties the Makefile, which it does not build with, to
// them.
func TestTheFlagsAreTheSameEverywhere(t *testing.T) {
	flag := regexp.MustCompile(`-gcflags=\S+`)
	want := []string{
		"-gcflags=github.com/JRpersonal/streborn/cmd/agent=-l",
		"-gcflags=github.com/JRpersonal/streborn/internal/webui=-l",
	}
	for file, uses := range map[string]int{
		"Makefile":                      1,
		".github/workflows/build.yml":   2, // the test step and the build
		".github/workflows/release.yml": 1,
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for range uses {
			all = append(all, want...)
		}
		if got := flag.FindAllString(string(b), -1); !slices.Equal(got, all) {
			t.Errorf("%s has %q, want %q", file, got, all)
		}
	}
}
