package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const sectorSize = 512

// Array is the live state of one Linux software RAID, read from /sys.
type Array struct {
	Path       string // /dev/md127
	Level      string // raid1
	State      string // clean, active, inactive, ...
	Slots      int
	Degraded   int
	Action     string // idle, resync, recover, check, ...
	Done       int64  // sectors
	Total      int64  // sectors
	SpeedKiB   int64  // per second
	MemberSize int64  // bytes needed on a new member, including RAID metadata
	Members    []Member
}

// Member is one disk (or partition) inside an array.
type Member struct {
	Path   string
	States []string
}

func (m Member) has(state string) bool {
	for _, s := range m.States {
		if s == state {
			return true
		}
	}
	return false
}

func (a Array) member(path string) (Member, bool) {
	for _, m := range a.Members {
		if m.Path == path {
			return m, true
		}
	}
	return Member{}, false
}

func (a Array) busy() bool { return a.Action != "" && a.Action != "idle" }

func (a Array) healthy() bool {
	if a.Degraded > 0 || a.State == "inactive" || a.State == "broken" || a.State == "clear" {
		return false
	}
	for _, m := range a.Members {
		if m.has("faulty") {
			return false
		}
	}
	return true
}

func (a Array) percent() int {
	if a.Total == 0 {
		return 0
	}
	return int(a.Done * 100 / a.Total)
}

func (a Array) remaining() time.Duration {
	if a.SpeedKiB == 0 {
		return 0
	}
	return time.Duration((a.Total-a.Done)*sectorSize/1024/a.SpeedKiB) * time.Second
}

func (s *System) listArrays() ([]Array, error) {
	dirs, err := filepath.Glob(filepath.Join(s.SysDir, "block", "md*", "md"))
	if err != nil {
		return nil, err
	}
	sort.Strings(dirs)
	var arrays []Array
	for _, dir := range dirs {
		a, err := readArray(dir)
		if err != nil {
			return nil, err
		}
		if a.State != "clear" { // "clear" is an unused md device
			arrays = append(arrays, a)
		}
	}
	return arrays, nil
}

func readArray(dir string) (Array, error) {
	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name)) // absent for some levels
		return strings.TrimSpace(string(b))
	}
	number := func(name string) int64 {
		n, _ := strconv.ParseInt(strings.Fields(read(name) + " 0")[0], 10, 64)
		return n
	}
	a := Array{
		Path:     "/dev/" + filepath.Base(filepath.Dir(dir)),
		Level:    read("level"),
		State:    read("array_state"),
		Slots:    int(number("raid_disks")),
		Degraded: int(number("degraded")),
		Action:   read("sync_action"),
		SpeedKiB: number("sync_speed"),
	}
	if a.State == "" {
		return Array{}, fmt.Errorf("cannot read the state of %s", a.Path)
	}
	fmt.Sscanf(read("sync_completed"), "%d / %d", &a.Done, &a.Total) // "none" when idle

	members, err := filepath.Glob(filepath.Join(dir, "dev-*"))
	if err != nil {
		return Array{}, err
	}
	var offset int64
	for _, m := range members {
		rel := filepath.Base(m)
		a.Members = append(a.Members, Member{
			Path:   "/dev/" + strings.ReplaceAll(strings.TrimPrefix(rel, "dev-"), "!", "/"),
			States: strings.Split(read(filepath.Join(rel, "state")), ","),
		})
		offset = max(offset, number(filepath.Join(rel, "offset")))
	}
	a.MemberSize = number("component_size")*1024 + offset*sectorSize
	return a, nil
}
