// Package zones persists this box's multiroom membership on NAND so a zone
// auto-reforms after a reboot, standby cycle or Wi-Fi outage, without the user
// re-grouping every day (the historical Bose SoundTouch pain point, #70).
//
// A box is in at most one zone at a time, so the store holds a single optional
// Zone as the current group. Beside it the store can keep ONE standing
// permanent group: when a group that is not permanent takes the place of a
// permanent one (a group key, speakers added by hand), the permanent group is
// set aside instead of lost, and it becomes the current group again once the
// temporary one ends (Clear). Members are keyed by deviceID, which is stable; the LAN IP is stored as
// a hint but is re-resolved via discovery at reform time because DHCP leases
// change. When Master equals this box's own deviceID, this box leads the zone
// and Slaves lists the followers; otherwise this box is a slave of Master.
//
// The on-disk format is a single JSON object; a missing or empty file means
// "standalone" (no zone), mirroring the lenient presets store.
package zones

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/JRpersonal/streborn/internal/atomicfile"
)

// Member is one speaker in a zone: its stable deviceID plus a last-known IP
// hint and optional firmware role (e.g. "NORMAL", or "LEFT"/"RIGHT" for a
// stereo pair).
type Member struct {
	DeviceID string `json:"deviceID"`
	IP       string `json:"ip,omitempty"`
	Role     string `json:"role,omitempty"`
}

// Zone is this box's persisted membership.
type Zone struct {
	// Master is the deviceID of the zone master. If it equals this box's own
	// deviceID the box leads the zone (Slaves are the followers).
	Master   string   `json:"master"`
	MasterIP string   `json:"masterIP,omitempty"`
	Slaves   []Member `json:"slaves,omitempty"`
	// Stereo marks a left/right stereo pair rather than a multiroom zone.
	Stereo bool `json:"stereo,omitempty"`
	// Mode is how the group plays in sync: "native" (the firmware distributes
	// the master's source to slaves, tightest sync) or "mirror" (each slave's
	// box independently pulls the master's stream URL via UPnP, works more
	// widely but looser sync). Empty is treated as "native". User-switchable so
	// the beta can compare both on real hardware.
	Mode string `json:"mode,omitempty"`
	// Name is an optional user label for the group.
	Name string `json:"name,omitempty"`
	// Permanent opts this group into the play-triggered re-form (#70): when
	// its master starts music, standby members are woken and the zone is
	// re-asserted. Off by default; the user chooses it when forming the group.
	Permanent bool `json:"permanent,omitempty"`
	// Away is only on a temporary group that was formed by adding a guest to
	// the permanent one (see GuestsOn): the members of the permanent group that
	// were not playing at that moment. They belong to the group all the same. A
	// member somebody took out is not among them.
	Away []Member `json:"away,omitempty"`
}

// Mirror reports whether this zone uses the per-agent mirror path.
func (z Zone) Mirror() bool { return z.Mode == "mirror" }

// IsMaster reports whether this box (selfDeviceID) leads the zone.
func (z Zone) IsMaster(selfDeviceID string) bool {
	return z.Master != "" && z.Master == selfDeviceID
}

// Store holds the single optional zone and syncs it to disk.
type Store struct {
	path string
	mu   sync.RWMutex
	zone *Zone // nil = standalone
	// standing is the permanent group a temporary group was formed on top of.
	// It is only ever set while zone is set, and Clear brings it back.
	standing *Zone
}

// fileDoc is the on-disk shape: the current group's fields at the top level,
// exactly as before, plus the standing permanent group under its own key. An
// older agent reads the same file and simply does not see the standing one.
type fileDoc struct {
	Zone
	Standing *Zone `json:"standing,omitempty"`
}

// New returns an empty in-memory store with no persistence path.
func New() *Store { return &Store{} }

