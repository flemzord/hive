package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/flemzord/hive/internal/api"
	"github.com/gofrs/flock"
	"github.com/spf13/cobra"
)

var providers = []string{"claude", "codex", "pi"}

type setup struct {
	ctx               context.Context
	home, mode, agent string
	dry               bool
	owned             map[string]string
	state             map[string]map[string]string
	path              string
	out               io.Writer
	failed, changed   bool
	saveErr           error
}

func (a *app) setupCommand(mode string) *cobra.Command {
	var dry bool
	cmd := &cobra.Command{
		Use: mode + " [claude|codex|pi]...", ValidArgs: providers,
		Short: map[string]string{
			"install":   "Configure detected agents, including the Pi MCP Events npm extension",
			"doctor":    "Check workspace access and local agent integrations",
			"uninstall": "Remove integrations created by hive install",
		}[mode],
		Args: cobra.OnlyValidArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			if mode == "install" {
				for _, name := range args {
					if _, err := exec.LookPath(name); err != nil {
						return fmt.Errorf("%s is not on PATH", name)
					}
				}
			}
			s := &setup{ctx: cmd.Context(), mode: mode, dry: dry, home: home, out: cmd.OutOrStdout(), path: filepath.Join(home, ".agents", "hive", "integrations.json")}
			return s.execute(a, args)
		},
	}
	if mode != "doctor" {
		cmd.Flags().BoolVar(&dry, "dry-run", false, "Preview changes without modifying files or running agent commands")
	}
	return cmd
}

func (s *setup) execute(a *app, args []string) error {
	if !s.dry && s.mode != "doctor" {
		if err := unmanagedPath(s.path); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
			return err
		}
		lock := flock.New(s.path + ".lock")
		locked, err := lock.TryLock()
		if err != nil {
			return err
		}
		if !locked {
			return errors.New("another Hive integration change is in progress")
		}
		defer lock.Unlock()
	}
	s.state = map[string]map[string]string{}
	data, err := os.ReadFile(s.path)
	if err == nil {
		if json.Unmarshal(data, &s.state) != nil || s.state == nil {
			return errors.New("invalid Hive integration record: " + s.path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fmt.Fprintf(s.out, "Hive %s", s.mode)
	if s.dry {
		fmt.Fprint(s.out, " (dry run)")
	}
	fmt.Fprintln(s.out)
	if s.mode == "doctor" {
		s.workspace(a)
	}
	if s.mode != "uninstall" {
		s.selectAgent("shared")
		s.sharedSkill()
	}
	for _, name := range providers {
		if len(args) > 0 && !slices.Contains(args, name) {
			continue
		}
		s.selectAgent(name)
		path, err := exec.LookPath(name)
		if err != nil {
			status := "skipped"
			if len(args) > 0 || len(s.owned) > 0 {
				status = "error"
			}
			s.report("CLI", status, "not found on PATH")
			continue
		}
		if s.mode == "doctor" {
			if version, err := s.run(name, "--version"); err == nil {
				line, _, _ := strings.Cut(strings.TrimSpace(string(version)), "\n")
				path += " (" + line + ")"
			} else {
				s.report("CLI", "error", err.Error())
				continue
			}
		}
		s.report("CLI", "ok", path)
		switch name {
		case "claude":
			s.mcpServer()
			s.claudePlugin()
		case "codex":
			s.mcpServer()
			if s.mode == "doctor" {
				if err := s.codexCapabilities(); err != nil {
					s.report("Notifications", "warning", err.Error())
					continue
				}
			}
			if s.mode != "uninstall" {
				s.report("Notifications", "optional", "start hive codex and ask to listen for mentions (can start paid turns)")
			}
		case "pi":
			s.pi()
		}
		if s.saveErr != nil {
			return s.saveErr
		}
	}
	if s.mode == "uninstall" && len(args) == 0 {
		s.selectAgent("shared")
		s.sharedSkill()
	}
	if s.saveErr != nil {
		return s.saveErr
	}
	if s.failed {
		return errors.New("one or more Hive integration checks failed")
	}
	if !s.dry && s.mode != "doctor" && s.changed {
		fmt.Fprintln(s.out, "Restart affected agents to apply changes.")
	}
	return nil
}

func (s *setup) selectAgent(name string) {
	s.agent = name
	if s.state[name] == nil {
		s.state[name] = map[string]string{}
	}
	s.owned = s.state[name]
	fmt.Fprintf(s.out, "\n%s\n", name)
}

func (s *setup) workspace(a *app) {
	s.selectAgent("workspace")
	// Probe with the owner, without creating an agent for the doctor command.
	check := *a
	check.identity = IdentityOptions{Human: true, DevUser: a.identity.DevUser}
	conn, err := check.openConfigured()
	if err == nil {
		defer conn.Close()
		_, err = perform(s.ctx, conn, api.Request{Op: "state"})
	}
	if err != nil {
		s.report("Access", "error", err.Error())
	} else {
		s.report("Access", "ok", "workspace reachable as human")
		head, probeErr := perform(s.ctx, conn, api.Request{Op: "events", EventKind: "mention"})
		if probeErr != nil || head.Me == nil || head.Cursor == "" {
			s.report("Server events", "warning", "could not verify mention streaming, check hived 0.4.0 or later")
		} else {
			s.report("Server events", "ok", "mention cursor available")
		}
	}
	path, err := exec.LookPath("hive")
	if err != nil {
		s.report("Hive CLI", "error", "hive must be on PATH for MCP and monitors")
		return
	}
	s.report("Hive CLI", "ok", path)
	if _, err := s.run("hive", "events", "--help"); err != nil {
		s.report("Hive CLI", "error", "the hive command on PATH lacks events support, update it before using the Claude Code monitor")
	}
}

func (s *setup) report(component, status, detail string) {
	if status == "error" {
		s.failed = true
	}
	if s.out != nil {
		fmt.Fprintf(s.out, "  %-8s %-16s %s\n", status, component, detail)
	}
	// Save each completed change, so the next run can resume partial installs.
	if status == "changed" {
		s.changed = true
		s.save()
	}
}

func (s *setup) save() {
	if s.state != nil && !s.dry && s.mode != "doctor" && s.saveErr == nil {
		data, err := json.MarshalIndent(s.state, "", "  ")
		if err == nil {
			err = installFile(s.path, string(data)+"\n", true)
		}
		s.saveErr = err
	}
}

func (s *setup) run(name string, args ...string) ([]byte, error) {
	if s.saveErr != nil {
		return nil, s.saveErr
	}
	if s.dry {
		return nil, errors.New("agent execution disabled during dry run")
	}
	ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = s.home
	if name == "pi" {
		cmd.Env = append(cmd.Environ(), "npm_config_ignore_scripts=true")
	}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out, nil
}
