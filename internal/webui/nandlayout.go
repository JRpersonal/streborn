package webui

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// nandLayout describes how the speaker's flash is divided, for the diagnostic
// bundle (/api/debug/state "nand_layout").
//
// Why it exists: two SoundTouch Portables on the same firmware (27.0.6) and
// module (scm/taigan) reported /mnt/nv volumes of 27,361,280 and 33,116,160
// bytes, the ST30 next to them the smaller figure and the ST10s the larger one.
// With the same software on each, the smaller boxes had 5.7 MB less room, which
// is the whole difference between a speaker that can start the Spotify engine
// after an update and one that cannot (v1.17.0, fixed in v1.17.1). df alone
// says only that the volume is smaller; this section says why: the MTD
// partition table, and per UBI device its erase blocks, the blocks reserved
// for bad-block handling, the bad blocks already found, and the size of each
// volume. Everything is read from /proc and /sys, once per bundle, nothing is
// written, and none of it identifies a person or a network.
func nandLayout() map[string]any { return readNANDLayout("/proc", "/sys/class/ubi") }

// ubiDeviceAttrs and ubiVolumeAttrs are the sysfs attributes copied verbatim
// (Linux Documentation/ABI/stable/sysfs-class-ubi).
var (
	ubiDeviceAttrs = []string{"mtd_num", "eraseblock_size", "total_eraseblocks", "avail_eraseblocks",
		"reserved_for_bad", "bad_peb_count", "max_ec", "volumes_count", "max_vol_count", "min_io_size"}
	ubiVolumeAttrs = []string{"name", "type", "data_bytes", "reserved_ebs", "usable_eb_size", "alignment", "corrupted"}
)

func readNANDLayout(procRoot, ubiRoot string) map[string]any {
	out := map[string]any{}
	if b, err := os.ReadFile(filepath.Join(procRoot, "mtd")); err == nil {
		out["procMtd"] = strings.TrimSpace(string(b))
	} else {
		out["procMtdError"] = err.Error()
	}
	entries, err := os.ReadDir(ubiRoot)
	if err != nil {
		out["ubiError"] = err.Error()
		return out
	}
	devices := map[string]map[string]any{}
	var devNames []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "ubi") || name == "ubi_ctrl" {
			continue
		}
		dev, vol, isVol := strings.Cut(name, "_")
		if !isVol {
			if _, ok := devices[dev]; !ok {
				devices[dev] = map[string]any{}
				devNames = append(devNames, dev)
			}
			for _, a := range ubiDeviceAttrs {
				if v, ok := readSysAttr(filepath.Join(ubiRoot, name, a)); ok {
					devices[dev][a] = v
				}
			}
			continue
		}
		if _, ok := devices[dev]; !ok {
			devices[dev] = map[string]any{}
			devNames = append(devNames, dev)
		}
		// Plain map[string]any all the way down, so the bundle's masking
		// walker sees every value (memory: debugState Go values trap).
		vols, _ := devices[dev]["volumes"].(map[string]any)
		if vols == nil {
			vols = map[string]any{}
			devices[dev]["volumes"] = vols
		}
		attrs := map[string]any{}
		for _, a := range ubiVolumeAttrs {
			if v, ok := readSysAttr(filepath.Join(ubiRoot, name, a)); ok {
				attrs[a] = v
			}
		}
		vols[vol] = attrs
	}
	sort.Strings(devNames)
	list := make([]any, 0, len(devNames))
	for _, d := range devNames {
		devices[d]["device"] = d
		list = append(list, devices[d])
		// The volume behind /mnt/nv, named outright so nobody has to work out
		// which ubi device holds it.
		if vols, ok := devices[d]["volumes"].(map[string]any); ok {
			for _, vv := range vols {
				v, _ := vv.(map[string]any)
				if v["name"] == "persistent_volume" {
					db, _ := v["data_bytes"].(string)
					if n, err := strconv.ParseInt(db, 10, 64); err == nil {
						out["persistentVolumeBytes"] = n
					}
					out["persistentVolumeDevice"] = d
				}
			}
		}
	}
	out["ubiDevices"] = list
	return out
}

// readSysAttr reads one sysfs attribute, trimmed. ok is false when it is
// missing or unreadable.
func readSysAttr(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}
