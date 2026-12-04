package disk

import (
	"errors"
	"testing"
)

const sampleLsblk = `{"blockdevices":[
 {"name":"/dev/vda","path":"/dev/vda","maj:min":"254:0","type":"disk","size":25769803776,"model":null,"serial":"x","tran":"virtio","rm":false,"ro":false,"fstype":null,"label":null,"mountpoints":[null],
  "children":[
   {"name":"/dev/vda1","path":"/dev/vda1","maj:min":"254:1","type":"part","size":1073741824,"fstype":"vfat","label":"ESP","mountpoints":[null]},
   {"name":"/dev/vda2","path":"/dev/vda2","maj:min":"254:2","type":"part","size":24000000000,"fstype":"crypto_LUKS","label":null,"mountpoints":[null],
    "children":[{"name":"/dev/mapper/root","path":"/dev/mapper/root","maj:min":"253:0","type":"crypt","size":24000000000,"fstype":"btrfs","label":"osmium","mountpoints":["/mnt","/mnt/home"]}]}
  ]},
 {"name":"/dev/sr0","path":"/dev/sr0","maj:min":"11:0","type":"rom","size":1344174080,"model":"QEMU DVD-ROM","tran":"sata","rm":true,"ro":false,"fstype":"iso9660","label":"OSMIUM_202612","mountpoints":["/run/archiso/bootmnt"]},
 {"name":"/dev/zram0","path":"/dev/zram0","maj:min":"252:0","type":"disk","size":4294967296,"mountpoints":["[SWAP]"]},
 {"name":"/dev/loop0","path":"/dev/loop0","maj:min":"7:0","type":"loop","size":17179869184,"fstype":null,"mountpoints":[]},
 {"name":"/dev/nvme0n1","path":"/dev/nvme0n1","maj:min":"259:0","type":"disk","size":2000398934016,"model":"Samsung SSD 990 PRO 2TB ","tran":"nvme","rm":false,"ro":false,"mountpoints":[],
  "children":[{"name":"/dev/nvme0n1p1","path":"/dev/nvme0n1p1","maj:min":"259:1","type":"part","size":2000397795328,"fstype":"ext4","label":"STORE","mountpoints":["/data"]}]}
]}`

func TestParseLsblk(t *testing.T) {
	disks, err := ParseLsblk([]byte(sampleLsblk))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, d := range disks {
		paths = append(paths, d.Path)
	}
	want := []string{"/dev/vda", "/dev/loop0", "/dev/nvme0n1"}
	if len(paths) != len(want) {
		t.Fatalf("disks = %v, want %v", paths, want)
	}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("disks = %v, want %v", paths, want)
		}
	}
	vda := disks[0]
	if vda.Transport != "virtio" || vda.Size != 25769803776 || len(vda.Children) != 2 {
		t.Errorf("vda parsed wrong: %+v", vda)
	}
	if got := vda.Children[1].Children[0].Mountpoint; len(got) != 2 || got[0] != "/mnt" {
		t.Errorf("nested mountpoints = %v", got)
	}
	if got := disks[2].Model; got != "Samsung SSD 990 PRO 2TB" {
		t.Errorf("model not trimmed: %q", got)
	}
	if got := disks[2].Describe(); got != "/dev/nvme0n1  Samsung SSD 990 PRO 2TB  1.8 TiB  nvme" {
		t.Errorf("Describe = %q", got)
	}
	if _, err := ParseLsblk([]byte("not json")); err == nil {
		t.Error("expected error for bad JSON")
	}
}

func TestContents(t *testing.T) {
	d := Disk{Children: []Part{
		{Path: "/dev/sda1", Size: 512 << 20, FSType: "vfat", Label: "EFI"},
		{Path: "/dev/sda2", Size: 100 << 30, FSType: "ntfs"},
		{Path: "/dev/sda3", Size: 1 << 30},
	}}
	got := d.Contents()
	want := []string{
		`/dev/sda1  512.0 MiB  vfat "EFI"`,
		"/dev/sda2  100.0 GiB  ntfs",
		"/dev/sda3  1.0 GiB  unknown contents",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, got[i], want[i])
		}
	}
	if got := (Disk{}).Contents(); len(got) != 1 {
		t.Errorf("empty disk contents = %v", got)
	}
}

