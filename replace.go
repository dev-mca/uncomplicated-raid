package main

import (
	"errors"
	"fmt"
	"time"
)

const (
	pollInterval = 2 * time.Second
	maxIdlePolls = 15 // 30 s without a running rebuild means that it stopped
	missingDisk  = "missing"
)

// replace swaps a member of a RAID 1 for an empty disk. A working old disk
// stays in the mirror until the new one is complete.
func (s *System) replace(old, replacement string, dryRun bool) error {
	array, oldPath, err := s.findArrayFor(old)
	if err != nil {
		return err
	}
	if array.Level != "raid1" {
		return fmt.Errorf("%s is %s; uraid only replaces disks in raid1", array.Path, array.Level)
	}
	if array.interruptedReplace(oldPath, devicePath(replacement)) {
		return s.finishReplace(array, oldPath, devicePath(replacement), dryRun)
	}
	if array.busy() {
		return fmt.Errorf("%s is busy (%s, %d%%); wait until it is finished", array.Path, array.Action, array.percent())
	}
	disk, err := s.emptyDisk(replacement)
	if err != nil {
		return err
	}
	if disk.Size < array.MemberSize {
		return fmt.Errorf("%s is too small: %s, needed %s", disk.Path, formatSize(disk.Size), formatSize(array.MemberSize))
	}
	steps, err := s.replaceSteps(array, oldPath, disk.Path)
	if err != nil {
		return err
	}

	s.printf("RAID:     %s\nOld disk: %s\nNew disk: %s\n", array.Path, s.describeOld(oldPath), disk.describe())
	s.printf("\nALL DATA on the new disk %s will be erased.\n", disk.Path)
	s.printPlan(steps)
	if dryRun {
		s.printf("\nDry run: nothing was changed.\n")
		return nil
	}
	if err := s.confirm("replace"); err != nil {
		return err
	}
	if err := s.recheck(disk); err != nil {
		return err
	}
	if err := s.runSteps(steps); err != nil {
		return fmt.Errorf("%w\n\nStopped. Do not unplug any disk. Check with: uraid status", err)
	}
	s.printReplaced(oldPath)
	return nil
}

// interruptedReplace reports whether replacement is already taking over from
// old, because an earlier uraid run was stopped while it was waiting.
func (a Array) interruptedReplace(old, replacement string) bool {
	m, ok := a.member(replacement)
	if !ok || m.has("faulty") {
		return false
	}
	oldMember, _ := a.member(old)
	return !m.has("in_sync") || (oldMember.has("faulty") && a.Degraded == 0)
}

// finishReplace waits for a running rebuild and then releases the old disk. It
// erases nothing, so it needs no confirmation.
func (s *System) finishReplace(array Array, old, replacement string, dryRun bool) error {
	steps := []step{s.waitStep(array.Path, replacement)}
	if _, listed := array.member(old); listed {
		steps = append(steps, s.command("mdadm", array.Path, "--remove", old))
	}
	s.printf("Continuing the replacement that is already under way.\n")
	if dryRun {
		s.printPlan(steps)
		return nil
	}
	if err := s.runSteps(steps); err != nil {
		return err
	}
	s.printReplaced(old)
	return nil
}

func (s *System) printReplaced(oldPath string) {
	s.printf("\nDone. The RAID is complete again.\n")
	if oldPath != missingDisk {
		s.printf("You can now remove the old disk: %s\nCompare the serial number before you unplug it.\n", s.describeOld(oldPath))
	}
}

func (s *System) waitStep(arrayPath, disk string) step {
	return step{"wait for the rebuild (after Ctrl+C it goes on; run the same command again to finish)",
		func() error { return s.waitForMember(arrayPath, disk) }}
}

func (s *System) describeOld(path string) string {
	disks, err := s.listDisks()
	if err == nil {
		for _, d := range disks {
			if d.Path == path {
				return d.describe()
			}
		}
	}
	return path
}

// findArrayFor returns the array that contains the disk. For "missing" it
// returns the only array that lacks a disk.
func (s *System) findArrayFor(old string) (Array, string, error) {
	arrays, err := s.listArrays()
	if err != nil {
		return Array{}, "", err
	}
	if old != missingDisk {
		path := devicePath(old)
		for _, a := range arrays {
			if _, ok := a.member(path); ok {
				return a, path, nil
			}
		}
		return Array{}, "", fmt.Errorf("%s is not part of a RAID (if the disk is gone, use: uraid replace missing <new>)", path)
	}
	var candidates []Array
	for _, a := range arrays {
		if a.Degraded > 0 {
			candidates = append(candidates, a)
		}
	}
	switch len(candidates) {
	case 0:
		return Array{}, "", errors.New("no RAID is missing a disk")
	case 1:
		for _, m := range candidates[0].Members {
			if m.has("faulty") {
				return Array{}, "", fmt.Errorf("the failed disk is still listed, use: uraid replace %s <new>", m.Path)
			}
		}
		return candidates[0], missingDisk, nil
	default:
		return Array{}, "", errors.New("several RAIDs are missing a disk; uraid cannot tell which one you mean")
	}
}

func (s *System) replaceSteps(array Array, old, new string) ([]step, error) {
	wait := s.waitStep(array.Path, new)
	add := s.command("mdadm", array.Path, "--add", new)
	remove := s.command("mdadm", array.Path, "--remove", old)

	if old == missingDisk {
		return []step{add, wait}, nil
	}
	member, _ := array.member(old)
	if member.has("faulty") {
		return []step{remove, add, wait}, nil
	}
	if array.Degraded > 0 {
		return nil, fmt.Errorf("refusing: %s holds the only complete copy of your data", old)
	}
	return []step{add, s.command("mdadm", array.Path, "--replace", old, "--with", new), wait, remove}, nil
}

func (s *System) waitForMember(arrayPath, disk string) error {
	idle, shown := 0, -1
	for {
		array, err := s.findArray(arrayPath)
		if err != nil {
			return err
		}
		m, ok := array.member(disk)
		if !ok || m.has("faulty") {
			return fmt.Errorf("the new disk %s failed during the rebuild", disk)
		}
		if m.has("in_sync") && !array.busy() {
			return nil
		}
		if array.busy() {
			idle = 0
			if p := array.percent(); p/5 != shown/5 || shown < 0 {
				shown = p
				s.printf("      %d%%, about %s left\n", p, array.remaining())
			}
		} else if idle++; idle > maxIdlePolls {
			return errors.New("the rebuild is not running")
		}
		s.Sleep(pollInterval)
	}
}

func (s *System) findArray(path string) (Array, error) {
	arrays, err := s.listArrays()
	if err != nil {
		return Array{}, err
	}
	for _, a := range arrays {
		if a.Path == path {
			return a, nil
		}
	}
	return Array{}, fmt.Errorf("%s disappeared", path)
}