// Load reads zones.json from path. A missing or empty file yields an empty
// (standalone) store and no error. A parse error returns an empty store plus
// the error so the caller decides whether to continue.
func Load(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, fmt.Errorf("read zones: %w", err)
	}
	if len(b) == 0 {
		return s, nil
	}
	var d fileDoc
	if err := json.Unmarshal(b, &d); err != nil {
		return s, fmt.Errorf("parse zones: %w", err)
	}
	if d.Standing != nil && d.Standing.Master == "" {
		d.Standing = nil
	}
	// An object with no master is standalone. A standing group without a
	// current one cannot be written by this store, but if a file says so the
	// standing group is what the user has.
	if d.Master == "" {
		s.zone = d.Standing
		return s, nil
	}
	z := d.Zone
	s.zone = &z
	s.standing = d.Standing
	return s, nil
}

// Get returns the persisted zone and true if this box is in one.
func (s *Store) Get() (Zone, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.zone == nil {
		return Zone{}, false
	}
	return *s.zone, true
}

// Standing returns the permanent group that is set aside while a temporary
// group is the current one, and true if there is one.
func (s *Store) Standing() (Zone, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.standing == nil {
		return Zone{}, false
	}
	return *s.standing, true
}

// Snapshot is everything the store holds: the current group and the permanent
// group set aside behind it.
type Snapshot struct{ zone, standing *Zone }

// Snapshot returns what the store holds now, for Restore.
func (s *Store) Snapshot() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Snapshot{zone: s.zone, standing: s.standing}
}

// Restore puts both records back as they were. Set cannot do that for a group
// change that failed: it reads the group being taken back as a permanent one to
// set aside, and Clear would bring it back later.
func (s *Store) Restore(sn Snapshot) error {
	s.mu.Lock()
	same := s.zone == sn.zone && s.standing == sn.standing
	s.zone, s.standing = sn.zone, sn.standing
	s.mu.Unlock()
	if same {
		return nil
	}
	return s.Save()
}

// Set persists the zone membership as the current group.
//
// A permanent group is never lost to one that is not. The store used to hold
// exactly one record, so a group key or a speaker added by hand replaced the
// user's permanent group for good, and the permanent group had to be set up
// again by hand every time (reported 2026-11-02, two groups on one main
// speaker). Now a non-permanent group on top of a permanent one sets the
// permanent group aside, and Clear brings it back. A new PERMANENT group is the
// user's new standing choice, so it drops whatever was set aside.
func (s *Store) Set(z Zone) error {
	s.mu.Lock()
	zc := z
	switch {
	case zc.Permanent:
		s.standing = nil
	case s.zone != nil && s.zone.Permanent && s.standing == nil:
		prev := *s.zone
		s.standing = &prev
	}
	s.zone = &zc
	s.mu.Unlock()
	return s.Save()
}

// ApplyIPs returns z with every member's address hint replaced by the current
// address in fresh (deviceID -> IP, deviceIDs compared case-insensitively),
// and how many hints changed. The master's own hint is left alone: the master
// is the box running this code. A member fresh does not know keeps its hint.
func ApplyIPs(z Zone, fresh map[string]string) (Zone, int) {
	if len(fresh) == 0 || len(z.Slaves)+len(z.Away) == 0 {
		return z, 0
	}
	byID := make(map[string]string, len(fresh))
	for id, ip := range fresh {
		if id != "" && ip != "" {
			byID[strings.ToUpper(id)] = ip
		}
	}
	out := z
	out.Slaves, out.Away = slices.Clone(z.Slaves), slices.Clone(z.Away)
	n := 0
	for _, list := range [][]Member{out.Slaves, out.Away} {
		for i, m := range list {
			if ip, ok := byID[strings.ToUpper(m.DeviceID)]; ok && ip != m.IP {
				list[i].IP = ip
				n++
			}
		}
	}
	return out, n
}

