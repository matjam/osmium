// Package presets applies Osmium's systemd preset rules after package
// updates.
//
// The installer runs "systemctl preset-all" once. After that, a pacman hook
// ("osmium presets apply") keeps the machine in step with Osmium's preset
// files without undoing the administrator's own choices:
//
//   - a rule Osmium has never applied on this machine (a new line in an
//     Osmium preset file) is applied once;
//   - a unit file a transaction installs is preset if an Osmium rule names
//     it, so a service Osmium enables comes up enabled when the package
//     providing it arrives later;
//   - a rule already applied is not applied again on upgrades, so a unit
//     the administrator disabled stays disabled.
//
// Only Osmium's own preset files (names containing "osmium") are read, and
// only literal unit names are handled: systemd's own presets and glob
// rules are left to "systemctl preset-all".
package presets

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// Scope is where a unit runs: the system manager or every user's manager.
type Scope string

const (
	System Scope = "system"
	User   Scope = "user"
)

// Action is a preset verb.
type Action string

const (
	Enable  Action = "enable"
	Disable Action = "disable"
)

// Rule is one line of a preset file.
type Rule struct {
	Scope  Scope
	Action Action
	Unit   string
}

// Key is how a rule is recorded in the state file.
func (r Rule) Key() string { return fmt.Sprintf("%s %s %s", r.Scope, r.Action, r.Unit) }

// Paths are where presets and units live, relative to the root ("/" on a
// running system).
var (
	presetDirs = map[Scope]string{System: "usr/lib/systemd/system-preset", User: "usr/lib/systemd/user-preset"}
	unitDirs   = map[Scope]string{System: "usr/lib/systemd/system", User: "usr/lib/systemd/user"}
)

// StateFile records the rules applied so far.
const StateFile = "var/lib/osmium/presets"

// ParseRules reads the rules of one preset file. The first rule for a unit
// wins within the file, as in systemd. Globs and instance lists are skipped.
func ParseRules(scope Scope, r io.Reader) ([]Rule, error) {
	var rules []Rule
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		act, unit := Action(fields[0]), fields[1]
		if act != Enable && act != Disable {
			continue
		}
		if strings.ContainsAny(unit, "*?[") || seen[unit] {
			continue
		}
		seen[unit] = true
		rules = append(rules, Rule{Scope: scope, Action: act, Unit: unit})
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read preset file: %w", err)
	}
	return rules, nil
}

// TouchedUnits returns the units among pacman hook targets (paths relative
// to the root, as pacman passes them): unit files directly in the system or
// user unit directory. Drop-in files and directories are ignored.
func TouchedUnits(targets []string) map[Rule]bool {
	out := map[Rule]bool{}
	for _, t := range targets {
		t = strings.TrimPrefix(strings.TrimSpace(t), "/")
		for scope, dir := range unitDirs {
			if path.Dir(t) != dir {
				continue
			}
			name := path.Base(t)
			if strings.Contains(name, ".") && !strings.HasSuffix(name, ".d") && !strings.HasSuffix(name, ".wants") && !strings.HasSuffix(name, ".requires") {
				out[Rule{Scope: scope, Unit: name}] = true
			}
		}
	}
	return out
}

// Plan returns the rules to apply now: those not yet applied and those
// whose unit was just installed, among the rules whose unit exists.
// Rules come in preset-file order; a unit named twice keeps its first rule.
func Plan(rules []Rule, applied map[string]bool, touched map[Rule]bool, exists func(Rule) bool) []Rule {
	var out []Rule
	seen := map[Rule]bool{}
	for _, r := range rules {
		u := Rule{Scope: r.Scope, Unit: r.Unit}
		if seen[u] {
			continue
		}
		seen[u] = true
		if !exists(r) {
			continue
		}
		if !applied[r.Key()] || touched[u] {
			out = append(out, r)
		}
	}
	return out
}

