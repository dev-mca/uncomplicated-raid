package main

import (
	"errors"
	"fmt"
	"net/mail"
	"os"
	"strings"
)

// alerts makes mdadm's own monitor send mail when a disk fails.
func (s *System) alerts(address string) error {
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || strings.ContainsAny(address, " \t\r\n\"#") {
		return fmt.Errorf("%q is not a valid mail address", address)
	}
	if !s.HasCmd("sendmail") {
		return errors.New("this server cannot send mail yet (no sendmail command).\n" +
			"Install and set up a mail sender such as msmtp-mta first, then run this again")
	}
	path := s.mdadmConf()
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := backup(path); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(setMailAddress(string(old), address)), 0o644); err != nil {
		return err
	}
	if _, err := s.Run("systemctl", "restart", "mdmonitor.service"); err != nil {
		return err
	}
	if _, err := s.Run("mdadm", "--monitor", "--scan", "--oneshot", "--test"); err != nil {
		return err
	}
	s.printf("Alerts go to %s. A test mail per RAID was handed to sendmail.\n"+
		"Check that it arrives; only then can you rely on the alerts.\n", address)
	return nil
}

func setMailAddress(conf, address string) string {
	var lines []string
	for _, line := range strings.Split(strings.TrimRight(conf, "\n"), "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.EqualFold(f[0], "MAILADDR") {
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimLeft(strings.Join(append(lines, "MAILADDR "+address), "\n"), "\n") + "\n"
}
