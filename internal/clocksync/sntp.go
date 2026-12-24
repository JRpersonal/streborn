package clocksync

// Keeping a running clock on time, not just setting an unset one.
//
// The Bose firmware syncs the clock over NTP itself (APServer's NTPController,
// servers in /etc/ntpservers.txt), but evidently not often enough: owners see
// the display clock fall minutes behind after some days (#2289). Everything
// else in this package only repairs a clock that is years off. This part asks
// a time server over SNTP (RFC 4330) how far off the clock is, and the agent
// steps it when the answer is trustworthy and the offset is worth a step.
//
// The rules a correction has to pass are deliberately strict, because a wrong
// step is worse than a few minutes of drift: TLS, alarms and the display all
// read this clock.
//
//   - An answer only counts when it is a genuine server reply to THIS request
//     (mode 4, our transmit timestamp echoed as its origin), from a
//     synchronised server (stratum 1 to 15, leap indicator not "alarm"), with
//     a round trip short enough to bound the error well below the threshold.
//   - Two servers that answer but disagree by more than maxServerSpread
//     cancel the step: one of them is wrong and there is no telling which.
//   - The corrected time must itself be plausible (2025 to 2100).
//   - Offsets below the threshold are left to the firmware's own NTP.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"time"

	"github.com/JRpersonal/streborn/internal/internet"
)

// DriftThreshold is the offset from which the agent steps the clock. Below it
// the clock is left alone: the firmware's own NTP may slew it, and seconds do
// not show on a display that shows minutes.
const DriftThreshold = 5 * time.Second

// maxRoundTrip bounds a usable answer's round trip. The offset's error is at
// most half the round trip, so 2 s keeps it far below DriftThreshold.
const maxRoundTrip = 2 * time.Second

// maxServerSpread is how far two answering servers may disagree before the
// check refuses to step at all.
const maxServerSpread = time.Second

// sntpQueryTimeout bounds one request to one server.
const sntpQueryTimeout = 3 * time.Second

// SNTPServerLimit is how many servers one check asks at most.
const SNTPServerLimit = 3

// FallbackNTPServer is asked when the firmware lists no servers of its own.
const FallbackNTPServer = "pool.ntp.org"

// ntpEpochOffset is the number of seconds between the NTP era 0 epoch
// (1900-01-01) and the Unix epoch.
const ntpEpochOffset = 2208988800

// SNTPSample is one usable answer from one time server.
type SNTPSample struct {
	Server    string
	Offset    time.Duration // server time minus local time
	RoundTrip time.Duration
	Stratum   int
}

// ntpTime encodes t as a 64-bit NTP timestamp.
func ntpTime(t time.Time) uint64 {
	secs := uint64(t.Unix() + ntpEpochOffset)
	frac := (uint64(t.Nanosecond()) << 32) / 1e9
	return secs<<32 | frac
}

// fromNTPTime decodes a 64-bit NTP timestamp (era 0, which runs to 2036; the
// plausibility window caps everything later anyway).
func fromNTPTime(v uint64) time.Time {
	secs := int64(v>>32) - ntpEpochOffset
	nsec := (int64(v&0xffffffff) * 1e9) >> 32
	return time.Unix(secs, nsec)
}

// sntpRequest is a 48-byte SNTPv4 client request carrying xmit as its
// transmit timestamp.
func sntpRequest(xmit uint64) []byte {
	b := make([]byte, 48)
	b[0] = 0<<6 | 4<<3 | 3 // LI 0, version 4, mode 3 (client)
	binary.BigEndian.PutUint64(b[40:], xmit)
	return b
}

// parseSNTPReply checks a server reply to the request that carried xmit and
// returns its sample. t1 and t4 are the local send and receive times.
func parseSNTPReply(b []byte, xmit uint64, t1, t4 time.Time) (SNTPSample, error) {
	if len(b) < 48 {
		return SNTPSample{}, fmt.Errorf("sntp: short reply (%d bytes)", len(b))
	}
	li, vn, mode := b[0]>>6, (b[0]>>3)&7, b[0]&7
	if mode != 4 {
		return SNTPSample{}, fmt.Errorf("sntp: not a server reply (mode %d)", mode)
	}
	if vn < 3 || vn > 4 {
		return SNTPSample{}, fmt.Errorf("sntp: unsupported version %d", vn)
	}
	if li == 3 {
		return SNTPSample{}, errors.New("sntp: server clock not synchronised (leap indicator alarm)")
	}
	stratum := int(b[1])
	if stratum == 0 {
		return SNTPSample{}, fmt.Errorf("sntp: kiss-of-death %q", string(b[12:16]))
	}
	if stratum > 15 {
		return SNTPSample{}, fmt.Errorf("sntp: server unsynchronised (stratum %d)", stratum)
	}
	if binary.BigEndian.Uint64(b[24:]) != xmit {
		return SNTPSample{}, errors.New("sntp: reply does not answer this request")
	}
	rx, tx := binary.BigEndian.Uint64(b[32:]), binary.BigEndian.Uint64(b[40:])
	if rx == 0 || tx == 0 {
		return SNTPSample{}, errors.New("sntp: reply without server timestamps")
	}
	t2, t3 := fromNTPTime(rx), fromNTPTime(tx)
	if t3.Before(t2) {
		return SNTPSample{}, errors.New("sntp: server sent before it received")
	}
	rtt := t4.Sub(t1) - t3.Sub(t2)
	if rtt < 0 || rtt > maxRoundTrip {
		return SNTPSample{}, fmt.Errorf("sntp: round trip %s out of range", rtt)
	}
	offset := (t2.Sub(t1) + t3.Sub(t4)) / 2
	return SNTPSample{Offset: offset, RoundTrip: rtt, Stratum: stratum}, nil
}

