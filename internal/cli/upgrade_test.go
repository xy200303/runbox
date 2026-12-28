package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xy200303/runbox/internal/cli/platform"
)

type testUpgradePlatform struct {
	platform.Adapter
	envFile string
	args    []string
	err     error
}

func (p *testUpgradePlatform) DefaultEnvFile() string            { return p.envFile }
func (*testUpgradePlatform) IsElevated() bool                    { return false }
func (*testUpgradePlatform) NeedsElevation(bool, ...string) bool { return true }
func (p *testUpgradePlatform) RunElevated(args []string) error {
	p.args = args
	return p.err
}

func TestUpgradeElevation(t *testing.T) {
	t.Chdir(t.TempDir())
	const env = "配置 & settings.env"
	const original = "RUNBOX_LANG=en\nRUNBOX_POOL_IMAGE=xy200303/runbox:v0.1.0\n"
	if err := os.WriteFile(env, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RUNBOX_MIRROR", "auto")
	for _, tc := range []struct {
		name      string
		args      []string
		prompt    bool
		result    error
		wantError string
	}{
		{"check only", []string{"--check", "--version", "v99.0.0", "--force", "--reconfigure"}, false, nil, ""},
		{"already installed", []string{"--version", version}, false, nil, ""},
		{"new version", []string{"--version", "99.0.0"}, true, nil, ""},
		{"reconfigure", []string{"--version", version, "--reconfigure"}, true, nil, ""},
		{"cancel", []string{"--version", version, "--force"}, true, context.Canceled, "canceled"},
		{"child failed", []string{"--version", "v99.0.0"}, true, errors.New("exit status 7"), "exit status 7"},
		{"invalid version", []string{"--force", "--version", "v1/../2"}, false, nil, "invalid release tag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &testUpgradePlatform{Adapter: platform.Current(), envFile: env, err: tc.result}
			var out bytes.Buffer
			err := runUpgrade(p, tc.args, nil, &out)
			if (err == nil) != (tc.wantError == "") || (err != nil && !strings.Contains(err.Error(), tc.wantError)) {
				t.Fatalf("error = %v, want %q", err, tc.wantError)
			}
			if (p.args != nil) != tc.prompt || (err != nil && strings.Contains(out.String(), "completed.")) {
				t.Fatalf("args = %q, output = %s", p.args, &out)
			}
			if got, err := os.ReadFile(env); err != nil || string(got) != original {
				t.Fatalf("parent modified configuration: %v", err)
			}
		})
	}

	p := &testUpgradePlatform{Adapter: platform.Current()}
	args := []string{"--version=99.0.0", "--env-file", env, "--force", "--reconfigure", "--no-restart"}
	if err := runUpgrade(p, args, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	absolute, err := filepath.Abs(env)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"upgrade", "--env-file=" + absolute, "--force=true", "--mirror=global", "--no-restart=true", "--reconfigure=true", "--version=v99.0.0"}
	if !slices.Equal(p.args, want) {
		t.Fatalf("elevated args = %q, want %q", p.args, want)
	}
}

func TestUpgradeDoesNotGuessUnreadableSettings(t *testing.T) {
	p := &testUpgradePlatform{Adapter: platform.Current(), envFile: t.TempDir()}
	var out bytes.Buffer
	if err := runUpgrade(p, []string{"--version", version}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if p.args != nil || strings.Contains(out.String(), ":8099") || !strings.Contains(out.String(), version) {
		t.Fatalf("unexpected elevation or guessed service details: %v %s", p.args, &out)
	}
}

func TestWindowsUpgradeRequiresChecksum(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	err := downloadAssetFromReleaseBase(t.Context(), server.URL, "runbox_windows_amd64.zip", filepath.Join(t.TempDir(), "upgrade.zip"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "missing SHA-256") {
		t.Fatalf("missing installer checksum: %v", err)
	}
}
