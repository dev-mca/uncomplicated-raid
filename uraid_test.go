package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fixture is a fake machine: canned command output, recorded commands and
// temporary /sys and /etc folders.
type fixture struct {
	*System
	t        *testing.T
	commands []string
	disks    string            // lsblk "blockdevices" content
	wipefs   map[string]string // signatures found on a disk
	onRun    func(command string) error
	out      *strings.Builder
}

func newFixture(t *testing.T, input string) *fixture {
	f := &fixture{t: t, out: &strings.Builder{}, wipefs: map[string]string{}}
	f.disks = disk("sda", 1000, "A", "") + "," + disk("sdb", 1000, "B", "") + "," + disk("sdc", 1000, "C", "")
	f.System = &System{
		HasCmd: func(string) bool { return true },
		Sleep:  func(time.Duration) {},
		SysDir: t.TempDir(),
		EtcDir: t.TempDir(),
		In:     bufio.NewReader(strings.NewReader(input)),
		Out:    f.out,
	}
	f.Run = func(name string, args ...string) (string, error) {
		command := name + " " + strings.Join(args, " ")
		switch name {
		case "lsblk":
			return `{"blockdevices":[` + f.disks + `]}`, nil
		case "udevadm":
			return "", nil
		case "wipefs":
			return f.wipefs[args[len(args)-1]], nil
		}
		f.commands = append(f.commands, command)
		if f.onRun != nil {
			if err := f.onRun(command); err != nil {
				return "", err
			}
		}
		switch {
		case name == "blkid":
			return "1111-2222\n", nil
		case strings.HasPrefix(command, "mdadm --detail --brief"):
			return "ARRAY /dev/md/data UUID=aa:bb\n", nil
		}
		return "", nil
	}
	return f
}

func disk(name string, size int64, serial, extra string) string {
	return fmt.Sprintf(`{"name":"/dev/%s","type":"disk","size":%d,"serial":"%s","mountpoints":[null],"ro":false%s}`,
		name, size, serial, extra)
}

func (f *fixture) sysfs(array string, files map[string]string) {
	f.t.Helper()
	for name, content := range files {
		path := filepath.Join(f.SysDir, "block", array, "md", name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content+"\n"), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
}

func (f *fixture) mirror(degraded string, members map[string]string) {
	files := map[string]string{"level": "raid1", "array_state": "clean", "raid_disks": "2",
		"degraded": degraded, "sync_action": "idle", "sync_completed": "none", "component_size": "0"}
	for name, state := range members {
		files["dev-"+name+"/state"] = state
	}
	f.sysfs("md127", files)
}

func (f *fixture) wantRefused(err error, part string) {
	f.t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		f.t.Errorf("error = %v, want one containing %q", err, part)
	}
	if len(f.commands) > 0 {
		f.t.Errorf("commands ran although it was refused: %q", f.commands)
	}
}

func (f *fixture) wantOrder(commands ...string) {
	f.t.Helper()
	if got := strings.Join(f.commands, "\n"); got != strings.Join(commands, "\n") {
		f.t.Errorf("commands:\n%s\nwant:\n%s", got, strings.Join(commands, "\n"))
	}
}