// DialFunc opens a UDP conversation with addr (net.Dialer.DialContext).
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// QuerySNTP asks one server (a host name or address, port 123 unless given)
// for the time and returns its usable answer.
func QuerySNTP(ctx context.Context, dial DialFunc, server string) (SNTPSample, error) {
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	addr := server
	if _, _, err := net.SplitHostPort(server); err != nil {
		addr = net.JoinHostPort(server, "123")
	}
	ctx, cancel := context.WithTimeout(ctx, sntpQueryTimeout)
	defer cancel()
	conn, err := dial(ctx, "udp", addr)
	if err != nil {
		return SNTPSample{}, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	t1 := time.Now()
	xmit := ntpTime(t1)
	if _, err := conn.Write(sntpRequest(xmit)); err != nil {
		return SNTPSample{}, err
	}
	buf := make([]byte, 128)
	n, err := conn.Read(buf)
	if err != nil {
		return SNTPSample{}, err
	}
	// time.Since reads the monotonic clock, so t4 is right even if something
	// else stepped the wall clock while the request was out.
	t4 := t1.Add(time.Since(t1))
	s, err := parseSNTPReply(buf[:n], xmit, t1, t4)
	if err != nil {
		return SNTPSample{}, err
	}
	s.Server = server
	// A genuine answer from a public time server proves the internet works.
	// Without this a speaker whose clock the firmware set itself after an
	// outage kept "no internet" for ten minutes, although it was back: the
	// HTTP clock sync, which would have reported it, has nothing left to do.
	// A router serving time on the LAN is no such proof.
	if internet.IsPublicAddr(conn.RemoteAddr()) {
		internet.ReportSuccess("sntp")
	}
	return s, nil
}

// DriftVerdict is what one check concluded.
type DriftVerdict struct {
	// Step is true when the clock should be set to Now+Offset.
	Step   bool
	Offset time.Duration
	// Server is the answer the verdict rests on, "" without one.
	Server string
	// Reason says why there is no step, for the log and the debug section.
	Reason string
}

// Verdict reasons. Exported so the agent's debug section reads the same words.
const (
	ReasonNoAnswer    = "no usable answer from any time server"
	ReasonDisagree    = "time servers disagree, not stepping"
	ReasonImplausible = "corrected time would be implausible"
	ReasonWithin      = "within threshold"
	ReasonStep        = "offset over threshold"
)

// DecideDrift turns the samples of one check into a verdict: step only when
// at least one server answered, all that answered agree within
// maxServerSpread, the offset of the best (shortest round trip) answer is at
// least threshold, and now plus that offset is a plausible wall clock.
func DecideDrift(now time.Time, samples []SNTPSample, threshold time.Duration) DriftVerdict {
	if len(samples) == 0 {
		return DriftVerdict{Reason: ReasonNoAnswer}
	}
	best := samples[0]
	lo, hi := best.Offset, best.Offset
	for _, s := range samples[1:] {
		if s.RoundTrip < best.RoundTrip {
			best = s
		}
		lo, hi = min(lo, s.Offset), max(hi, s.Offset)
	}
	v := DriftVerdict{Offset: best.Offset, Server: best.Server}
	if hi-lo > maxServerSpread {
		v.Reason = ReasonDisagree
		return v
	}
	if !plausible(now.Add(best.Offset)) {
		v.Reason = ReasonImplausible
		return v
	}
	if absDuration(best.Offset) < threshold {
		v.Reason = ReasonWithin
		return v
	}
	v.Step, v.Reason = true, ReasonStep
	return v
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		if d == math.MinInt64 {
			return math.MaxInt64
		}
		return -d
	}
	return d
}

// ServerError is why one server gave no usable answer.
type ServerError struct {
	Server string
	Err    error
}

func (e ServerError) Error() string { return e.Server + ": " + e.Err.Error() }
func (e ServerError) Unwrap() error { return e.Err }

// CheckDrift asks up to SNTPServerLimit of servers, in order, stopping after
// two usable answers, and returns the verdict with the errors of the servers
// that gave none. It does not touch the clock.
func CheckDrift(ctx context.Context, dial DialFunc, servers []string, threshold time.Duration) (DriftVerdict, []ServerError) {
	var samples []SNTPSample
	var errs []ServerError
	for i, srv := range servers {
		if i >= SNTPServerLimit || len(samples) >= 2 || ctx.Err() != nil {
			break
		}
		s, err := QuerySNTP(ctx, dial, srv)
		if err != nil {
			errs = append(errs, ServerError{Server: srv, Err: err})
			continue
		}
		samples = append(samples, s)
	}
	return DecideDrift(time.Now(), samples, threshold), errs
}

// StepClock moves the system clock by offset.
func StepClock(offset time.Duration) error {
	return setSystemTime(time.Now().Add(offset))
}
