package env

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"
)

// Dynamic provides `{{$...}}` dynamic variables. Every occurrence produces a fresh
// value (ijhttp: two `{{$uuid}}` in one request differ). Clock and randomness are
// injectable for tests.
type Dynamic struct {
	// Now returns the current time; nil means time.Now.
	Now func() time.Time
	// Rand is the random source; nil means the math/rand/v2 global source.
	Rand *rand.Rand
}

// NewDynamic returns a Dynamic using the real clock and global random source.
func NewDynamic() *Dynamic { return &Dynamic{} }

const (
	alpha    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	alphaNum = alpha + "0123456789"
	hexChars = "0123456789ABCDEF"
	tlds     = "com,net,org,io,cz,de"
)

// Value evaluates a dynamic variable. name includes the leading `$`, e.g.
// "$uuid", "$random.integer(1, 5)". ok is false for unknown names (ijhttp leaves
// those as `{{$name}}`).
//
// Supported: $uuid, $random.uuid, $timestamp (Unix seconds), $isoTimestamp (UTC,
// Java Instant format), $randomInt ([0,1000)), $random.integer(from, to)
// ([from,to)), $random.float(from, to), $random.alphabetic(n),
// $random.alphanumeric(n), $random.hexadecimal(n), $random.email.
func (d *Dynamic) Value(name string) (string, bool) {
	if d == nil {
		d = &Dynamic{}
	}
	base, args, hasArgs := splitCall(name)
	switch base {
	case "$uuid", "$random.uuid":
		if hasArgs {
			return "", false
		}
		return d.uuid(), true
	case "$timestamp":
		return strconv.FormatInt(d.now().Unix(), 10), !hasArgs
	case "$isoTimestamp":
		return isoInstant(d.now()), !hasArgs
	case "$randomInt":
		return strconv.Itoa(d.intN(1000)), !hasArgs
	case "$random.integer":
		from, to, ok := intRange(args, 0, 1000)
		if !ok {
			return "", false
		}
		return strconv.Itoa(from + d.intN(to-from)), true
	case "$random.float":
		from, to, ok := floatRange(args)
		if !ok {
			return "", false
		}
		f := float32(from + d.float()*(to-from))
		return strconv.FormatFloat(float64(f), 'f', -1, 32), true
	case "$random.alphabetic", "$random.alphanumeric", "$random.hexadecimal":
		n, ok := oneInt(args)
		if !ok {
			return "", false
		}
		set := map[string]string{"$random.alphabetic": alpha, "$random.alphanumeric": alphaNum, "$random.hexadecimal": hexChars}[base]
		return d.str(set, n), true
	case "$random.email":
		if hasArgs {
			return "", false
		}
		t := strings.Split(tlds, ",")
		return d.str(alphaNum, 8+d.intN(10)) + "@" + d.str(alpha, 5) + "." + t[d.intN(len(t))], true
	}
	return "", false
}

func (d *Dynamic) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d *Dynamic) intN(n int) int {
	if n <= 0 {
		return 0
	}
	if d.Rand != nil {
		return d.Rand.IntN(n)
	}
	return rand.IntN(n)
}

func (d *Dynamic) float() float64 {
	if d.Rand != nil {
		return d.Rand.Float64()
	}
	return rand.Float64()
}

func (d *Dynamic) str(set string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = set[d.intN(len(set))]
	}
	return string(b)
}

func (d *Dynamic) uuid() string {
	var b [16]byte
	for i := 0; i < 16; i += 8 {
		var u uint64
		if d.Rand != nil {
			u = d.Rand.Uint64()
		} else {
			u = rand.Uint64()
		}
		for j := 0; j < 8; j++ {
			b[i+j] = byte(u >> (8 * j))
		}
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// isoInstant formats t like java.time.Instant.toString: UTC, fraction omitted when
// zero, otherwise 3, 6 or 9 digits.
func isoInstant(t time.Time) string {
	t = t.UTC()
	s := t.Format("2006-01-02T15:04:05")
	ns := t.Nanosecond()
	switch {
	case ns == 0:
	case ns%1_000_000 == 0:
		s += fmt.Sprintf(".%03d", ns/1_000_000)
	case ns%1_000 == 0:
		s += fmt.Sprintf(".%06d", ns/1_000)
	default:
		s += fmt.Sprintf(".%09d", ns)
	}
	return s + "Z"
}

// splitCall splits "$f(a, b)" into "$f", ["a","b"], true.
func splitCall(name string) (string, []string, bool) {
	i := strings.IndexByte(name, '(')
	if i < 0 || !strings.HasSuffix(name, ")") {
		return name, nil, false
	}
	inner := strings.TrimSpace(name[i+1 : len(name)-1])
	var args []string
	if inner != "" {
		for _, a := range strings.Split(inner, ",") {
			args = append(args, strings.TrimSpace(a))
		}
	}
	return strings.TrimSpace(name[:i]), args, true
}

func intRange(args []string, defFrom, defTo int) (int, int, bool) {
	from, to := defFrom, defTo
	var err error
	switch len(args) {
	case 0:
	case 1:
		if to, err = strconv.Atoi(args[0]); err != nil {
			return 0, 0, false
		}
	case 2:
		if from, err = strconv.Atoi(args[0]); err != nil {
			return 0, 0, false
		}
		if to, err = strconv.Atoi(args[1]); err != nil {
			return 0, 0, false
		}
	default:
		return 0, 0, false
	}
	if to < from {
		return 0, 0, false
	}
	return from, to, true
}

func floatRange(args []string) (float64, float64, bool) {
	from, to := 0.0, 1000.0
	var err error
	switch len(args) {
	case 0:
	case 2:
		if from, err = strconv.ParseFloat(args[0], 64); err != nil {
			return 0, 0, false
		}
		if to, err = strconv.ParseFloat(args[1], 64); err != nil {
			return 0, 0, false
		}
	default:
		return 0, 0, false
	}
	return from, to, to >= from
}

func oneInt(args []string) (int, bool) {
	if len(args) != 1 {
		return 0, false
	}
	n, err := strconv.Atoi(args[0])
	return n, err == nil && n >= 0 && n <= 1<<16
}
