package main

import (
	"context"
	"fmt"
	"runtime/debug"

	"github.com/matjam/osmium/installer/internal/answers"
	"github.com/matjam/osmium/installer/internal/demo"
	"github.com/matjam/osmium/installer/internal/install"
	"github.com/matjam/osmium/installer/internal/sysinfo"
	"github.com/matjam/osmium/installer/internal/tui"
)

// runDemo shows the TUI against pretend disks. The install it runs is
// demo.Installer, which executes nothing; no command runner exists in
// this path. The system readout is real where it can be read without
// root.
func runDemo(ctx context.Context, o options) error {
	info := sysinfo.Read(ctx, sysinfo.SystemPaths)
	catalog := answers.SystemCatalog()
	zones, keymaps := catalog.Timezones(), catalog.Keymaps()
	if len(zones) == 0 {
		zones = demo.Timezones
	}
	if len(keymaps) == 0 {
		keymaps = demo.Keymaps
	}
	feed := tui.NewLogFeed()
	fw := info.Firmware
	sim := &demo.Installer{
		Log:     feed,
		Encrypt: info.TPM2,
		SecureBoot: install.SecureBootResult{
			Capable:  fw.SecureBootCapable,
			Enrolled: fw.SetupMode,
		},
		Fail: o.demoFail,
	}
	out, err := tui.Run(ctx, tui.Config{
		Candidates: demo.Candidates(),
		Timezones:  zones,
		Keymaps:    keymaps,
		Encrypt:    sim.Encrypt,
		Install:    sim.Install,
		Version:    version(),
		Log:        feed,
		SysInfo:    func(context.Context) sysinfo.Info { return info },
		NoAnim:     o.noAnim,
		Palette:    o.palette,
		Demo:       true,
	})
	if err != nil {
		return err
	}
	if out.Err != nil {
		return out.Err
	}
	if out.Reboot {
		fmt.Println("osmium-install: demo: the real installer would reboot now.")
	}
	return nil
}

// version is the commit the installer was built from.
func version() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	var rev, dirty string
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+"
			}
		}
	}
	if len(rev) < 7 {
		return "dev"
	}
	return "r" + rev[:7] + dirty
}