func TestCreateRefusesDisksThatMayHoldData(t *testing.T) {
	cases := map[string]struct {
		sdb, signature, want string
	}{
		"partitions":       {disk("sdb", 1000, "B", `,"children":[{"name":"/dev/sdb1"}]`), "", "partitions"},
		"filesystem":       {disk("sdb", 1000, "B", `,"fstype":"ext4"`), "", "contains ext4"},
		"mounted":          {disk("sdb", 1000, "B", `,"mountpoints":["/home"]`), "", "in use at /home"},
		"read-only":        {disk("sdb", 1000, "B", `,"ro":true`), "", "read-only"},
		"partition":        {disk("sdb", 1000, "B", `,"type":"part"`), "", "not a whole disk"},
		"no size":          {disk("sdb", 0, "B", ""), "", "no size"},
		"hidden signature": {disk("sdb", 1000, "B", ""), "zfs_member\n", "contains zfs_member"},
		"same serial":      {disk("sdb", 1000, "A", ""), "", "same serial"},
		"unknown disk":     {disk("sdx", 1000, "B", ""), "", "not a whole disk on this machine"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "erase\n")
			f.disks = disk("sda", 1000, "A", "") + "," + c.sdb
			f.wipefs["/dev/sdb"] = c.signature
			f.wantRefused(f.create("sda", "sdb", "/uraid-test/data", false), c.want)
		})
	}
	t.Run("same disk twice", func(t *testing.T) {
		f := newFixture(t, "erase\n")
		f.wantRefused(f.create("sda", "/dev/sda", "/uraid-test/data", false), "two different disks")
	})
}

