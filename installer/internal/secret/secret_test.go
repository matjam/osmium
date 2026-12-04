package secret

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

const pw = "hunter2-Sekrit"

func TestNeverPrints(t *testing.T) {
	type holder struct {
		Name     string
		Password Secret
	}
	h := holder{Name: "alice", Password: Secret(pw)}
	var outs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
		outs = append(outs, fmt.Sprintf(verb, h), fmt.Sprintf(verb, h.Password))
	}
	outs = append(outs, fmt.Sprint(h.Password), fmt.Errorf("wrapped: %v", h).Error())

	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	log.Info("x", "password", h.Password, "holder", h)
	jlog := slog.New(slog.NewJSONHandler(&logBuf, nil))
	jlog.Info("x", "password", h.Password, "holder", h)
	outs = append(outs, logBuf.String())

	j, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	outs = append(outs, string(j))

	for _, o := range outs {
		if strings.Contains(o, pw) || strings.Contains(o, fmt.Sprintf("%x", pw)) {
			t.Errorf("password leaked: %s", o)
		}
	}
	if !strings.Contains(logBuf.String(), Redacted) {
		t.Errorf("log does not say %s: %s", Redacted, logBuf.String())
	}
}

func TestUnmarshal(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
		err  bool
	}{
		{"plain", `"abc def"`, "abc def", false},
		{"escapes", `"a\"b\\c\/d\n\t"`, "a\"b\\c/d\n\t", false},
		{"unicode", `"päss"`, "päss", false},
		{"raw utf8", `"päss€"`, "päss€", false},
		{"surrogate pair", `"😀"`, "😀", false},
		{"lone surrogate", `"\ud83dx"`, "�x", false},
		{"null", `null`, "", false},
		{"number", `12`, "", true},
		{"bad escape", `"\q"`, "", true},
		{"short unicode", `"\u12"`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s Secret
			err := json.Unmarshal([]byte(tt.in), &s)
			if (err != nil) != tt.err {
				t.Fatalf("err = %v, want error %v", err, tt.err)
			}
			if err == nil && string(s) != tt.want {
				t.Errorf("got %q, want %q", string(s), tt.want)
			}
			if err == nil && !tt.err && tt.in != "null" {
				// Must agree with encoding/json's own decoding.
				var ref string
				if json.Unmarshal([]byte(tt.in), &ref) == nil && ref != string(s) {
					t.Errorf("differs from encoding/json: %q vs %q", string(s), ref)
				}
			}
		})
	}
	// encoding/json checks the syntax before UnmarshalJSON sees it; the
	// decoder still refuses bad input on its own.
	for _, bad := range []string{`"\q"`, `"\u12"`, `"a`, "\"\x01\""} {
		if _, err := unquote([]byte(bad)); !errors.Is(err, errNotString) {
			t.Errorf("unquote(%q) error %v, want errNotString", bad, err)
		}
	}
}

func TestWipe(t *testing.T) {
	s := Secret(pw)
	alias := s[:4]
	s.Wipe()
	if !bytes.Equal(s, make([]byte, len(pw))) || alias[0] != 0 {
		t.Errorf("not wiped: %q", []byte(s))
	}
}
