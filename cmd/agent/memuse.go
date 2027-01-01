// Where the speaker's memory went, for the next diagnostic file.
//
// The resource health line says how much memory is left and how big the agent
// and the Spotify engine are. On a SoundTouch 20 that was not enough (#3016):
// free memory fell from 27 to 6 MB within twenty minutes of use while both of
// STR's processes stayed flat, and nothing in the file said whether one of
// the speaker's own processes, a RAM file system or the kernel had taken it.
//
// This file answers that with one extra log line at the moments that matter
// and a section in the diagnostic file. It has no timer: it rides on the
// health loop's readings. The number of lines is bounded (memUseGate): one
// reading of the settled speaker to compare with, one each time the free
// memory reaches a new low by memUseStepKB (counted afresh after a recovery),
// one an hour while it stays low, and one right before the memory guard
// restarts the speaker.

package main

import (
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// memUseBaselineSec is the speaker's uptime from which the comparison
	// reading is taken: before it the speaker's own programs are still
	// starting and the free memory is up to 20 MB higher than it will be.
	memUseBaselineSec = 240
	// memUseStepKB is how far the free memory must fall below the last
	// reading before the next one is worth a line. From the low-memory mark
	// (20 % of 120 MB) down to nothing that is twelve lines at most.
	memUseStepKB = 2 * 1024
	// memUseLowEach is the repeat while the memory stays low.
	memUseLowEach = time.Hour
	// memUseRecovered (of the whole memory) is 26 MB of 120, a little above
	// the low mark and below the 27 MB a SoundTouch 20 has left once it has
	// played for the first time (#3016): from there a new fall is logged from its beginning again, unless the
	// last line is younger than memUseFallGap. So a speaker that goes up and
	// down all day writes at most one short run of lines per gap.
	memUseRecovered = 0.215
	memUseFallGap   = 15 * time.Minute
	memUseProcs     = 8
	memUseMounts    = 6
	// memUseFilesFromKB: a RAM file system holding this much gets its biggest
	// files named too.
	memUseFilesFromKB = 4 * 1024
	// memUseKept is how many readings the diagnostic file carries; the log
	// ring on the NAND may have rolled by then.
	memUseKept = 8
)

// sizedName is a process, a RAM file system or a file with its size.
type sizedName struct {
	Name string `json:"name"`
	KB   int64  `json:"kb"`
}

// memUse is one reading. A value that could not be read is -1.
type memUse struct {
	At      string `json:"at"`
	Why     string `json:"why"`
	AvailKB int64  `json:"memAvailableKB"`
	FreeKB  int64  `json:"memFreeKB"`
	// AnonKB is what all processes together allocated; ShmemKB is RAM files
	// and shared memory; SlabKB (not reclaimable) and SocketKB belong to the
	// kernel. Together they say which of the lists below to look at.
	AnonKB   int64 `json:"anonKB"`
	ShmemKB  int64 `json:"shmemKB"`
	CachedKB int64 `json:"cachedKB"`
	SlabKB   int64 `json:"slabUnreclaimKB"`
	SocketKB int64 `json:"socketKB"`
	// Procs are the biggest processes by resident set, by name only.
	Procs []sizedName `json:"processes"`
	// Tmpfs are the RAM file systems by use, each counted once however often
	// it is mounted; TmpfsFiles the biggest files when they hold a lot.
	Tmpfs      []sizedName `json:"tmpfs"`
	TmpfsFiles []sizedName `json:"tmpfsFiles,omitempty"`
}

// memUseGate decides when a reading is worth a line. Not safe for concurrent
// use; memUseState holds it under its lock.
type memUseGate struct {
	baseline bool
	lowest   int64 // free memory at the lowest low-memory reading, 0: none yet
	at       time.Time
}

// due returns why a reading should be written now, or "".
func (g *memUseGate) due(avail, total, uptimeSec int64, now time.Time) string {
	if avail < 0 || total <= 0 {
		return ""
	}
	low := float64(avail) < resHealthLowWater*float64(total)
	if float64(avail) >= memUseRecovered*float64(total) && now.Sub(g.at) >= memUseFallGap {
		g.lowest = 0
	}
	why := ""
	switch {
	case low && (g.lowest == 0 || avail <= g.lowest-memUseStepKB):
		why = "low-memory"
	case low && now.Sub(g.at) >= memUseLowEach:
		why = "still-low"
	case !g.baseline && uptimeSec >= memUseBaselineSec:
		why = "baseline"
	default:
		return ""
	}
	if uptimeSec >= memUseBaselineSec {
		g.baseline = true
	}
	if low && (g.lowest == 0 || avail < g.lowest) {
		g.lowest = avail
	}
	g.at = now
	return why
}

var memUseState struct {
	mu   sync.Mutex
	gate memUseGate
	kept []memUse
}

// noteMemoryUse writes a reading when the gate asks for one. avail and total
// are what the caller has just read.
func noteMemoryUse(logger *slog.Logger, avail, total int64) {
	memUseState.mu.Lock()
	why := memUseState.gate.due(avail, total, readUptimeSec(), time.Now())
	memUseState.mu.Unlock()
	if why != "" {
		logMemoryUse(logger, why)
	}
}