// RefreshIPs brings the stored address hints of the current group, and of a
// permanent group set aside behind it, up to date (see ApplyIPs). Nothing else
// about either group changes, and the store writes only when a hint moved. The
// package comment always promised this ("re-resolved via discovery at reform
// time because DHCP leases change"), but nothing did it: a member that got a
// new address from the router stayed "unreachable" for every later re-form,
// while the speaker list knew where it was (#2006).
func (s *Store) RefreshIPs(fresh map[string]string) (int, error) {
	s.mu.Lock()
	n := 0
	if s.zone != nil {
		z, c := ApplyIPs(*s.zone, fresh)
		s.zone, n = &z, n+c
	}
	if s.standing != nil {
		z, c := ApplyIPs(*s.standing, fresh)
		s.standing, n = &z, n+c
	}
	s.mu.Unlock()
	if n == 0 {
		return 0, nil
	}
	return n, s.Save()
}

// Clear ends the current group and persists. When a permanent group was set
// aside for it, that permanent group becomes the current one again, so it forms
// on its main speaker's next play exactly as before the temporary group;
// otherwise the box is back to standalone. An already-empty store returns
// without writing: repeated dissolve calls on a standalone box (field: dissolve
// retry storms) must not cost a NAND write each, and an in-memory-nil store
// already mirrors the standalone on-disk state.
func (s *Store) Clear() error {
	s.mu.Lock()
	wasSet := s.zone != nil
	s.zone, s.standing = s.standing, nil
	s.mu.Unlock()
	if !wasSet {
		return nil
	}
	return s.Save()
}

// Forget drops the current group AND any permanent group set aside for it.
// It is the user deleting the saved group, not a group ending.
func (s *Store) Forget() error {
	s.mu.Lock()
	wasSet := s.zone != nil || s.standing != nil
	s.zone, s.standing = nil, nil
	s.mu.Unlock()
	if !wasSet {
		return nil
	}
	return s.Save()
}

// ForgetPermanent stops the saved permanent group from forming again and leaves
// everything else as it is: a permanent group that is the current one stays on
// record as an ordinary group (it may be playing), one that was set aside is
// dropped. A permanent group with a name other than name is left alone; one
// without a name matches. Reports whether there was one to stop.
func (s *Store) ForgetPermanent(name string) (bool, error) {
	match := func(z *Zone) bool {
		return z != nil && z.Permanent && (z.Name == "" || strings.EqualFold(strings.TrimSpace(z.Name), strings.TrimSpace(name)))
	}
	s.mu.Lock()
	changed := false
	if match(s.zone) {
		z := *s.zone
		z.Permanent = false
		s.zone, changed = &z, true
	}
	if match(s.standing) {
		s.standing, changed = nil, true
	}
	s.mu.Unlock()
	if !changed {
		return false, nil
	}
	return true, s.Save()
}

// Equal reports whether two snapshots hold the same records.
func (sn Snapshot) Equal(other Snapshot) bool {
	return reflect.DeepEqual(sn.zone, other.zone) && reflect.DeepEqual(sn.standing, other.standing)
}

// MakePermanent turns the group that plays (live: main speaker and followers,
// as the firmware reports them) into the permanent one and drops a permanent
// group set aside under it. A current record of the same main speaker that
// covers every live follower is kept as it is, so a member that is away stays
// in it; otherwise the record is written from live, with the mode and the name
// of a current record of the same main speaker. Reports whether anything
// changed; nothing is written when not.
func (s *Store) MakePermanent(live Zone) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.zone
	if cur != nil && cur.Permanent && s.standing == nil && strings.EqualFold(cur.Master, live.Master) {
		return false, nil
	}
	z := live
	if cur != nil && !cur.Stereo && strings.EqualFold(cur.Master, live.Master) {
		z.Mode, z.Name = cur.Mode, cur.Name
		if covers(cur.Slaves, live.Slaves) {
			z = *cur
		}
		z.Away = cur.Away
	}
	z = z.withAway()
	z.Permanent = true
	return true, s.replaceLocked(&z, nil)
}

// MakeTemporary turns the permanent group into an ordinary one and drops one
// that is set aside. The current record stays, because it may be playing.
// Reports whether anything changed; nothing is written when not.
func (s *Store) MakeTemporary() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.zone == nil || (!s.zone.Permanent && s.standing == nil) {
		return false, nil
	}
	z := s.zone.withAway()
	z.Permanent = false
	return true, s.replaceLocked(&z, nil)
}