// Systemctl runs systemctl with args.
type Systemctl func(ctx context.Context, args ...string) error

// Apply runs "systemctl preset" for the planned rules, grouped by scope.
// root is passed as --root unless it is "/".
func Apply(ctx context.Context, root string, plan []Rule, run Systemctl) error {
	var errs []error
	for _, scope := range []Scope{System, User} {
		var units []string
		for _, r := range plan {
			if r.Scope == scope {
				units = append(units, r.Unit)
			}
		}
		if len(units) == 0 {
			continue
		}
		args := []string{}
		if root != "/" {
			args = append(args, "--root="+root)
		}
		if scope == User {
			args = append(args, "--global")
		}
		args = append(args, "preset")
		args = append(args, units...)
		if err := run(ctx, args...); err != nil {
			errs = append(errs, fmt.Errorf("preset %s units: %w", scope, err))
		}
	}
	return errors.Join(errs...)
}

// ExecSystemctl runs the real systemctl, its output going to out.
func ExecSystemctl(out io.Writer) Systemctl {
	return func(ctx context.Context, args ...string) error {
		cmd := exec.CommandContext(ctx, "systemctl", args...)
		cmd.Stdout, cmd.Stderr = out, out
		return cmd.Run()
	}
}

// LoadRules reads every Osmium preset file under root, in file-name order.
func LoadRules(root string) ([]Rule, error) {
	var all []Rule
	for _, scope := range []Scope{System, User} {
		dir := filepath.Join(root, presetDirs[scope])
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("list presets: %w", err)
		}
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(a.Name(), b.Name()) })
		for _, e := range entries {
			if e.IsDir() || !strings.Contains(e.Name(), "osmium") || !strings.HasSuffix(e.Name(), ".preset") {
				continue
			}
			f, err := os.Open(filepath.Join(dir, e.Name()))
			if err != nil {
				return nil, fmt.Errorf("open preset: %w", err)
			}
			rules, err := ParseRules(scope, f)
			f.Close()
			if err != nil {
				return nil, fmt.Errorf("%s: %w", e.Name(), err)
			}
			all = append(all, rules...)
		}
	}
	return all, nil
}

// UnitExists reports whether a rule's unit file is installed under root.
func UnitExists(root string) func(Rule) bool {
	return func(r Rule) bool {
		_, err := os.Lstat(filepath.Join(root, unitDirs[r.Scope], r.Unit))
		return err == nil
	}
}

// Run is the pacman hook: read the targets, apply what is due and record
// it. The state file is locked for the whole run. A rule is recorded only
// once systemctl has applied it.
func Run(ctx context.Context, root string, targets []string, run Systemctl) ([]Rule, error) {
	rules, err := LoadRules(root)
	if err != nil {
		return nil, err
	}
	state := filepath.Join(root, StateFile)
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	f, err := os.OpenFile(state, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open state file: %w", err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, fmt.Errorf("lock %s: %w", state, err)
	}
	applied, err := readState(f)
	if err != nil {
		return nil, err
	}
	plan := Plan(rules, applied, TouchedUnits(targets), UnitExists(root))
	if err := Apply(ctx, root, plan, run); err != nil {
		return nil, err
	}
	for _, r := range plan {
		applied[r.Key()] = true
	}
	keys := make([]string, 0, len(applied))
	for k := range applied {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if err := f.Truncate(0); err != nil {
		return nil, fmt.Errorf("rewrite state file: %w", err)
	}
	if _, err := f.WriteAt([]byte(strings.Join(keys, "\n")+"\n"), 0); err != nil {
		return nil, fmt.Errorf("rewrite state file: %w", err)
	}
	return plan, f.Sync()
}

func readState(r io.Reader) (map[string]bool, error) {
	done := map[string]bool{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if k := strings.TrimSpace(sc.Text()); k != "" && !strings.HasPrefix(k, "#") {
			done[k] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read state file: %w", err)
	}
	return done, nil
}
