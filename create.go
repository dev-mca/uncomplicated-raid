package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	mountPattern = regexp.MustCompile(`^/[A-Za-z0-9/_.-]+$`)
	namePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,15}$`) // ext4 labels: 16 chars
)

// checkMountpoint accepts only a new or empty folder that fstab does not know.
func (s *System) checkMountpoint(mount string) error {
	if !mountPattern.MatchString(mount) || filepath.Clean(mount) != mount {
		return fmt.Errorf("%q is not a usable folder; use a full path like /data", mount)
	}
	if !namePattern.MatchString(filepath.Base(mount)) {
		return fmt.Errorf("the last part of %q must be 1-16 letters, digits, - or _", mount)
	}
	entries, err := os.ReadDir(mount)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty; its files would be hidden by the RAID", mount)
	}
	fstab, err := os.ReadFile(filepath.Join(s.EtcDir, "fstab"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(fstab), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && !strings.HasPrefix(f[0], "#") && f[1] == mount {
			return fmt.Errorf("%s is already used in /etc/fstab", mount)
		}
	}
	return nil
}

func (s *System) mdadmConf() string {
	if debian := filepath.Join(s.EtcDir, "mdadm"); isDir(debian) {
		return filepath.Join(debian, "mdadm.conf")
	}
	return filepath.Join(s.EtcDir, "mdadm.conf")
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// create builds a two-disk RAID 1 and mounts it permanently.
func (s *System) create(first, second, mount string, dryRun bool) error {
	if err := s.checkMountpoint(mount); err != nil {
		return err
	}
	a, err := s.emptyDisk(first)
	if err != nil {
		return err
	}
	b, err := s.emptyDisk(second)
	if err != nil {
		return err
	}
	if a.Path == b.Path {
		return errors.New("a mirror needs two different disks")
	}
	if a.Serial != "" && a.Serial == b.Serial {
		return fmt.Errorf("%s and %s report the same serial number, they may be the same disk", a.Path, b.Path)
	}
	name := filepath.Base(mount)
	device := "/dev/md/" + name
	if _, err := os.Lstat(device); err == nil {
		return fmt.Errorf("%s already exists; choose another folder name", device)
	}

	s.printf("RAID 1 (mirror): both disks hold the same data, one may fail.\n\n")
	s.printf("ALL DATA on these disks will be erased:\n  %s\n  %s\n", a.describe(), b.describe())
	s.printf("\nUsable space: about %s, mounted at %s\n", formatSize(min(a.Size, b.Size)), mount)
	if a.Size != b.Size {
		s.printf("Note: the disks differ in size, %s of the larger one stays unused.\n",
			formatSize(max(a.Size, b.Size)-min(a.Size, b.Size)))
	}

	steps := s.createSteps(a.Path, b.Path, name, device, mount)
	s.printPlan(steps)
	if dryRun {
		s.printf("\nDry run: nothing was changed.\n")
		return nil
	}
	if err := s.confirm("erase"); err != nil {
		return err
	}
	for _, d := range []Disk{a, b} {
		if err := s.recheck(d); err != nil {
			return err
		}
	}
	if err := s.runSteps(steps); err != nil {
		return fmt.Errorf("%w\n\nStopped. Nothing is undone automatically. Check with: uraid status\n"+
			"Files changed in /etc have a copy ending in .uraid-backup", err)
	}
	s.printf("\nDone. %s is ready to use.\n"+
		"The first sync runs in the background; follow it with: uraid status\n"+
		"RAID is not a backup: deleted files are gone on both disks.\n", mount)
	return nil
}

func (s *System) createSteps(a, b, name, device, mount string) []step {
	steps := []step{
		s.command("mdadm", "--create", device, "--run", "--level=1", "--raid-devices=2",
			"--metadata=1.2", "--bitmap=internal", a, b),
		s.command("mkfs.ext4", "-q", "-L", name, device),
		{"add the RAID to " + s.mdadmConf(), func() error {
			line, err := s.Run("mdadm", "--detail", "--brief", device)
			if err != nil {
				return err
			}
			return appendLine(s.mdadmConf(), strings.TrimSpace(line))
		}},
		{"add " + mount + " to /etc/fstab (with nofail, so a RAID problem cannot block booting)", func() error {
			uuid, err := s.Run("blkid", "-p", "-s", "UUID", "-o", "value", device)
			if err != nil {
				return err
			}
			if strings.TrimSpace(uuid) == "" {
				return errors.New("the new filesystem has no UUID")
			}
			return appendLine(filepath.Join(s.EtcDir, "fstab"),
				fmt.Sprintf("UUID=%s %s ext4 defaults,nofail 0 2", strings.TrimSpace(uuid), mount))
		}},
	}
	if s.HasCmd("update-initramfs") { // Debian/Ubuntu keep a copy of mdadm.conf there
		steps = append(steps, s.command("update-initramfs", "-u"))
	}
	return append(steps,
		s.command("systemctl", "daemon-reload"),
		step{"create the folder " + mount, func() error { return os.MkdirAll(mount, 0o755) }},
		s.command("mount", mount),
	)
}