// withAway is z with the members that were away among the others.
func (z Zone) withAway() Zone {
	out := z
	out.Slaves, out.Away = slices.Clone(z.Slaves), nil
	for _, m := range z.Away {
		if !covers(out.Slaves, []Member{m}) {
			out.Slaves = append(out.Slaves, m)
		}
	}
	return out
}

// GuestsOn is called before the temporary group z is stored, with the group
// that played until now. When z adds guests to the permanent group, it returns
// z with Away filled: a member z lacks was away when it did not play before and
// the group stored until now still counted it in. One that did play was taken
// out on purpose, and then the group is no longer the permanent one.
func (s *Store) GuestsOn(z Zone, played []Member) Zone {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cur, fixed := s.zone, s.standing
	if cur != nil && cur.Permanent {
		fixed = cur
	}
	if z.Permanent || z.Stereo || cur == nil || fixed == nil || len(played) == 0 || !strings.EqualFold(fixed.Master, z.Master) {
		return z
	}
	if !slices.ContainsFunc(fixed.Slaves, func(m Member) bool { return covers(z.Slaves, []Member{m}) }) {
		return z // another group, not the permanent one with guests
	}
	for _, m := range fixed.Slaves {
		one := []Member{m}
		if !covers(z.Slaves, one) && !covers(played, one) && (covers(cur.Slaves, one) || covers(cur.Away, one)) {
			z.Away = append(z.Away, m)
		}
	}
	return z
}

// RestoreIf puts the records of sn back, but only while the store still holds
// what want holds: an undo must not overwrite a later change.
func (s *Store) RestoreIf(want, sn Snapshot) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !(Snapshot{zone: s.zone, standing: s.standing}).Equal(want) {
		return false, nil
	}
	return true, s.replaceLocked(sn.zone, sn.standing)
}

// PermanentWithGuests reports whether the current group is a temporary one
// that holds every member of the permanent group set aside under it, but for
// those that were away (Zone.Away): the permanent group plays, with guests.
func (s *Store) PermanentWithGuests() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.zone != nil && s.standing != nil && !s.zone.Permanent && !s.zone.Stereo && !s.standing.Stereo &&
		strings.EqualFold(s.zone.Master, s.standing.Master) && covers(s.zone.withAway().Slaves, s.standing.Slaves)
}

// covers reports whether every one of want is among have, by deviceID or by
// address.
func covers(have, want []Member) bool {
	for _, w := range want {
		if !slices.ContainsFunc(have, func(h Member) bool {
			return (w.DeviceID != "" && strings.EqualFold(w.DeviceID, h.DeviceID)) || (w.IP != "" && w.IP == h.IP)
		}) {
			return false
		}
	}
	return true
}

// replaceLocked swaps both records and writes them. When the write fails the
// store keeps what it had, so it never reports a change that is not on NAND.
func (s *Store) replaceLocked(zone, standing *Zone) error {
	prevZone, prevStanding := s.zone, s.standing
	s.zone, s.standing = zone, standing
	if err := s.writeLocked(); err != nil {
		s.zone, s.standing = prevZone, prevStanding
		return err
	}
	return nil
}

// Save writes the current state atomically. Standalone is persisted as an
// empty JSON object so the file's presence still signals "managed by STR".
func (s *Store) Save() error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.writeLocked()
}

// writeLocked is Save for a caller that holds the lock.
func (s *Store) writeLocked() error {
	if s.path == "" {
		return fmt.Errorf("zones store has no path")
	}
	var b []byte
	var err error
	if s.zone == nil {
		b = []byte("{}\n")
	} else if b, err = json.MarshalIndent(fileDoc{Zone: *s.zone, Standing: s.standing}, "", "  "); err != nil {
		return fmt.Errorf("marshal zones: %w", err)
	}
	// Durable write (fsync + rename): a plain write+rename can leave the file at
	// 0 bytes after a speaker's standby power-cut.
	if err := atomicfile.WriteFile(s.path, b, 0o644); err != nil {
		return fmt.Errorf("write zones: %w", err)
	}
	return nil
}
