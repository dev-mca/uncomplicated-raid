package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// System is everything uraid touches outside its own process. Tests replace
// the command runner and point the directories at temporary folders.
type System struct {
	Run    func(name string, args ...string) (string, error)
	HasCmd func(name string) bool
	Sleep  func(time.Duration)
	SysDir string // normally /sys
	EtcDir string // normally /etc
	In     *bufio.Reader
	Out    io.Writer
}

func realSystem() *System {
	return &System{
		Run:    runCommand,
		HasCmd: func(name string) bool { _, err := exec.LookPath(name); return err == nil },
		Sleep:  time.Sleep,
		SysDir: "/sys",
		EtcDir: "/etc",
		In:     bufio.NewReader(os.Stdin),
		Out:    os.Stdout,
	}
}

// runCommand never goes through a shell, so names cannot inject commands.
func runCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, detail)
	}
	return stdout.String(), nil
}

func (s *System) printf(format string, args ...any) { fmt.Fprintf(s.Out, format, args...) }

// confirm returns nil only if the user types exactly the given word.
func (s *System) confirm(word string) error {
	s.printf("\nType %q to continue, anything else cancels: ", word)
	answer, err := s.In.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if strings.TrimSpace(answer) != word {
		return errors.New("cancelled, nothing was changed")
	}
	return nil
}

// step is one visible action. A dry run prints the text without calling do.
type step struct {
	text string
	do   func() error
}

func (s *System) printPlan(steps []step) {
	s.printf("\nSteps:\n")
	for i, st := range steps {
		s.printf("  %d. %s\n", i+1, st.text)
	}
}

func (s *System) runSteps(steps []step) error {
	for i, st := range steps {
		s.printf("[%d/%d] %s\n", i+1, len(steps), st.text)
		if err := st.do(); err != nil {
			return fmt.Errorf("step %d of %d failed: %w", i+1, len(steps), err)
		}
	}
	return nil
}

func (s *System) command(name string, args ...string) step {
	return step{name + " " + strings.Join(args, " "), func() error {
		_, err := s.Run(name, args...)
		return err
	}}
}

// backup copies path to path.uraid-backup. A missing file needs no backup.
func backup(path string) error {
	old, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.WriteFile(path+".uraid-backup", old, 0o600)
}

// appendLine backs up path and adds one line, leaving all other lines alone.
func appendLine(path, line string) error {
	if err := backup(path); err != nil {
		return err
	}
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if len(old) > 0 && old[len(old)-1] != '\n' {
		line = "\n" + line
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(line + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