func TestCreateRefusesUnsafeFolders(t *testing.T) {
	used := t.TempDir()
	if err := os.WriteFile(filepath.Join(used, "file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for mount, want := range map[string]string{
		"data": "full path", "/": "full path", "/a b": "full path", "/a/../etc": "full path",
		"/data/": "full path", "/a-name-that-is-too-long": "1-16", used: "not empty", "/known": "/etc/fstab",
	} {
		f := newFixture(t, "erase\n")
		if err := os.WriteFile(filepath.Join(f.EtcDir, "fstab"), []byte("UUID=x /known ext4 defaults 0 2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.wantRefused(f.create("sda", "sdb", mount, false), want)
	}
}

func TestCreateChangesNothingWithoutConfirmation(t *testing.T) {
	for _, input := range []string{"", "\n", "yes\n", "ERASE\n"} {
		f := newFixture(t, input)
		f.wantRefused(f.create("sda", "sdb", "/uraid-test/data", false), "cancelled")
	}
	f := newFixture(t, "erase\n")
	if err := f.create("sda", "sdb", "/uraid-test/data", true); err != nil {
		t.Error(err)
	}
	f.wantOrder()
}

func TestCreateRefusesDiskSwappedDuringConfirmation(t *testing.T) {
	f := newFixture(t, "")
	f.In = bufio.NewReader(readerFunc(func(p []byte) (int, error) {
		f.disks = strings.Replace(f.disks, `"serial":"B"`, `"serial":"OTHER"`, 1)
		return copy(p, "erase\n"), nil
	}))
	f.wantRefused(f.create("sda", "sdb", "/uraid-test/data", false), "changed while waiting")
}

type readerFunc func([]byte) (int, error)

func (r readerFunc) Read(p []byte) (int, error) { return r(p) }

func TestCreateWritesConfigAndMounts(t *testing.T) {
	f := newFixture(t, "erase\n")
	fstab := filepath.Join(f.EtcDir, "fstab")
	if err := os.WriteFile(fstab, []byte("UUID=root / ext4 defaults 0 1"), 0o644); err != nil { // no final newline
		t.Fatal(err)
	}
	mount := filepath.Join(t.TempDir(), "data")
	if err := f.create("sda", "sdb", mount, false); err != nil {
		t.Fatal(err)
	}
	f.wantOrder(
		"mdadm --create /dev/md/data --run --level=1 --raid-devices=2 --metadata=1.2 --bitmap=internal /dev/sda /dev/sdb",
		"mkfs.ext4 -q -L data /dev/md/data",
		"mdadm --detail --brief /dev/md/data",
		"blkid -p -s UUID -o value /dev/md/data",
		"update-initramfs -u",
		"systemctl daemon-reload",
		"mount "+mount)
	got, _ := os.ReadFile(fstab)
	if want := "UUID=root / ext4 defaults 0 1\nUUID=1111-2222 " + mount + " ext4 defaults,nofail 0 2\n"; string(got) != want {
		t.Errorf("fstab = %q, want %q", got, want)
	}
	saved, _ := os.ReadFile(fstab + ".uraid-backup")
	if string(saved) != "UUID=root / ext4 defaults 0 1" {
		t.Errorf("backup = %q", saved)
	}
}

func TestCreateStopsAtFirstFailure(t *testing.T) {
	f := newFixture(t, "erase\n")
	f.onRun = func(command string) error {
		if strings.HasPrefix(command, "mkfs") {
			return errors.New("boom")
		}
		return nil
	}
	err := f.create("sda", "sdb", "/uraid-test/data", false)
	if err == nil || !strings.Contains(err.Error(), "step 2") || len(f.commands) != 2 {
		t.Errorf("err = %v, commands = %q", err, f.commands)
	}
}

func TestReplaceKeepsWorkingDiskUntilNewOneIsReady(t *testing.T) {
	f := newFixture(t, "replace\n")
	f.mirror("0", map[string]string{"sda": "in_sync", "sdb": "in_sync"})
	f.onRun = func(command string) error {
		if strings.Contains(command, "--with") {
			f.mirror("0", map[string]string{"sdb": "faulty", "sdc": "in_sync"})
		}
		return nil
	}
	if err := f.replace("sdb", "sdc", false); err != nil {
		t.Fatal(err)
	}
	f.wantOrder("mdadm /dev/md127 --add /dev/sdc",
		"mdadm /dev/md127 --replace /dev/sdb --with /dev/sdc",
		"mdadm /dev/md127 --remove /dev/sdb")
}

func TestReplaceFailedAndMissingDisk(t *testing.T) {
	for old, c := range map[string]struct {
		members map[string]string
		want    []string
	}{
		"sdb":     {map[string]string{"sda": "in_sync", "sdb": "faulty"}, []string{"mdadm /dev/md127 --remove /dev/sdb", "mdadm /dev/md127 --add /dev/sdc"}},
		"missing": {map[string]string{"sda": "in_sync"}, []string{"mdadm /dev/md127 --add /dev/sdc"}},
	} {
		f := newFixture(t, "replace\n")
		f.mirror("1", c.members)
		f.onRun = func(command string) error {
			if strings.Contains(command, "--add") {
				f.mirror("0", map[string]string{"sdc": "in_sync"})
			}
			return nil
		}
		if err := f.replace(old, "sdc", false); err != nil {
			t.Error(err)
		}
		f.wantOrder(c.want...)
	}
}

func TestReplaceRefusals(t *testing.T) {
	both := map[string]string{"sda": "in_sync", "sdb": "in_sync"}
	cases := map[string]struct {
		prepare  func(*fixture)
		old, new string
		want     string
	}{
		"last good copy":  {func(f *fixture) { f.mirror("1", map[string]string{"sda": "in_sync"}) }, "sda", "sdc", "only complete copy"},
		"not a member":    {func(f *fixture) { f.mirror("0", both) }, "sdc", "sdc", "not part of a RAID"},
		"nothing missing": {func(f *fixture) { f.mirror("0", both) }, "missing", "sdc", "no RAID is missing"},
		"failed disk still listed": {func(f *fixture) {
			f.mirror("1", map[string]string{"sda": "in_sync", "sdb": "faulty"})
		}, "missing", "sdc", "still listed"},
		"rebuild running": {func(f *fixture) {
			f.mirror("0", both)
			f.sysfs("md127", map[string]string{"sync_action": "resync", "sync_completed": "50 / 100"})
		}, "sdb", "sdc", "busy (resync, 50%)"},
		"too small": {func(f *fixture) {
			f.mirror("0", both)
			f.sysfs("md127", map[string]string{"component_size": "1"})
		}, "sdb", "sdc", "too small"},
		"other level": {func(f *fixture) {
			f.mirror("0", both)
			f.sysfs("md127", map[string]string{"level": "raid5"})
		}, "sdb", "sdc", "only replaces disks in raid1"},
		"new disk has data": {func(f *fixture) { f.mirror("0", both); f.wipefs["/dev/sdc"] = "gpt" }, "sdb", "sdc", "contains gpt"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "replace\n")
			c.prepare(f)
			f.wantRefused(f.replace(c.old, c.new, false), c.want)
		})
	}
}

func TestReplaceNeverRemovesOldDiskIfRebuildFails(t *testing.T) {
	for name, states := range map[string]map[string]string{
		"new disk breaks": {"sda": "in_sync", "sdb": "in_sync", "sdc": "faulty"},
		"rebuild stalls":  {"sda": "in_sync", "sdb": "in_sync", "sdc": "spare"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "replace\n")
			f.mirror("0", map[string]string{"sda": "in_sync", "sdb": "in_sync"})
			f.onRun = func(command string) error {
				if strings.Contains(command, "--with") {
					f.mirror("0", states)
				}
				return nil
			}
			if err := f.replace("sdb", "sdc", false); err == nil {
				t.Error("no error")
			}
			for _, c := range f.commands {
				if strings.Contains(c, "--remove") {
					t.Error("removed the old disk")
				}
			}
		})
	}
}

