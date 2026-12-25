package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// Disk is one block device as reported by lsblk.
type Disk struct {
	Path        string   `json:"name"`
	Type        string   `json:"type"`
	Size        int64    `json:"size"`
	Model       string   `json:"model"`
	Serial      string   `json:"serial"`
	FSType      string   `json:"fstype"`
	Mountpoints []string `json:"mountpoints"`
	ReadOnly    bool     `json:"ro"`
	Children    []Disk   `json:"children"`
}

func (d Disk) describe() string {
	model, serial := strings.TrimSpace(d.Model), d.Serial
	if model == "" {
		model = "unknown model"
	}
	if serial == "" {
		serial = "unknown"
	}
	return fmt.Sprintf("%s  %s  %s  serial %s", d.Path, formatSize(d.Size), model, serial)
}

func formatSize(bytes int64) string {
	const unit = 1000
	value, suffixes := float64(bytes), []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for value >= unit && i < len(suffixes)-1 {
		value /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", value, suffixes[i])
}

func (s *System) listDisks() ([]Disk, error) {
	// lsblk shows cached data; let pending disk changes arrive first. If this
	// fails, the data may be old, but emptyDisk still reads the disk itself.
	_, _ = s.Run("udevadm", "settle", "--timeout=5")
	out, err := s.Run("lsblk", "--json", "--bytes", "--paths", "--tree",
		"--output", "NAME,TYPE,SIZE,MODEL,SERIAL,FSTYPE,MOUNTPOINTS,RO")
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Blockdevices []Disk `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		return nil, fmt.Errorf("cannot read lsblk output: %w", err)
	}
	return parsed.Blockdevices, nil
}

// devicePath turns "sdb", "/dev/sdb" or "/dev/disk/by-id/..." into "/dev/sdb".
func devicePath(name string) string {
	if !strings.Contains(name, "/") {
		name = "/dev/" + name
	}
	if resolved, err := filepath.EvalSymlinks(name); err == nil {
		return resolved
	}
	return name
}

// whyInUse returns why a disk must not be overwritten, or "" if it looks unused.
func (d Disk) whyInUse() string {
	switch {
	case d.Type != "disk":
		return "it is not a whole disk"
	case d.ReadOnly:
		return "it is read-only"
	case d.Size == 0:
		return "it has no size (empty card reader?)"
	case len(d.Children) > 0:
		return "it has partitions or is part of something else"
	case d.FSType != "":
		return "it contains " + d.FSType
	}
	for _, m := range d.Mountpoints {
		if m != "" {
			return "it is in use at " + m
		}
	}
	return ""
}

// emptyDisk finds a disk and refuses it unless it is unused and carries no
// known signature (filesystem, partition table, RAID, LVM, ...).
func (s *System) emptyDisk(name string) (Disk, error) {
	disks, err := s.listDisks()
	if err != nil {
		return Disk{}, err
	}
	path := devicePath(name)
	for _, d := range disks {
		if d.Path != path {
			continue
		}
		if reason := d.whyInUse(); reason != "" {
			return Disk{}, fmt.Errorf("refusing to use %s: %s (see README: reusing an old disk)", path, reason)
		}
		// lsblk relies on a cache; wipefs --no-act reads the disk itself.
		found, err := s.Run("wipefs", "--no-act", "--noheadings", "--output", "TYPE", path)
		if err != nil {
			return Disk{}, fmt.Errorf("cannot check %s for existing data: %w", path, err)
		}
		if types := strings.Fields(found); len(types) > 0 {
			return Disk{}, fmt.Errorf("refusing to use %s: it contains %s (see README: reusing an old disk)", path, strings.Join(types, ", "))
		}
		return d, nil
	}
	return Disk{}, fmt.Errorf("%s is not a whole disk on this machine (see: uraid status)", path)
}

// recheck makes sure that a disk is still the same and still empty after the
// user took time to confirm.
func (s *System) recheck(before Disk) error {
	now, err := s.emptyDisk(before.Path)
	if err != nil {
		return err
	}
	if now.Serial != before.Serial || now.Size != before.Size {
		return fmt.Errorf("%s changed while waiting, nothing was changed", before.Path)
	}
	return nil
}
