package answers

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

type fakeCatalog struct{}

func (fakeCatalog) HasTimezone(n string) bool { return n == "UTC" || n == "Europe/London" }
func (fakeCatalog) HasKeymap(n string) bool   { return n == "us" || n == "de-latin1" }

func valid() Answers {
	return Answers{Disk: "/dev/vda", Hostname: "box", Timezone: "UTC", Keymap: "us", ConfirmErase: "/dev/vda"}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    Answers
		wantErr bool
	}{
		{
			name: "full",
			in:   `{"disk":"/dev/vda","hostname":"box","timezone":"UTC","keymap":"us","confirm_erase":"/dev/vda","recovery_key_file":"/run/k","kernel_cmdline_extra":"console=ttyS0"}`,
			want: Answers{Disk: "/dev/vda", Hostname: "box", Timezone: "UTC", Keymap: "us", ConfirmErase: "/dev/vda", RecoveryKeyFile: "/run/k", KernelCmdlineExtra: "console=ttyS0"},
		},
		{name: "unknown field", in: `{"disk":"/dev/vda","dsik":"x"}`, wantErr: true},
		{name: "not json", in: `disk=/dev/vda`, wantErr: true},
		{name: "trailing data", in: `{"disk":"/dev/vda"} {}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse(strings.NewReader(tt.in))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Answers)
		want   []error
	}{
		{name: "valid", mutate: func(*Answers) {}},
		{name: "missing everything", mutate: func(a *Answers) { *a = Answers{} }, want: []error{ErrMissing}},
		{name: "uppercase hostname", mutate: func(a *Answers) { a.Hostname = "Box" }, want: []error{ErrHostname}},
		{name: "hostname leading hyphen", mutate: func(a *Answers) { a.Hostname = "-box" }, want: []error{ErrHostname}},
		{name: "hostname too long", mutate: func(a *Answers) { a.Hostname = strings.Repeat("a", 64) }, want: []error{ErrHostname}},
		{name: "unknown timezone", mutate: func(a *Answers) { a.Timezone = "Mars/Olympus" }, want: []error{ErrTimezone}},
		{name: "unknown keymap", mutate: func(a *Answers) { a.Keymap = "dvorak-martian" }, want: []error{ErrKeymap}},
		{name: "disk not in /dev", mutate: func(a *Answers) { a.Disk = "vda"; a.ConfirmErase = "vda" }, want: []error{ErrDisk}},
		{name: "erase not confirmed", mutate: func(a *Answers) { a.ConfirmErase = "" }, want: []error{ErrNotConfirmed}},
		{name: "confirmed other disk", mutate: func(a *Answers) { a.ConfirmErase = "/dev/sda" }, want: []error{ErrNotConfirmed}},
		{name: "cmdline newline", mutate: func(a *Answers) { a.KernelCmdlineExtra = "a\nb" }, want: []error{ErrCmdline}},
		{name: "two problems", mutate: func(a *Answers) { a.Hostname = "a_b"; a.Keymap = "zz" }, want: []error{ErrHostname, ErrKeymap}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := valid()
			tt.mutate(&a)
			err := a.Validate(fakeCatalog{})
			if len(tt.want) == 0 {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			for _, w := range tt.want {
				if !errors.Is(err, w) {
					t.Errorf("error %v does not wrap %v", err, w)
				}
			}
		})
	}
}

func TestFSCatalog(t *testing.T) {
	zi := fstest.MapFS{
		"UTC":            {Data: []byte("TZif")},
		"Europe/London":  {Data: []byte("TZif")},
		"posix/UTC":      {Data: []byte("TZif")},
		"zone1970.tab":   {Data: []byte("# comment\nGB\t+513030-0000731\tEurope/London\nUS\t+404251-0740023\tAmerica/New_York\tEastern\n")},
		"America/README": {Data: []byte("x")},
	}
	km := fstest.MapFS{
		"i386/qwerty/us.map.gz":        {Data: []byte{}},
		"i386/qwertz/de-latin1.map.gz": {Data: []byte{}},
		"sun/us.map":                   {Data: []byte{}},
		"include/qwerty-layout.inc":    {Data: []byte{}},
		"include/fake.map.gz":          {Data: []byte{}},
	}
	c := NewFSCatalog(zi, km)

	tzCases := []struct {
		name string
		zone string
		want bool
	}{
		{"utc", "UTC", true},
		{"region", "Europe/London", true},
		{"directory", "Europe", false},
		{"posix tree", "posix/UTC", false},
		{"escape", "../etc/passwd", false},
		{"missing", "Europe/Paris", false},
	}
	for _, tt := range tzCases {
		t.Run("tz "+tt.name, func(t *testing.T) {
			if got := c.HasTimezone(tt.zone); got != tt.want {
				t.Errorf("HasTimezone(%q) = %v, want %v", tt.zone, got, tt.want)
			}
		})
	}
	if got, want := strings.Join(c.Timezones(), ","), "America/New_York,Europe/London,UTC"; got != want {
		t.Errorf("Timezones = %s, want %s", got, want)
	}
	if got, want := strings.Join(c.Keymaps(), ","), "de-latin1,us"; got != want {
		t.Errorf("Keymaps = %s, want %s", got, want)
	}
	if !c.HasKeymap("us") || c.HasKeymap("fake") {
		t.Error("HasKeymap wrong")
	}
}
