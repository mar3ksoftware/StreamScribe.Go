// Time values: .NET TimeSpan ticks and ScribeDateTimeOffset (UTC ticks + offset
// minutes) — WIRE-SPEC section 2. DateTime members use Go's time.Time with
// Unix-millisecond wire encoding (see writer.go); no separate type is needed.
package streamscribe

import (
	"fmt"
	"strings"
	"time"
)

// TicksPerMillisecond is the number of 100ns ticks in a millisecond.
const TicksPerMillisecond int64 = 10_000

// TicksPerSecond is the number of 100ns ticks in a second.
const TicksPerSecond int64 = 10_000_000

// Epoch1970Ticks is the .NET tick count (100ns since 0001-01-01) of the Unix epoch.
const Epoch1970Ticks int64 = 621_355_968_000_000_000

// TimeSpan is a duration stored as .NET ticks (100ns units) — the wire form
// itself. It is intentionally distinct from time.Duration (nanosecond
// units): convert with Duration()/TimeSpanFromDuration. Note the ranges
// differ: a TimeSpan covers roughly ±292,000 years, a Duration ±292 years.
type TimeSpan int64

// Ticks returns the raw tick count (100ns units).
func (t TimeSpan) Ticks() int64 { return int64(t) }

// Duration converts the ticks to a time.Duration (100ns × 10,000). Values
// outside the Duration range wrap; use Ticks() for exact arithmetic.
func (t TimeSpan) Duration() time.Duration { return time.Duration(int64(t)) * 100 }

// TimeSpanFromDuration converts a time.Duration to ticks (truncating the
// sub-100ns remainder, like dividing by 100).
func TimeSpanFromDuration(d time.Duration) TimeSpan { return TimeSpan(int64(d) / 100) }

// TimeSpanFromTicks builds a TimeSpan from a raw tick count.
func TimeSpanFromTicks(ticks int64) TimeSpan { return TimeSpan(ticks) }

// String formats the span like .NET's TimeSpan.ToString ("d.hh:mm:ss.fffffff",
// invariant). The same formatting is used by Inspect previews.
func (t TimeSpan) String() string { return formatTimeSpanTicks(int64(t)) }

func formatTimeSpanTicks(ticks int64) string {
	negative := ticks < 0
	rest := ticks
	if negative {
		rest = -rest
	}
	fracTicks := rest % TicksPerSecond
	rest /= TicksPerSecond
	seconds := rest % 60
	rest /= 60
	minutes := rest % 60
	rest /= 60
	hours := rest % 24
	days := rest / 24
	hms := fmt.Sprintf("%02d:%02d:%02d%s", hours, minutes, seconds, formatFractionTicks(fracTicks))
	var b strings.Builder
	if negative {
		b.WriteString("-")
	}
	if days > 0 {
		b.WriteString(fmt.Sprintf("%d.", days))
	}
	b.WriteString(hms)
	return b.String()
}

func formatFractionTicks(remainder int64) string {
	if remainder == 0 {
		return ""
	}
	s := fmt.Sprintf(".%07d", remainder)
	return strings.TrimRight(s, "0")
}

// ScribeDateTimeOffset is a wall-clock time with its UTC offset, in .NET form:
// Ticks are UTC ticks (100ns since 0001-01-01) and OffsetMinutes is the
// offset from UTC in minutes (the wire form, WIRE-SPEC section 2).
type ScribeDateTimeOffset struct {
	Ticks         int64
	OffsetMinutes int16
}

// DateTimeOffsetFromTime converts a time.Time to wire form: UTC ticks plus
// the zone offset in minutes.
func DateTimeOffsetFromTime(t time.Time) ScribeDateTimeOffset {
	_, offsetSec := t.Zone()
	utcTicks := t.Unix()*TicksPerSecond + int64(t.Nanosecond())/100 + Epoch1970Ticks
	return ScribeDateTimeOffset{Ticks: utcTicks, OffsetMinutes: int16(offsetSec / 60)}
}

// Time returns the instant as a time.Time in its fixed offset zone (so the
// wall clock matches the offset).
func (d ScribeDateTimeOffset) Time() time.Time {
	unixTicks := d.Ticks - Epoch1970Ticks
	sec := unixTicks / TicksPerSecond
	ns := (unixTicks % TicksPerSecond) * 100
	loc := time.FixedZone("", int(d.OffsetMinutes)*60)
	return time.Unix(sec, ns).In(loc)
}

// String formats like the Inspect preview: local wall time plus ±hh:mm.
func (d ScribeDateTimeOffset) String() string {
	local := d.Ticks + int64(d.OffsetMinutes)*60*TicksPerSecond
	sign := "+"
	abs := int(d.OffsetMinutes)
	if abs < 0 {
		sign = "-"
		abs = -abs
	}
	return fmt.Sprintf("%s%s%02d:%02d", formatDateTimeTicks(local), sign, abs/60, abs%60)
}

// formatDateTimeTicks formats a tick count (100ns since year 1, UTC) like
// .NET's invariant DateTime.ToString ("MM/dd/yyyy HH:mm:ss.fffffff" trimmed).
func formatDateTimeTicks(totalTicks int64) string {
	ms := totalTicks / TicksPerMillisecond
	frac := totalTicks - ms*TicksPerMillisecond
	t := time.UnixMilli(ms).UTC()
	fracAbs := frac
	if fracAbs < 0 {
		fracAbs = -fracAbs
	}
	return fmt.Sprintf("%02d/%02d/%04d %02d:%02d:%02d%s",
		int(t.Month()), t.Day(), t.Year(), t.Hour(), t.Minute(), t.Second(), formatFractionTicks(fracAbs))
}

// FormatDateTimeTicks exports formatDateTimeTicks for inspect previews.
func FormatDateTimeTicks(totalTicks int64) string { return formatDateTimeTicks(totalTicks) }
