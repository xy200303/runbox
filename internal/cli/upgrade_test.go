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
			if slices.Contains(tc.args, "--check") && (!strings.Contains(out.String(), "Target") || strings.Contains(out.String(), "Latest")) {
				t.Fatalf("explicit target reported as a discovered release: %s", out.String())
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

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestLatestReleaseLookup(t *testing.T) {
	t.Setenv("RUNBOX_GITEE_REPO", "owner/project")
	t.Setenv("RUNBOX_GITHUB_REPO", "other/project")
	const (
		cnWeb = "HEAD https://gitee.com/owner/project/releases/latest"
		cnAPI = "GET https://gitee.com/api/v5/repos/owner/project/releases/latest"
		ghWeb = "HEAD https://github.com/other/project/releases/latest"
		ghAPI = "GET https://api.github.com/repos/other/project/releases/latest"
	)
	type reply struct {
		request string
		status  int
		value   string
	}
	for _, tc := range []struct {
		name, mode, lang, mirror string
		replies                  []reply
	}{
		{"Gitee redirect avoids API quota", "auto", "zh-CN", "cn", []reply{
			{cnWeb, 302, "https://gitee.com/owner/project/releases/tag/v0.6.13"},
		}},
		{"explicit GitHub mirror", "global", "zh", "global", []reply{
			{ghWeb, 302, "/other/project/releases/tag/v0.6.13"},
		}},
		{"no HEAD support", "cn", "en", "cn", []reply{
			{cnWeb, 405, ""}, {cnAPI, 200, `{"tag_name":"0.6.13"}`},
		}},
		{"API quota exceeded", "auto", "zh", "global", []reply{
			{cnWeb, 503, ""}, {cnAPI, 403, "rate limit"}, {ghWeb, 302, "/other/project/releases/tag/v0.6.13"},
		}},
		{"untrusted redirect and invalid API tag", "auto", "en", "cn", []reply{
			{ghWeb, 302, "https://example.org/other/project/releases/tag/v9.0.0"},
			{ghAPI, 200, `{"tag_name":"v9.0.0/test"}`}, {cnWeb, 302, "/owner/project/releases/tag/v0.6.13"},
		}},
		{"wrong repository", "cn", "zh", "cn", []reply{
			{cnWeb, 302, "/owner/another/releases/tag/v9.0.0"}, {cnAPI, 200, `{"tag_name":"v0.6.13"}`},
		}},
		{"failures retain both sources", "auto", "zh", "", []reply{
			{cnWeb, 200, ""}, {cnAPI, 403, ""}, {ghWeb, 502, ""}, {ghAPI, 429, ""},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			transport := releaseTransport(func(req *http.Request) (*http.Response, error) {
				got := req.Method + " " + req.URL.String()
				if i >= len(tc.replies) || got != tc.replies[i].request {
					t.Fatalf("unexpected request %d: %s", i, got)
				}
				reply := tc.replies[i]
				i++
				res := &http.Response{Request: req, StatusCode: reply.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply.value))}
				if reply.status == 302 {
					res.Header.Set("Location", reply.value)
				}
				return res, nil
			})
			mirror, tag, err := detectMirrorAndLatestVersion(t.Context(), tc.mode, tc.lang, transport)
			if i != len(tc.replies) {
				t.Fatalf("got %d requests, want %d", i, len(tc.replies))
			}
			if tc.mirror == "" {
				if err == nil {
					t.Fatal("expected lookup failure")
				}
				for _, detail := range []string{"GitHub", "Gitee", "403", "429"} {
					if !strings.Contains(err.Error(), detail) {
						t.Fatalf("missing %s in error: %v", detail, err)
					}
				}
				return
			}
			if err != nil || mirror != tc.mirror || tag != "v0.6.13" {
				t.Fatalf("mirror=%q tag=%q error=%v", mirror, tag, err)
			}
		})
	}
}

func TestLatestReleaseCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	transport := releaseTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, req.Context().Err()
	})
	_, _, err := detectMirrorAndLatestVersion(ctx, "auto", "zh", transport)
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("calls=%d error=%v", calls, err)
	}
}
