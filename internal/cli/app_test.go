package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"charm.land/huh/v2"
	"charm.land/lipgloss/v2"

	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func TestRunboxCLIJoinDoctorPullAndStatus(t *testing.T) {
	var out bytes.Buffer
	if err := runCLI([]string{"version"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) == "" {
		t.Fatal("expected non-empty version")
	}

	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	out.Reset()
	err := runCLI([]string{
		"join", "https://primary.runbox.example:8099",
		"--token", "rbj_testtoken123",
		"--advertise", "https://worker1.runbox.example:8099",
		"--env-file", envPath,
	}, &out, &out)
	if err != nil {
		t.Fatalf("join failed: %v", err)
	}
	parsed := readEnvFile(envPath)
	if parsed["RUNBOX_ROLE"] != "worker" || parsed["RUNBOX_CONTROLLER_URL"] != "https://primary.runbox.example:8099" ||
		parsed["RUNBOX_ADVERTISE_URL"] != "https://worker1.runbox.example:8099" || parsed["RUNBOX_JOIN_TOKEN"] != "rbj_testtoken123" {
		t.Fatalf("unexpected env file contents: %+v", parsed)
	}

	pulled := false
	dockerSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/_ping":
			_, _ = w.Write([]byte("OK"))
		case r.URL.Path == "/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"Runtimes": map[string]any{"runc": struct{}{}, "runsc": struct{}{}}})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/images/create"):
			pulled = true
			_, _ = w.Write([]byte(`{"status":"Pull complete"}` + "\n"))
		case strings.HasPrefix(r.URL.Path, "/images/"):
			if !pulled {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"Id": "sha256:123"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer dockerSrv.Close()

	out.Reset()
	if err := runCLI([]string{"pull", "minimal", "--docker-socket", dockerSrv.URL, "--save", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("pull failed: %v", err)
	}
	if !pulled || !strings.HasSuffix(readEnvFile(envPath)["RUNBOX_POOL_IMAGE"], "-minimal") {
		t.Fatalf("expected minimal image pulled and saved, got %+v", readEnvFile(envPath))
	}

	out.Reset()
	if err := runCLI([]string{"doctor", "--docker-socket", dockerSrv.URL, "--env-file", envPath, "--json"}, &out, &out); err != nil {
		t.Fatalf("doctor failed: %v", err)
	}
	var rep doctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.DockerAvailable || !rep.GVisorReady || !rep.ImagePresent {
		t.Fatalf("unexpected doctor report: %+v", rep)
	}
}

func TestRunboxSinglePortSetupClusterAndSpaceTokens(t *testing.T) {
	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	var out bytes.Buffer

	// 1. Interactive `runbox setup`: Chinese (1) -> Single-host Server (1) -> single port :8099 -> enable /admin -> toolbox (2) -> warm=2 -> confirm (Y)
	zhServerInput := strings.Join([]string{
		"1", // Language: 简体中文
		"1", // Mode: server
		"",  // Unified listen: :8099
		"Y", // Enable /admin UI: yes
		"2", // Image: toolbox
		"2", // Warm standby pool: 2
		"Y", // Confirm
	}, "\n") + "\n"
	if err := runCLIWithInput([]string{"setup", "--env-file", envPath, "--no-restart"}, strings.NewReader(zhServerInput), &out, &out); err != nil {
		t.Fatalf("interactive setup (zh server) failed: %v\noutput:\n%s", err, out.String())
	}
	env1 := readEnvFile(envPath)
	if env1["RUNBOX_LANG"] != "zh" || env1["RUNBOX_ROLE"] != "server" || env1["RUNBOX_ADMIN_ADDR"] != "" ||
		env1["RUNBOX_WARM_POOL_SIZE"] != "2" || !strings.HasSuffix(env1["RUNBOX_POOL_IMAGE"], "-toolbox") || len(env1["RUNBOX_TOKEN"]) != 64 {
		t.Fatalf("unexpected server env after setup: %+v", env1)
	}
	masterTok := env1["RUNBOX_TOKEN"]

	// 2. `runbox token --raw` returns the single master RUNBOX_TOKEN
	out.Reset()
	if err := runCLI([]string{"token", "--raw", "--env-file", envPath}, &out, &out); err != nil || strings.TrimSpace(out.String()) != masterTok {
		t.Fatalf("token --raw mismatch: got %q err=%v", out.String(), err)
	}

	// 3. `runbox cluster init` enables cluster mode on server while preserving master RUNBOX_TOKEN!
	out.Reset()
	if err := runCLI([]string{"cluster", "init", "--advertise", "https://box1.example.com:8099", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("cluster init failed: %v", err)
	}
	env2 := readEnvFile(envPath)
	if env2["RUNBOX_ROLE"] != "server" || env2["RUNBOX_ADVERTISE_URL"] != "https://box1.example.com:8099" ||
		env2["RUNBOX_CONTROLLER_URL"] != "https://box1.example.com:8099" || env2["RUNBOX_TOKEN"] != masterTok {
		t.Fatalf("cluster init did not preserve master token or set URLs properly: %+v", env2)
	}

	// 4. Test `runbox token create|update|list|revoke`, `runbox join-command` and `runbox schedule off|on` against simulated single-port server!
	var drained, resumed, createdIsolated bool
	var createdName, createdDir string
	var updatedMem int64
	var revokedID string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+masterTok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/tokens":
			var g sandbox.TokenGrant
			_ = json.NewDecoder(r.Body).Decode(&g)
			createdName = g.Name
			createdDir = g.WorkspaceDir
			createdIsolated = g.Isolated
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(sandbox.IssuedToken{
				TokenInfo: sandbox.TokenInfo{ID: "tok_bi_1", TokenGrant: g},
				Token:     "rb_bi_secret123",
			})
		case r.Method == http.MethodPatch && r.URL.Path == "/admin/v1/tokens/bi":
			var p sandbox.SpacePatch
			_ = json.NewDecoder(r.Body).Decode(&p)
			if p.MemoryMB != nil {
				updatedMem = *p.MemoryMB
			}
			_ = json.NewEncoder(w).Encode(sandbox.TokenInfo{ID: "tok_bi_1", TokenGrant: sandbox.TokenGrant{SpaceSpec: sandbox.SpaceSpec{Name: "bi", MemoryMB: updatedMem}}})
		case r.Method == http.MethodGet && r.URL.Path == "/admin/v1/tokens":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tokens": []sandbox.TokenInfo{
					{ID: "tok_master", IsMaster: true, TokenGrant: sandbox.TokenGrant{SpaceSpec: sandbox.SpaceSpec{Name: "default"}}},
					{ID: "tok_bi_1", TokenGrant: sandbox.TokenGrant{SpaceSpec: sandbox.SpaceSpec{Name: "bi", WorkspaceDir: "/data/bi", Isolated: true, Image: "full"}}},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/admin/v1/tokens/bi":
			revokedID = "bi"
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/admin/v1/cluster/join":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"controller_url": "https://box1.example.com:8099",
				"token_id":       "join_1",
				"approval":       "auto",
				"enabled":        true,
				"can_reveal":     true,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/cluster/join/reveal":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token_id":   "join_1",
				"join_token": "rbj_live_secret_999",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/admin/v1/nodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]any{{
					"node_id":  "node_primary_abcdef012345",
					"endpoint": "https://box1.example.com:8099",
					"status":   "ready",
					"local":    true,
				}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/nodes/node_primary_abcdef012345/drain":
			drained = true
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/admin/v1/nodes/node_primary_abcdef012345/resume":
			resumed = true
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Create space token via CLI (auto-reads master RUNBOX_TOKEN from envPath!)
	out.Reset()
	if err := runCLI([]string{
		"token", "create", "bi",
		"--dir", "/data/bi",
		"--isolated",
		"--image", "full",
		"--cpus", "4",
		"--memory", "4096",
		"--env-file", envPath,
		"--url", srv.URL,
		"--raw",
	}, &out, &out); err != nil {
		t.Fatalf("token create bi failed: %v", err)
	}
	if strings.TrimSpace(out.String()) != "rb_bi_secret123" || createdName != "bi" || createdDir != "/data/bi" || !createdIsolated {
		t.Fatalf("unexpected token create result: out=%q name=%q dir=%q iso=%t", out.String(), createdName, createdDir, createdIsolated)
	}

	// Update space token via CLI
	out.Reset()
	if err := runCLI([]string{"token", "update", "bi", "--memory", "8192", "--idle-ttl", "30m", "--env-file", envPath, "--url", srv.URL}, &out, &out); err != nil || updatedMem != 8192 {
		t.Fatalf("token update bi failed: mem=%d err=%v", updatedMem, err)
	}

	// List & revoke space token via CLI
	out.Reset()
	if err := runCLI([]string{"token", "list", "--env-file", envPath, "--url", srv.URL}, &out, &out); err != nil || !strings.Contains(out.String(), "/data/bi") {
		t.Fatalf("token list failed: %v\n%s", err, out.String())
	}
	if err := runCLI([]string{"token", "revoke", "bi", "--env-file", envPath, "--url", srv.URL}, &out, &out); err != nil || revokedID != "bi" {
		t.Fatalf("token revoke bi failed: %v", err)
	}

	// Join-command and schedule off/on over single-port URL
	out.Reset()
	if err := runCLI([]string{"join-command", "--env-file", envPath, "--admin-url", srv.URL}, &out, &out); err != nil || !strings.Contains(out.String(), "rbj_live_secret_999") {
		t.Fatalf("join-command failed: %v\n%s", err, out.String())
	}
	if err := runCLI([]string{"schedule", "off", "--env-file", envPath, "--admin-url", srv.URL}, &out, &out); err != nil || !drained {
		t.Fatalf("schedule off failed: %v", err)
	}
	if err := runCLI([]string{"schedule", "on", "--env-file", envPath, "--admin-url", srv.URL}, &out, &out); err != nil || !resumed {
		t.Fatalf("schedule on failed: %v", err)
	}

	// 5. Interactive English `runbox mode` switching to worker
	enWorkerInput := strings.Join([]string{
		"3",                             // Mode: worker
		"https://box1.example.com:8099", // Server URL
		"rbj_worker_secret",             // Join token
		"https://box2.example.com:8099", // Worker URL
		"Y",                             // Confirm
	}, "\n") + "\n"
	out.Reset()
	if err := runCLIWithInput([]string{"mode", "--lang", "en", "--env-file", envPath, "--no-restart", "--skip-probe"}, strings.NewReader(enWorkerInput), &out, &out); err != nil {
		t.Fatalf("interactive mode (en worker) failed: %v", err)
	}
	env3 := readEnvFile(envPath)
	if env3["RUNBOX_LANG"] != "en" || env3["RUNBOX_ROLE"] != "worker" || env3["RUNBOX_JOIN_TOKEN"] != "rbj_worker_secret" || env3["RUNBOX_TOKEN"] != "" {
		t.Fatalf("unexpected worker env: %+v", env3)
	}

	// 6. Switch back to server via CLI flag with custom --port
	if err := runCLI([]string{"mode", "server", "--port", "18099", "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("mode server failed: %v", err)
	}
	env4 := readEnvFile(envPath)
	if env4["RUNBOX_ROLE"] != "server" || len(env4["RUNBOX_TOKEN"]) != 64 || env4["RUNBOX_ADDR"] != ":18099" || env4["RUNBOX_ADMIN_ADDR"] != "" {
		t.Fatalf("expected single-port server role with custom port, got %+v", env4)
	}
}

func TestPortConflictDetectionAndDockerMirrorMerge(t *testing.T) {
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	occupiedPort := blocker.Addr().(*net.TCPAddr).Port

	envPath := filepath.Join(t.TempDir(), "runboxd.env")
	var out bytes.Buffer
	wizardInput := strings.Join([]string{
		"1", // Mode: server
		"",  // Accept auto-shifted free port
		"Y", // Enable /admin
		"3", // Image: minimal
		"0", // Warm pool: 0
		"Y", // Confirm
	}, "\n") + "\n"
	err = runCLIWithInput([]string{
		"setup",
		"--lang", "zh",
		"--port", strconv.Itoa(occupiedPort),
		"--env-file", envPath,
		"--no-restart",
	}, strings.NewReader(wizardInput), &out, &out)
	if err != nil {
		t.Fatalf("setup with occupied port failed: %v\n%s", err, out.String())
	}
	saved := readEnvFile(envPath)
	_, chosenPort, nErr := normalizeListenAddr(saved["RUNBOX_ADDR"], "")
	if nErr != nil || chosenPort == occupiedPort {
		t.Fatalf("expected wizard to shift away from occupied port %d, got RUNBOX_ADDR=%q", occupiedPort, saved["RUNBOX_ADDR"])
	}
	if !strings.Contains(saved["RUNBOX_IMAGE_MIRRORS"], "docker.1ms.run") {
		t.Fatalf("expected Chinese setup to configure domestic RUNBOX_IMAGE_MIRRORS fallback, got %+v", saved)
	}

	// Identical --port and optional --admin-port must still be rejected.
	if err := runCLI([]string{"mode", "server", "--port", "19099", "--admin-port", "19099", "--env-file", envPath}, &out, &out); err == nil {
		t.Fatal("expected error when --port and --admin-port use the same TCP port")
	}

	// Non-destructive /etc/docker/daemon.json merge must preserve runtimes.runsc and other fields.
	daemonPath := filepath.Join(t.TempDir(), "daemon.json")
	initialJSON := `{"data-root":"/data/docker","runtimes":{"runsc":{"path":"/usr/local/bin/runsc"}},"registry-mirrors":["https://existing.mirror.local"]}`
	if err := os.WriteFile(daemonPath, []byte(initialJSON), 0644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := runCLI([]string{"mirror", "--daemon-json", daemonPath, "--env-file", envPath}, &out, &out); err != nil {
		t.Fatalf("runbox mirror failed: %v", err)
	}
	rawAfter, err := os.ReadFile(daemonPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawAfter, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["data-root"] != "/data/docker" || parsed["runtimes"] == nil {
		t.Fatalf("daemon.json merge lost existing keys: %s", string(rawAfter))
	}
}

var ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string {
	return ansiEscapeRe.ReplaceAllString(s, "")
}

func TestHuhV2SingleRailThemeAndTimelineAlignment(t *testing.T) {
	// 1. Verify active charm.land/huh/v2 Select, Input, and Confirm forms align every line onto column 2 ("  │  ")
	// and never emit Charm's default neon purple (#7571F9 -> 117;113;249) or hot pink (#F780E2 -> 247;128;226).
	tier := "full"
	selectForm := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().
			Title("选择默认沙箱容器镜像").
			Description("使用 ↑/↓ 选择预装运行环境，按 Enter 确认").
			Options(
				huh.NewOption("full      全功能 · Python / Node / 编译工具 / 中文 XeLaTeX / LibreOffice / 科学计算", "full"),
				huh.NewOption("toolbox   开发构建 · Python / Node / C/C++ 编译 / pytest / TypeScript / 代码检查", "toolbox"),
				huh.NewOption("minimal   轻量基础 · Python / Node.js / Git / ripgrep / PDF 文本提取", "minimal"),
			).
			Value(&tier),
	)).WithTheme(runboxHuhTheme()).WithWidth(92)
	selectForm.Init()

	rawView := selectForm.View()
	if strings.Contains(rawView, "117;113;249") || strings.Contains(rawView, "247;128;226") {
		t.Fatalf("unexpected legacy Charm neon purple/pink ANSI sequence in huh/v2 view:\n%q", rawView)
	}
	if strings.Contains(rawView, "15;23;42") || strings.Contains(rawView, "241;245;249") {
		t.Fatalf("unexpected hardcoded dark/light RGB ink foreground in huh/v2 view (breaks Windows ConPTY):\n%q", rawView)
	}

	plainView := stripANSI(rawView)
	lines := strings.Split(strings.TrimRight(plainView, "\n"), "\n")
	if len(lines) < 5 {
		t.Fatalf("expected multi-line select form view, got:\n%s", plainView)
	}
	hasSelectedArrow := false
	for idx, line := range lines {
		if !strings.HasPrefix(line, "  │") {
			t.Fatalf("line %d broke single-axis column-2 rail alignment: %q\nfull view:\n%s", idx, line, plainView)
		}
		if strings.Contains(line, "› full") {
			hasSelectedArrow = true
		}
	}
	if !hasSelectedArrow {
		t.Fatalf("expected '› full' active cursor indicator in select view:\n%s", plainView)
	}

	// 2. Verify timeline stepper + active prompt share the exact same column-2 rail and column-5 content start.
	pal := nativePalette()
	styledUI := uiStyles{
		title:  lipgloss.NewStyle().Foreground(pal.brand).Bold(true),
		ink:    lipgloss.NewStyle().Bold(true),
		label:  lipgloss.NewStyle().Foreground(pal.muted),
		rail:   lipgloss.NewStyle().Foreground(pal.rail),
		ok:     lipgloss.NewStyle().Foreground(pal.success).Bold(true),
		warn:   lipgloss.NewStyle().Foreground(pal.warn).Bold(true),
		err:    lipgloss.NewStyle().Foreground(pal.danger).Bold(true),
		muted:  lipgloss.NewStyle().Foreground(pal.muted),
		subtle: lipgloss.NewStyle().Foreground(pal.subtle),
		code:   lipgloss.NewStyle().Foreground(pal.brand),
	}

	var timeline bytes.Buffer
	styledUI.printRailHeader(&timeline, "Runbox Setup", "v0.6.0 · Linux/amd64", [][2]string{
		{"Service", "systemd"},
		{"Config", "/etc/runbox/runboxd.env"},
	})
	styledUI.printRailStep(&timeline, "界面语言", "简体中文")
	styledUI.printRailSection(&timeline, "检测到已安装最新版本 v0.6.0", [][2]string{
		{"当前角色", "server"},
		{"服务监听", ":8099"},
	})
	styledUI.printRailStep(&timeline, "执行操作", "重新配置")
	styledUI.printRailStep(&timeline, "部署模式", "单机服务 (server)")
	styledUI.printRailStep(&timeline, "监听地址", ":8099")
	styledUI.printRailStep(&timeline, "管理后台", "开启 (/admin)")
	styledUI.printRailNote(&timeline, false, "已检测到本机 Docker 镜像加速源 (https://mirror.ccs.tencentyun.com/)，将直接复用")
	timeline.WriteString(rawView + "\n")

	plainTimeline := strings.TrimSpace(stripANSI(timeline.String()))
	for idx, line := range strings.Split(plainTimeline, "\n") {
		if idx == 0 {
			// strings.TrimSpace strips leading spaces on the very first line (`┌  Runbox Setup...`)
			if !strings.HasPrefix(line, "┌  Runbox Setup") {
				t.Fatalf("unexpected header line: %q", line)
			}
			continue
		}
		if !strings.HasPrefix(line, "  │") && !strings.HasPrefix(line, "  ◇") && !strings.HasPrefix(line, "  ◆") && !strings.HasPrefix(line, "  ├") && !strings.HasPrefix(line, "  └") {
			t.Fatalf("timeline line %d misaligned from column-2 rail: %q\n%s", idx, line, plainTimeline)
		}
	}
	t.Logf("Rendered single-rail charm.land/huh/v2 preview:\n%s", timeline.String())
}

func TestDockerNativeMultiLayerPullPrinter(t *testing.T) {
	var ttyBuf bytes.Buffer
	onEvent, finish := newDockerNativePullPrinter(&ttyBuf, true)
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", ID: "v0.6.0", Status: "Pulling from xy200303/runbox"})
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", ID: "a2abf6c4d29d", Status: "Downloading", Progress: "[=====>     ]  10MB/20MB"})
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", ID: "4f4fb700ef54", Status: "Waiting"})
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", ID: "a2abf6c4d29d", Status: "Download complete"})
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", ID: "4f4fb700ef54", Status: "Pull complete"})
	onEvent(docker.PullEvent{Source: "xy200303/runbox:v0.6.0", Status: "Status: Downloaded newer image for xy200303/runbox:v0.6.0"})
	finish()

	raw := ttyBuf.String()
	if !strings.Contains(raw, "v0.6.0: Pulling from xy200303/runbox") ||
		!strings.Contains(raw, "a2abf6c4d29d: Downloading [=====>     ]  10MB/20MB") ||
		!strings.Contains(raw, "\x1b[2A\r\x1b[2Ka2abf6c4d29d: Download complete") {
		t.Fatalf("expected multi-line in-place Docker layer progress output, got:\n%q", raw)
	}
}
