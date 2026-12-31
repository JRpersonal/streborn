// Command inlinecheck fails when an agent binary was not built the way it
// ships: cmd/agent and internal/webui without inlining (AGENT_GCFLAGS in the
// Makefile), which keeps about 410 KB off the speaker's flash.
//
// The go command says nothing when a -gcflags pattern matches no package, so a
// renamed package or a typo would bring the size back unnoticed. This looks for
// one small function of each package that the compiler always inlines when it
// may: only a build without inlining has it as a function of its own. The names
// come from the table Go keeps for stack traces, so a stripped binary will do.
//
//	go run ./cmd/inlinecheck file
package main

import (
	"debug/elf"
	"debug/gosym"
	"errors"
	"fmt"
	"os"
)

// markers are the functions looked for. When one is renamed or removed, put
// another small, plain function of the same package in its place, and check
// that this command fails on an agent built without the flags.
var markers = []string{
	"main.errString",
	"github.com/JRpersonal/streborn/internal/webui.clampInt",
}

// functions returns the names of the functions compiled into an ELF binary.
func functions(path string) (map[string]bool, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	text, tab := f.Section(".text"), f.Section(".gopclntab")
	if text == nil || tab == nil {
		return nil, errors.New("no .text or .gopclntab section: not a Go binary?")
	}
	data, err := tab.Data()
	if err != nil {
		return nil, err
	}
	t, err := gosym.NewTable(nil, gosym.NewLineTable(data, text.Addr))
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool, len(t.Funcs))
	for _, fn := range t.Funcs {
		names[fn.Name] = true
	}
	// Without main.main the table was not read, whatever it holds.
	if !names["main.main"] {
		return nil, fmt.Errorf("main.main is not among the %d functions read", len(names))
	}
	return names, nil
}

func missing(names map[string]bool) []string {
	var out []string
	for _, m := range markers {
		if !names[m] {
			out = append(out, m)
		}
	}
	return out
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: inlinecheck file")
		os.Exit(2)
	}
	names, err := functions(os.Args[1])
	if err != nil {
		fmt.Fprintf(os.Stderr, "inlinecheck: %s: %v\n", os.Args[1], err)
		os.Exit(1)
	}
	if miss := missing(names); len(miss) > 0 {
		fmt.Fprintf(os.Stderr, "inlinecheck: %s: %v not found as functions of their own: the package was built with inlining (check the -gcflags patterns), or the function is gone (see markers in cmd/inlinecheck)\n", os.Args[1], miss)
		os.Exit(1)
	}
	fmt.Printf("%s: built without inlining where it should be\n", os.Args[1])
}
