package answers

import (
	"bufio"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// FSCatalog lists timezones and keymaps from the live system's data files.
type FSCatalog struct {
	zoneinfo fs.FS // rooted at /usr/share/zoneinfo
	keymaps  fs.FS // rooted at /usr/share/kbd/keymaps
}

// NewFSCatalog returns a catalog over the given trees. Tests pass fstest
// maps; the installer passes SystemCatalog().
func NewFSCatalog(zoneinfo, keymaps fs.FS) *FSCatalog {
	return &FSCatalog{zoneinfo: zoneinfo, keymaps: keymaps}
}

// SystemCatalog reads the standard Arch locations.
func SystemCatalog() *FSCatalog {
	return NewFSCatalog(os.DirFS("/usr/share/zoneinfo"), os.DirFS("/usr/share/kbd/keymaps"))
}

// HasTimezone reports whether name is a zone file under zoneinfo. Names
// are rejected if they try to leave the tree.
func (c *FSCatalog) HasTimezone(name string) bool {
	if !fs.ValidPath(name) || strings.HasPrefix(name, "posix/") || strings.HasPrefix(name, "right/") {
		return false
	}
	st, err := fs.Stat(c.zoneinfo, name)
	return err == nil && st.Mode().IsRegular()
}

// Timezones lists canonical zones from zone1970.tab plus UTC, sorted.
func (c *FSCatalog) Timezones() []string {
	zones := []string{"UTC"}
	f, err := c.zoneinfo.Open("zone1970.tab")
	if err != nil {
		return zones
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) >= 3 {
			zones = append(zones, fields[2])
		}
	}
	slices.Sort(zones)
	return slices.Compact(zones)
}

// HasKeymap reports whether a keymap called name exists.
func (c *FSCatalog) HasKeymap(name string) bool {
	return slices.Contains(c.Keymaps(), name)
}

// Keymaps lists console keymap names (file names without .map or
// .map.gz), sorted and de-duplicated. The include/ tree holds fragments,
// not keymaps, and is skipped.
func (c *FSCatalog) Keymaps() []string {
	var names []string
	_ = fs.WalkDir(c.keymaps, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && p == "include" {
			return fs.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		base := path.Base(p)
		for _, ext := range []string{".map.gz", ".map"} {
			if name, ok := strings.CutSuffix(base, ext); ok {
				names = append(names, name)
				break
			}
		}
		return nil
	})
	slices.Sort(names)
	return slices.Compact(names)
}
