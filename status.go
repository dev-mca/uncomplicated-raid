package main

import (
	"errors"
	"strings"
)

var errUnhealthy = errors.New("at least one RAID needs attention")

// status only reads. It returns errUnhealthy so that scripts can react.
func (s *System) status() error {
	disks, err := s.listDisks()
	if err != nil {
		return err
	}
	arrays, err := s.listArrays()
	if err != nil {
		return err
	}
	byPath := map[string]Disk{}
	mounts := map[string]string{}
	var index func([]Disk)
	index = func(list []Disk) {
		for _, d := range list {
			byPath[d.Path] = d
			mounts[d.Path] = strings.Trim(strings.Join(d.Mountpoints, " "), " ")
			index(d.Children)
		}
	}
	index(disks)

	healthy := true
	if len(arrays) == 0 {
		s.printf("No software RAID found.\n")
	}
	for _, a := range arrays {
		verdict := "OK"
		if !a.healthy() {
			verdict, healthy = "NEEDS ATTENTION", false
		}
		s.printf("%s  %s  %s", a.Path, strings.ToUpper(a.Level), verdict)
		if m := mounts[a.Path]; m != "" {
			s.printf("  mounted at %s", m)
		}
		s.printf("\n")
		if a.Degraded > 0 {
			s.printf("  %d of %d disks missing or not yet rebuilt\n", a.Degraded, a.Slots)
		}
		if a.busy() {
			s.printf("  %s: %d%%", a.Action, a.percent())
			if left := a.remaining(); left > 0 {
				s.printf(", about %s left", left)
			}
			s.printf("\n")
		}
		for _, m := range a.Members {
			d := byPath[m.Path]
			d.Path = m.Path
			s.printf("  %-12s %s\n", memberLabel(m), d.describe())
		}
	}

	s.printf("\nUnused disks:\n")
	found := false
	for _, d := range disks {
		if d.whyInUse() == "" {
			found = true
			s.printf("  %s\n", d.describe())
		}
	}
	if !found {
		s.printf("  none\n")
	}
	if !healthy {
		return errUnhealthy
	}
	return nil
}

func memberLabel(m Member) string {
	switch {
	case m.has("faulty"):
		return "FAILED"
	case m.has("in_sync"):
		return "ok"
	default:
		return "rebuilding"
	}
}