func TestStatus(t *testing.T) {
	f := newFixture(t, "")
	f.mirror("0", map[string]string{"sda": "in_sync", "sdb": "in_sync"})
	if err := f.status(); err != nil {
		t.Errorf("healthy: %v", err)
	}
	f = newFixture(t, "")
	f.mirror("1", map[string]string{"sda": "in_sync", "sdb": "faulty"})
	if err := f.status(); !errors.Is(err, errUnhealthy) {
		t.Errorf("degraded: %v", err)
	}
	for _, want := range []string{"NEEDS ATTENTION", "1 of 2 disks missing", "FAILED", "serial B"} {
		if !strings.Contains(f.out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, f.out)
		}
	}
}

func TestAlerts(t *testing.T) {
	f := newFixture(t, "")
	conf := filepath.Join(f.EtcDir, "mdadm.conf")
	if err := os.WriteFile(conf, []byte("HOMEHOST <system>\nMAILADDR root\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.wantRefused(f.alerts("a@b.c\nPROGRAM /bin/evil"), "not a valid")
	if err := f.alerts("me@example.com"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(conf)
	if want := "HOMEHOST <system>\nMAILADDR me@example.com\n"; string(got) != want {
		t.Errorf("conf = %q, want %q", got, want)
	}
	f = newFixture(t, "")
	f.HasCmd = func(string) bool { return false }
	f.wantRefused(f.alerts("me@example.com"), "cannot send mail")
}

func TestArguments(t *testing.T) {
	for _, c := range []struct {
		args string
		root bool
		want string
	}{
		{"create sda sdb /data", false, "needs root"},
		{"create sda sdb", true, "wrong arguments"},
		{"destroy", true, "wrong arguments"},
		{"create sda sdb /data --force", true, "unknown option"},
		{"alerts a@b.c --dry-run", true, "does not work"},
	} {
		f := newFixture(t, "erase\n")
		f.wantRefused(run(f.System, strings.Fields(c.args), c.root), c.want)
	}
}

func TestReplaceCanBeResumedAfterInterruption(t *testing.T) {
	f := newFixture(t, "")
	f.mirror("0", map[string]string{"sda": "in_sync", "sdb": "faulty", "sdc": "in_sync"})
	if err := f.replace("sdb", "sdc", false); err != nil {
		t.Fatal(err)
	}
	f.wantOrder("mdadm /dev/md127 --remove /dev/sdb")
}

func TestReplaceDoesNotMistakeExistingMemberForResume(t *testing.T) {
	for degraded, sdb := range map[string]string{"0": "in_sync", "1": "faulty"} {
		f := newFixture(t, "replace\n")
		f.disks = disk("sda", 1000, "A", `,"fstype":"linux_raid_member"`) + "," + disk("sdb", 1000, "B", "")
		f.mirror(degraded, map[string]string{"sda": "in_sync", "sdb": sdb})
		f.wantRefused(f.replace("sdb", "sda", false), "refusing to use /dev/sda")
	}
}
