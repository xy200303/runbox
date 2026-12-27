package cli

import (
	"bytes"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type testPermissions struct {
	testUpgradePlatform
	protected string
	requests  int
}

func (p *testPermissions) NeedsElevation(system bool, writes ...string) bool {
	return system || slices.Contains(writes, p.protected)
}

func (p *testPermissions) RunElevated(args []string) error {
	p.requests++
	p.args = args
	return nil
}

func TestCommandPermissions(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("RUNBOX_TOKEN", "")
	protected, err := filepath.Abs("system config.env")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command string
		flags   string
		prompt  bool
	}{
		{"start", "", true}, {"stop", "", true}, {"restart", "", true},
		{"setup", "", true}, {"setup", "--no-restart --env-file=user.env", false},
		{"mode", "--no-restart", true}, {"mode server", "--env-file=user.env", false},
		{"mode server", "--env-file=user.env --restart", true},
		{"cluster init", "", true}, {"join", "--env-file=user.env --restart https://server.example", true},
		{"schedule", "off", true}, {"schedule", "on --env-file=user.env", false},
		{"mirror", "--env-only", true}, {"mirror", "--env-file=user.env --env-only", false},
		{"pull", "full", false}, {"pull", "toolbox --save=false", false},
		{"pull", "toolbox --save", true}, {"pull", "full --save --env-file=user.env", false},
		{"status", "", false}, {"doctor", "", false}, {"token", "", false},
		{"token create", "", false}, {"join-command", "", false}, {"relocate", "", false},
	} {
		t.Run(tc.command+" "+tc.flags, func(t *testing.T) {
			p := &testPermissions{protected: protected}
			fs := flag.NewFlagSet(tc.command, flag.ContinueOnError)
			fs.String("env-file", "system config.env", "")
			fs.String("daemon-json", "docker.json", "")
			fs.String("token", "", "")
			for _, name := range []string{"save", "restart", "no-restart", "env-only"} {
				fs.Bool(name, false, "")
			}
			if err := parseInterspersed(fs, strings.Fields(tc.flags)); err != nil {
				t.Fatal(err)
			}
			done, err := authorizeCommand(p, fs, io.Discard)
			if err != nil || done != tc.prompt || p.requests > 1 || (p.requests == 1) != tc.prompt {
				t.Fatalf("done=%v requests=%d error=%v", done, p.requests, err)
			}
			if done && fs.Lookup("env-file").Value.String() == protected && !slices.Contains(p.args, "--env-file="+protected) {
				t.Fatal("administrator process lost original configuration path")
			}
			if done && fs.NArg() != 0 && !slices.Equal(p.args[len(p.args)-fs.NArg():], fs.Args()) {
				t.Fatalf("missing positional arguments in %q", p.args)
			}
		})
	}
}

func TestScheduleDoesNotReportSuccessIfConfigWriteFails(t *testing.T) {
	for _, prefix := range [][]string{{"schedule"}, {"cluster", "schedule"}} {
		var out bytes.Buffer
		err := runCLI(append(prefix, "off", "--env-file", t.TempDir()), &out, &out)
		if err == nil || !strings.Contains(err.Error(), "persist scheduling policy") || out.Len() != 0 {
			t.Fatalf("write error should stop schedule before calling Admin: %v, %q", err, &out)
		}
	}
}

func TestConfigWritePreservesExistingKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runboxd.env")
	if err := os.WriteFile(path, []byte("\uFEFFRUNBOX_LANG=en\r\nRUNBOX_ADDR=:8111\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateEnvFile(path, map[string]string{"RUNBOX_LANG": "zh"}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "RUNBOX_LANG=zh\nRUNBOX_ADDR=:8111\n" {
		t.Fatalf("existing configuration was not preserved: %v, %q", err, raw)
	}
}

func TestTokenWithUnreadableConfiguration(t *testing.T) {
	t.Setenv("RUNBOX_TOKEN", "")
	args := []string{"token", "--raw", "--env-file", t.TempDir()}
	var out bytes.Buffer
	if err := runCLI(args, &out, &out); err == nil || !strings.Contains(err.Error(), "cannot read") || out.Len() > 0 {
		t.Fatalf("expected a configuration read error, got %v", err)
	}
	t.Setenv("RUNBOX_TOKEN", "credential-from-environment")
	if err := runCLI(args, &out, &out); err != nil || strings.TrimSpace(out.String()) != "credential-from-environment" {
		t.Fatalf("explicit authentication should work without local file access: %v", err)
	}
}
