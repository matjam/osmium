package tui

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/disk"
	"github.com/matjam/osmium/installer/internal/install"
	"github.com/matjam/osmium/installer/internal/sysinfo"
)

func key(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func typeText(m tea.Model, s string) tea.Model {
	for _, r := range s {
		m, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return m
}

// drain runs cmd and every command it leads to, feeding messages back,
// until nothing is left. Animation and clock ticks are dropped so it
// terminates.
func drain(t *testing.T, m tea.Model, cmd tea.Cmd) tea.Model {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		switch msg := msg.(type) {
		case nil:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			switch msg.(type) {
			case tickMsg, clockMsg, loadMsg:
				continue
			}
			var next tea.Cmd
			m, next = m.Update(msg)
			queue = append(queue, next)
		}
	}
	return m
}

func testConfig(install InstallFunc) Config {
	good := disk.Disk{Path: "/dev/vda", Type: "disk", Size: 32 << 30, Model: "QEMU", Children: []disk.Part{{Path: "/dev/vda1", Size: 1 << 30, FSType: "ntfs", Label: "Windows"}}}
	busy := disk.Disk{Path: "/dev/sda", Type: "disk", Size: 64 << 30}
	return Config{
		Candidates: []disk.Candidate{
			{Disk: busy, Problem: disk.ErrInUse},
			{Disk: good},
		},
		Timezones: []string{"Europe/London", "UTC"},
		Keymaps:   []string{"de-latin1", "us"},
		Encrypt:   true,
		Install:   install,
		NoAnim:    true,
		SysInfo:   func(context.Context) sysinfo.Info { return sysinfo.Info{} },
		Load:      func() sysinfo.Load { return sysinfo.Load{} },
	}
}

func TestFlow(t *testing.T) {
	var got answers.Answers
	var gotPassword string
	var progressSeen int
	inst := func(_ context.Context, a answers.Answers, progress func(string)) (install.Result, error) {
		got, gotPassword = a, string(a.Password)
		progress("Erasing")
		progress("Installing")
		progressSeen = 2
		return install.Result{Encrypted: true, RecoveryKey: "rk-123", Account: install.AccountResult{UserName: a.UserName}}, nil
	}
	var m tea.Model = newModel(context.Background(), testConfig(inst))

	// The first usable disk is preselected; the busy one above it is refused.
	if i := m.(model).disks.Index(); i != 1 {
		t.Fatalf("preselected disk %d, want 1", i)
	}
	m, _ = m.Update(key(tea.KeyUp))
	m, _ = m.Update(key(tea.KeyEnter))
	if mm := m.(model); mm.stage != stageDisk || !strings.Contains(mm.problem, "cannot be used") {
		t.Fatalf("busy disk accepted: stage %v, problem %q", mm.stage, mm.problem)
	}
	m, _ = m.Update(key(tea.KeyDown))
	m, _ = m.Update(key(tea.KeyEnter))
	if m.(model).stage != stageHostname {
		t.Fatalf("stage = %v, want hostname", m.(model).stage)
	}

	m = typeText(m, "Bad_Name")
	m, _ = m.Update(key(tea.KeyEnter))
	if m.(model).stage != stageHostname || m.(model).problem == "" {
		t.Fatal("invalid hostname accepted")
	}
	for range len("Bad_Name") {
		m, _ = m.Update(key(tea.KeyBackspace))
	}
	m = typeText(m, "box")
	m, _ = m.Update(key(tea.KeyEnter))
	if m.(model).stage != stageTimezone {
		t.Fatalf("stage = %v, want timezone", m.(model).stage)
	}

	m, _ = m.Update(key(tea.KeyEnter)) // UTC preselected
	m, _ = m.Update(key(tea.KeyEnter)) // us preselected
	if m.(model).stage != stageAccount {
		t.Fatalf("stage = %v, want account", m.(model).stage)
	}
	m = fillAccount(t, m)
	if m.(model).stage != stageConfirm {
		t.Fatalf("stage = %v, want confirm", m.(model).stage)
	}
	view := m.(model).render()
	if strings.Contains(view, flowPassword) {
		t.Error("confirmation screen shows the password")
	}
	for _, want := range []string{"/dev/vda", `ntfs "Windows"`, "permanently destroyed", "TPM2", "box", "UTC", "alice", "Alice Example"} {
		if !strings.Contains(view, want) {
			t.Errorf("confirmation screen lacks %q:\n%s", want, view)
		}
	}

	m = typeText(m, "yes")
	m, _ = m.Update(key(tea.KeyEnter))
	if m.(model).stage != stageConfirm {
		t.Fatal("install started without typing erase")
	}
	for range 3 {
		m, _ = m.Update(key(tea.KeyBackspace))
	}
	m = typeText(m, "erase")
	var cmd tea.Cmd
	m, cmd = m.Update(key(tea.KeyEnter))
	if m.(model).stage != stageInstalling {
		t.Fatalf("stage = %v, want installing", m.(model).stage)
	}
	m = drain(t, m, cmd)

	mm := m.(model)
	if mm.stage != stageDone || !mm.outcome.Installed {
		t.Fatalf("stage = %v, outcome %+v, err %v", mm.stage, mm.outcome, mm.err)
	}
	want := answers.Answers{Disk: "/dev/vda", Hostname: "box", Timezone: "UTC", Keymap: "us", ConfirmErase: "/dev/vda",
		UserName: "alice", RealName: "Alice Example"}
	if gotPassword != flowPassword {
		t.Errorf("install got password %q, want %q", gotPassword, flowPassword)
	}
	got.Password = nil
	if !reflect.DeepEqual(got, want) {
		t.Errorf("answers = %+v, want %+v", got, want)
	}
	if !bytes.Equal(mm.answers.Password, make([]byte, len(flowPassword))) {
		t.Error("password not wiped after the install")
	}
	if !strings.Contains(mm.render(), "Log in as alice") {
		t.Errorf("done screen does not name the account:\n%s", mm.render())
	}
	if progressSeen != 2 || len(mm.run.steps) != 2 {
		t.Errorf("steps = %+v", mm.run.steps)
	}
	if !strings.Contains(mm.render(), "rk-123") {
		t.Error("recovery key not shown")
	}
	m, _ = m.Update(key(tea.KeyEnter))
	if !m.(model).outcome.Reboot {
		t.Error("enter on the done screen does not reboot")
	}
}

const flowPassword = "s3cret pass"

// fillAccount drives the account screen from empty: refusals first, then
// a good account.
func fillAccount(t *testing.T, m tea.Model) tea.Model {
	t.Helper()
	enter := func() { m, _ = m.Update(key(tea.KeyEnter)) }
	tab := func() { m, _ = m.Update(key(tea.KeyTab)) }
	clear := func() {
		for range 40 {
			m, _ = m.Update(key(tea.KeyBackspace))
		}
	}
	expect := func(field int, problem string) {
		t.Helper()
		mm := m.(model)
		if mm.stage != stageAccount || mm.account.focus != field || !strings.Contains(mm.problem, problem) {
			t.Fatalf("stage %v, focus %d, problem %q; want account, focus %d, problem containing %q",
				mm.stage, mm.account.focus, mm.problem, field, problem)
		}
		if strings.Contains(mm.render(), flowPassword) {
			t.Fatal("the password is shown on screen")
		}
	}

	enter()
	expect(fieldUser, "Type a user name")
	m = typeText(m, "root")
	enter()
	expect(fieldUser, "belongs to the system")
	clear()
	m = typeText(m, "Alice")
	enter()
	expect(fieldUser, "lowercase")
	clear()
	m = typeText(m, "alice")
	enter() // to the real name
	m = typeText(m, "Alice Example")
	tab()
	enter()
	expect(fieldPass, "Type a password")
	m = typeText(m, flowPassword)
	enter() // to the confirmation
	enter()
	expect(fieldPass2, "again")
	m = typeText(m, flowPassword+"x")
	enter()
	// A mismatch empties both fields and starts again at the first.
	expect(fieldPass, "don't match")
	if mm := m.(model); mm.account.value(fieldPass) != "" || mm.account.value(fieldPass2) != "" {
		t.Fatal("password fields not cleared after a mismatch")
	}
	m = typeText(m, flowPassword)
	tab()
	m = typeText(m, flowPassword)
	enter()
	mm := m.(model)
	if mm.account.value(fieldPass) != "" || mm.account.value(fieldPass2) != "" {
		t.Error("password fields still hold the password after it was accepted")
	}
	// Back from the confirmation: the password must be typed again.
	m, _ = m.Update(key(tea.KeyEscape))
	if mm := m.(model); mm.stage != stageAccount || mm.answers.Password != nil || mm.account.focus != fieldPass ||
		mm.account.value(fieldUser) != "alice" {
		t.Fatalf("back to account: stage %v, focus %d, user %q", mm.stage, mm.account.focus, mm.account.value(fieldUser))
	}
	m = typeText(m, flowPassword)
	enter()
	m = typeText(m, flowPassword)
	enter()
	return m
}

func TestInstallFailureShown(t *testing.T) {
	boom := errors.New("pacstrap: exit status 1")
	inst := func(context.Context, answers.Answers, func(string)) (install.Result, error) {
		return install.Result{}, boom
	}
	mm := newModel(context.Background(), testConfig(inst))
	mm.stage = stageConfirm
	mm.confirm.Focus()
	mm.answers = answers.Answers{Disk: "/dev/vda", Hostname: "box", Timezone: "UTC", Keymap: "us"}
	var m tea.Model = mm
	m = typeText(m, "erase")
	var cmd tea.Cmd
	m, cmd = m.Update(key(tea.KeyEnter))
	m = drain(t, m, cmd)
	got := m.(model)
	if got.stage != stageFailed || !errors.Is(got.outcome.Err, boom) {
		t.Fatalf("stage %v, err %v", got.stage, got.outcome.Err)
	}
	if !strings.Contains(got.render(), "pacstrap: exit status 1") {
		t.Error("failure not shown")
	}
}

func TestQDoesNotQuit(t *testing.T) {
	var m tea.Model = newModel(context.Background(), testConfig(nil))
	if _, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"}); cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Error("q quits the disk list")
		}
	}
}

func TestCtrlCCancels(t *testing.T) {
	var m tea.Model = newModel(context.Background(), testConfig(nil))
	m, cmd := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !errors.Is(m.(model).outcome.Err, ErrCancelled) || cmd == nil {
		t.Error("ctrl+c did not cancel")
	}
}
