// uraid makes Linux software RAID 1 simple: it wraps mdadm, checks disks before
// touching them and shows every step.
package main

import (
	"errors"
	"fmt"
	"os"
)

const usage = `uraid - simple and careful software RAID 1 for Linux

  uraid status                          show RAIDs and unused disks
  uraid create <disk> <disk> <folder>   mirror two empty disks
  uraid replace <old> <new>             swap a disk ("missing" if the old one is gone)
  uraid alerts <mail address>           get a mail when a disk fails

Add --dry-run to create or replace to see the steps without changing anything.

Example: sudo uraid create sdb sdc /data
`

const (
	exitError     = 1
	exitUnhealthy = 2
)

var errUsage = errors.New("wrong arguments, see: uraid help")

func main() {
	err := run(realSystem(), os.Args[1:], os.Geteuid() == 0)
	switch {
	case err == nil:
	case errors.Is(err, errUnhealthy):
		os.Exit(exitUnhealthy)
	default:
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(exitError)
	}
}

func run(s *System, args []string, root bool) error {
	dryRun := false
	var words []string
	for _, arg := range args {
		switch {
		case arg == "--dry-run":
			dryRun = true
		case arg == "--help" || arg == "-h":
			words = []string{"help"}
		case len(arg) > 0 && arg[0] == '-':
			return fmt.Errorf("unknown option %s, see: uraid help", arg)
		default:
			words = append(words, arg)
		}
	}
	if len(words) == 0 || words[0] == "help" {
		s.printf("%s", usage)
		return nil
	}
	command, rest := words[0], words[1:]
	wanted := map[string]int{"status": 0, "create": 3, "replace": 2, "alerts": 1}
	count, known := wanted[command]
	if !known || len(rest) != count {
		return errUsage
	}
	if dryRun && command != "create" && command != "replace" {
		return fmt.Errorf("--dry-run does not work with %s", command)
	}
	if command == "status" {
		return s.status()
	}
	if !root {
		return fmt.Errorf("%s needs root, run it with sudo", command)
	}
	if !s.HasCmd("mdadm") {
		return errors.New("mdadm is not installed (sudo apt install mdadm)")
	}
	switch command {
	case "create":
		return s.create(rest[0], rest[1], rest[2], dryRun)
	case "replace":
		return s.replace(rest[0], rest[1], dryRun)
	default:
		return s.alerts(rest[0])
	}
}