// logMemoryUse takes a reading, writes it to the log and keeps it for the
// diagnostic file.
func logMemoryUse(logger *slog.Logger, why string) {
	u := collectMemUse("/proc", why)
	memUseState.mu.Lock()
	memUseState.kept = append(memUseState.kept, u)
	if n := len(memUseState.kept); n > memUseKept {
		memUseState.kept = append([]memUse(nil), memUseState.kept[n-memUseKept:]...)
	}
	memUseState.mu.Unlock()
	logger.Info("memory use", u.logAttrs()...)
}

// memUseSnapshot is the memory_use section of the diagnostic file: how the
// memory is used now, and the readings that led up to it.
func memUseSnapshot() any {
	memUseState.mu.Lock()
	kept := append([]memUse(nil), memUseState.kept...)
	memUseState.mu.Unlock()
	return map[string]any{"now": collectMemUse("/proc", "diagnostic"), "earlier": kept}
}

func (u memUse) logAttrs() []any {
	attrs := []any{
		"why", u.Why, "memAvailableKB", u.AvailKB, "memFreeKB", u.FreeKB,
		"anonKB", u.AnonKB, "shmemKB", u.ShmemKB, "cachedKB", u.CachedKB,
		"slabUnreclaimKB", u.SlabKB, "socketKB", u.SocketKB,
		"processes", sizedNames(u.Procs), "tmpfs", sizedNames(u.Tmpfs),
	}
	if len(u.TmpfsFiles) > 0 {
		attrs = append(attrs, "tmpfsFiles", sizedNames(u.TmpfsFiles))
	}
	return attrs
}

// sizedNames renders a list as "BoseApp=20111 APServer=9800".
func sizedNames(l []sizedName) string {
	parts := make([]string, 0, len(l))
	for _, e := range l {
		parts = append(parts, e.Name+"="+strconv.FormatInt(e.KB, 10))
	}
	return strings.Join(parts, " ")
}

// biggest sorts by size and keeps the first n with a size at all.
func biggest(l []sizedName, n int) []sizedName {
	sort.SliceStable(l, func(i, j int) bool { return l[i].KB > l[j].KB })
	for i, e := range l {
		if i == n || e.KB <= 0 {
			return l[:i]
		}
	}
	return l
}

// collectMemUse reads everything once. proc is /proc, a parameter for tests.
func collectMemUse(proc, why string) memUse {
	mem := readMeminfo(proc + "/meminfo")
	get := func(key string) int64 {
		if v, ok := mem[key]; ok {
			return v
		}
		return -1
	}
	u := memUse{
		At: time.Now().Format(time.RFC3339), Why: why,
		AvailKB: get("MemAvailable"), FreeKB: get("MemFree"), AnonKB: get("AnonPages"),
		ShmemKB: get("Shmem"), CachedKB: get("Cached"), SlabKB: get("SUnreclaim"),
		SocketKB: readSocketKB(proc + "/net/sockstat"),
		Procs:    biggest(readProcessSizes(proc), memUseProcs),
	}
	mounts, _ := os.ReadFile(proc + "/mounts")
	all := tmpfsUse(tmpfsMounts(string(mounts)))
	var sum int64
	for _, m := range all {
		sum += m.KB
	}
	u.Tmpfs = biggest(all, memUseMounts)
	if sum >= memUseFilesFromKB {
		u.TmpfsFiles = biggest(tmpfsFiles(u.Tmpfs), 3)
	}
	return u
}

// readMeminfo returns the fields of /proc/meminfo in KB.
func readMeminfo(path string) map[string]int64 {
	out := map[string]int64{}
	b, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		if v, err := strconv.ParseInt(f[1], 10, 64); err == nil {
			out[strings.TrimSuffix(f[0], ":")] = v
		}
	}
	return out
}

// readSocketKB is the kernel memory in socket buffers, from the "mem" values
// (in pages) of /proc/net/sockstat; -1 when it cannot be read.
func readSocketKB(path string) int64 {
	b, err := os.ReadFile(path)
	if err != nil {
		return -1
	}
	var pages int64
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		for i := 1; i+1 < len(f); i += 2 {
			if f[i] == "mem" {
				v, _ := strconv.ParseInt(f[i+1], 10, 64)
				pages += v
			}
		}
	}
	return pages * int64(os.Getpagesize()) / 1024
}

// readProcessSizes lists every process with its resident set. Only the name
// the kernel keeps (comm) is read, never a command line.
func readProcessSizes(proc string) []sizedName {
	ents, _ := os.ReadDir(proc)
	var out []sizedName
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		dir := fmt.Sprintf("%s/%s", proc, e.Name())
		rss, _ := readProcStatus(dir + "/status")
		if rss <= 0 {
			continue // a kernel thread, or gone since the listing
		}
		comm, err := os.ReadFile(dir + "/comm")
		if err != nil {
			continue
		}
		out = append(out, sizedName{Name: strings.TrimSpace(string(comm)), KB: rss})
	}
	return out
}

// tmpfsMounts returns the mount points of the RAM file systems in a
// /proc/mounts text. devtmpfs is one too: a shared memory file may sit there.
func tmpfsMounts(mounts string) []string {
	var out []string
	for _, line := range strings.Split(mounts, "\n") {
		if f := strings.Fields(line); len(f) >= 3 && (f[2] == "tmpfs" || f[2] == "devtmpfs") {
			out = append(out, f[1])
		}
	}
	return out
}