func TestHumanSize(t *testing.T) {
	tests := []struct {
		in   uint64
		want string
	}{
		{0, "0 B"}, {1023, "1023 B"}, {1024, "1.0 KiB"}, {1536 << 20, "1.5 GiB"}, {2 << 40, "2.0 TiB"},
	}
	for _, tt := range tests {
		if got := HumanSize(tt.in); got != tt.want {
			t.Errorf("HumanSize(%d) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestAuthorize(t *testing.T) {
	loop := Disk{Path: "/dev/loop0", Type: "loop"}
	real := Disk{Path: "/dev/nvme0n1", Type: "disk"}
	tests := []struct {
		name string
		env  Environment
		d    Disk
		want error
	}{
		{"live real disk", Environment{Live: true}, real, nil},
		{"host no flag", Environment{}, loop, ErrNotLive},
		{"host flag loop", Environment{IKnowWhatImDoing: true}, loop, nil},
		{"host flag real disk", Environment{IKnowWhatImDoing: true}, real, ErrNotLoop},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Authorize(tt.env, tt.d)
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("Authorize = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestCheckErasable(t *testing.T) {
	big := uint64(MinSize)
	base := func() Disk {
		return Disk{Path: "/dev/vda", MajMin: "254:0", Type: "disk", Size: big, Children: []Part{
			{Path: "/dev/vda1", MajMin: "254:1"},
			{Path: "/dev/vda2", MajMin: "254:2"},
		}}
	}
	none := Usage{MountedMajMin: map[string]bool{}, Swaps: map[string]bool{}}
	tests := []struct {
		name   string
		mutate func(*Disk)
		usage  Usage
		want   error
	}{
		{"clean", func(*Disk) {}, none, nil},
		{"rom", func(d *Disk) { d.Type = "rom" }, none, ErrNotADisk},
		{"read-only", func(d *Disk) { d.ReadOnly = true }, none, ErrReadOnly},
		{"too small", func(d *Disk) { d.Size = big - 1 }, none, ErrTooSmall},
		{"partition mounted per lsblk", func(d *Disk) { d.Children[0].Mountpoint = []string{"/boot"} }, none, ErrInUse},
		{"partition mounted per mountinfo", func(*Disk) {}, Usage{MountedMajMin: map[string]bool{"254:2": true}}, ErrInUse},
		{"whole disk mounted", func(*Disk) {}, Usage{MountedMajMin: map[string]bool{"254:0": true}}, ErrInUse},
		{"btrfs partition mounted (anonymous dev)", func(*Disk) {}, Usage{MountedSources: map[string]bool{"/dev/vda2": true}}, ErrInUse},
		{"partition is swap", func(*Disk) {}, Usage{Swaps: map[string]bool{"/dev/vda2": true}}, ErrInUse},
		{"unlocked LUKS holder", func(d *Disk) {
			d.Children[1].Children = []Part{{Path: "/dev/mapper/root", MajMin: "253:0"}}
		}, none, ErrInUse},
		{"nested mount", func(d *Disk) {
			d.Children[1].Children = []Part{{Path: "/dev/mapper/root", MajMin: "253:0", Mountpoint: []string{"/mnt"}}}
		}, none, ErrInUse},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := base()
			tt.mutate(&d)
			err := CheckErasable(d, tt.usage)
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("CheckErasable = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestParseProc(t *testing.T) {
	mi, src := ParseMountinfo([]byte("22 1 0:21 / / rw shared:1 - btrfs /dev/vda2 rw\n36 22 254:1 / /boot rw - vfat /dev/vda1 rw\n"))
	if !mi["254:1"] || !mi["0:21"] || mi["254:2"] {
		t.Errorf("mountinfo maj:min = %v", mi)
	}
	if !src["/dev/vda2"] || !src["/dev/vda1"] || src["btrfs"] {
		t.Errorf("mountinfo sources = %v", src)
	}
	sw := ParseSwaps([]byte("Filename\tType\tSize\tUsed\tPriority\n/dev/zram0 partition 4194300 0 100\n"))
	if !sw["/dev/zram0"] || sw["Filename"] {
		t.Errorf("swaps = %v", sw)
	}
}
