package tui

import (
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// LogFeed collects the install log as it is written so the progress screen
// can show its tail. It is an io.Writer; tee the install log into it.
// It keeps only the most recent lines.
type LogFeed struct {
	mu      sync.Mutex
	lines   []LogLine // ring buffer
	next    int       // index of the next slot
	total   int       // lines ever written
	partial []byte
	now     func() time.Time

	pkgTotal, pkgDone int
}

// LogLine is one line of the install log.
type LogLine struct {
	Seq  int
	At   time.Time
	Text string
}

const feedLines = 256

// NewLogFeed returns an empty feed.
func NewLogFeed() *LogFeed {
	return &LogFeed{lines: make([]LogLine, feedLines), now: time.Now}
}

// Write records complete lines; a trailing partial line waits for its end.
// Carriage returns end a line too, so progress meters don't pile up.
func (f *LogFeed) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.partial = append(f.partial, p...)
	for {
		i := strings.IndexAny(string(f.partial), "\r\n")
		if i < 0 {
			break
		}
		line := string(f.partial[:i])
		f.partial = f.partial[i+1:]
		f.add(line)
	}
	// A runaway line without a newline must not grow without bound.
	if len(f.partial) > 4096 {
		f.add(string(f.partial))
		f.partial = f.partial[:0]
	}
	return len(p), nil
}

var pkgCount = regexp.MustCompile(`^Packages \((\d+)\)`)

func (f *LogFeed) add(raw string) {
	s := sanitize(raw)
	if strings.TrimSpace(s) == "" {
		return
	}
	if m := pkgCount.FindStringSubmatch(s); m != nil {
		f.pkgTotal, _ = strconv.Atoi(m[1])
		f.pkgDone = 0
	}
	if strings.HasPrefix(s, "installing ") && strings.HasSuffix(s, "...") {
		f.pkgDone = min(f.pkgDone+1, max(f.pkgTotal, f.pkgDone+1))
	}
	f.lines[f.next] = LogLine{Seq: f.total, At: f.now(), Text: s}
	f.next = (f.next + 1) % len(f.lines)
	f.total++
}

// Tail returns up to n of the most recent lines, oldest first.
func (f *LogFeed) Tail(n int) []LogLine {
	f.mu.Lock()
	defer f.mu.Unlock()
	n = min(n, f.total, len(f.lines))
	out := make([]LogLine, n)
	for i := range n {
		out[i] = f.lines[(f.next-n+i+len(f.lines))%len(f.lines)]
	}
	return out
}

// Packages reports pacman's progress: packages installed so far and the
// number it said it would install (0 until it says).
func (f *LogFeed) Packages() (done, total int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pkgDone, f.pkgTotal
}

// Total is the number of lines written so far.
func (f *LogFeed) Total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.total
}

var escapeSeq = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(\x07|\x1b\\)?|[@-Z\\-_])`)

// sanitize removes terminal escape sequences and control characters, so
// command output cannot disturb the screen.
func sanitize(s string) string {
	s = escapeSeq.ReplaceAllString(s, "")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t':
			return ' '
		case unicode.IsControl(r), r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)
}

var logfmtPair = regexp.MustCompile(`(\w+)=("(?:[^"\\]|\\.)*"|\S*)`)

// prettyLog shortens the installer's own structured log lines
// (time=… level=INFO msg=run cmd="…") for the readout. Command output
// passes through unchanged. kind is "step", "run", "error" or "".
func prettyLog(s string) (text, kind string) {
	if !strings.HasPrefix(s, "time=") {
		return s, ""
	}
	kv := map[string]string{}
	var order []string
	for _, m := range logfmtPair.FindAllStringSubmatch(s, -1) {
		v := m[2]
		if uq, err := strconv.Unquote(v); err == nil {
			v = uq
		}
		kv[m[1]] = v
		order = append(order, m[1])
	}
	msg := kv["msg"]
	switch {
	case msg == "step":
		return "» " + kv["step"], "step"
	case msg == "run":
		return "$ " + strings.TrimSpace(kv["cmd"]), "run"
	}
	var b strings.Builder
	b.WriteString(msg)
	for _, k := range order {
		if k == "time" || k == "level" || k == "msg" {
			continue
		}
		b.WriteString(" " + k + "=" + kv[k])
	}
	if kv["level"] == "ERROR" || kv["level"] == "WARN" {
		return b.String(), "error"
	}
	return b.String(), ""
}
