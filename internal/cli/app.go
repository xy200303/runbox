// Command runbox manages a host runboxd installation, business space tokens,
// container images, self-upgrades and cluster membership across Linux, macOS and Windows.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

var version = sandbox.Version

// SetVersion configures the build-time CLI version string.
func SetVersion(v string) {
	if strings.TrimSpace(v) != "" {
		version = v
	}
}

// Run executes the Runbox CLI with the given arguments and I/O streams.
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return runCLIWithInput(args, stdin, stdout, stderr)
}

func runCLI(args []string, stdout, stderr io.Writer) error {
	return runCLIWithInput(args, nil, stdout, stderr)
}

func runCLIWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return nil
	}
	switch args[0] {
	case "version", "-version", "--version", "-v":
		fmt.Fprintln(stdout, version)
		return nil
	case "help", "-h", "--help":
		printUsage(stdout)
		return nil
	case "setup", "init":
		return cmdSetup(args[1:], stdin, stdout)
	case "upgrade", "update":
		return cmdUpgrade(args[1:], stdin, stdout)
	case "mode":
		return cmdMode(args[1:], stdin, stdout)
	case "cluster":
		return cmdCluster(args[1:], stdin, stdout)
	case "schedule":
		return cmdSchedule(args[1:], stdout)
	case "join-command":
		return cmdJoinCommand(args[1:], stdout)
	case "start", "stop", "restart":
		return cmdServiceAction(args[0], args[1:], stdout)
	case "logs":
		return cmdLogs(args[1:], stdout)
	case "status":
		return cmdStatus(args[1:], stdout)
	case "doctor":
		return cmdDoctor(args[1:], stdout)
	case "pull":
		return cmdPull(args[1:], stdout)
	case "mirror":
		return cmdMirror(args[1:], stdout)
	case "join":
		return cmdJoinWithInput(args[1:], stdin, stdout)
	case "relocate":
		return cmdRelocate(args[1:], stdout)
	case "token":
		return cmdToken(args[1:], stdout)
	default:
		printUsage(stderr)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func printUsage(w io.Writer) {
	plat := platform.Current()
	ui := newUIStyles(w)
	fmt.Fprintln(w, ui.title.Render(fmt.Sprintf("Runbox CLI v%s · %s/%s (%s)", strings.TrimPrefix(version, "v"), plat.OSName(), runtime.GOARCH, plat.ServiceBackend())))
	fmt.Fprintln(w, `
Usage: runbox <command> [options]

Setup, Upgrade & Cluster:
  setup          Interactive TUI wizard (language -> server/worker mode -> port & image)
  upgrade        In-place upgrade of Runbox host binaries & matching sandbox image
  mode           Switch service mode (server, worker) & port
  cluster        Manage cluster mode (init, join, join-command, schedule)
  join           Join this host as a cluster Worker
  join-command   Print ready-to-run Worker join commands
  schedule       Enable or pause local container scheduling on cluster master (on|off)

Service Lifecycle:
  start          Start the runboxd background service (`+plat.ServiceBackend()+`)
  stop           Stop the runboxd background service
  restart        Restart the runboxd background service
  status         Show styled daemon health, container pool and cluster nodes
  logs           View or follow (-f) runboxd daemon logs
  doctor         Inspect Docker Engine, system registry mirrors, gVisor and storage

Business Spaces, Tokens & Images:
  token          Show master RUNBOX_TOKEN, or create/list/update/rotate/revoke business space tokens
  pull           Pull or switch the sandbox container image via host Docker service
  mirror         Configure mainland China Docker Hub registry mirrors in daemon.json
  relocate       Live-migrate workspaces from one host node to another
  version        Print the installed Runbox version`)
}

func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" {
			out[k] = v
		}
	}
	return out
}

func updateEnvFile(path string, updates map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var lines []string
	seen := map[string]bool{}
	if raw, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
			if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
				if k, _, ok := strings.Cut(trimmed, "="); ok {
					k = strings.TrimSpace(k)
					if val, exists := updates[k]; exists {
						lines = append(lines, k+"="+val)
						seen[k] = true
						continue
					}
				}
			}
			lines = append(lines, line)
		}
	}
	keys := make([]string, 0, len(updates))
	for k := range updates {
		if !seen[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		lines = append(lines, k+"="+updates[k])
	}
	content := strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func resolveImageName(spec, ver string) string {
	v := strings.TrimPrefix(strings.TrimSpace(ver), "v")
	if v == "" || v == "dev" {
		v = sandbox.Version
	}
	switch strings.ToLower(strings.TrimSpace(spec)) {
	case "", "full":
		return "xy200303/runbox:v" + v
	case "minimal":
		return "xy200303/runbox:v" + v + "-minimal"
	case "toolbox":
		return "xy200303/runbox:v" + v + "-toolbox"
	default:
		return strings.TrimSpace(spec)
	}
}

func normalizeLocalURL(addr, fallback string) string {
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	a := strings.TrimSpace(addr)
	if a == "" {
		return fallback
	}
	if strings.HasPrefix(a, ":") {
		return "http://127.0.0.1" + a
	}
	if strings.HasPrefix(a, "0.0.0.0:") {
		return "http://127.0.0.1:" + strings.TrimPrefix(a, "0.0.0.0:")
	}
	return "http://" + a
}

// resolveAdminConnection resolves single-port :8099 (or optional separate RUNBOX_ADMIN_ADDR)
// and reads the master RUNBOX_TOKEN directly from runboxd.env so local CLI calls require zero manual token input.
func resolveAdminConnection(fileEnv map[string]string, urlFlag, adminURLFlag, tokenFlag string) (dataURL, adminURL, masterTok string) {
	dataURL = normalizeLocalURL(firstNonEmpty(urlFlag, os.Getenv("RUNBOX_URL"), fileEnv["RUNBOX_ADDR"]), "http://127.0.0.1:8099")
	rawAdmin := firstNonEmpty(adminURLFlag, os.Getenv("RUNBOX_ADMIN_URL"), fileEnv["RUNBOX_ADMIN_ADDR"])
	if rawAdmin != "" {
		adminURL = normalizeLocalURL(rawAdmin, dataURL)
	} else {
		adminURL = dataURL
	}
	masterTok = firstNonEmpty(tokenFlag, os.Getenv("RUNBOX_TOKEN"), fileEnv["RUNBOX_TOKEN"])
	return dataURL, adminURL, masterTok
}

func parseInterspersed(fs *flag.FlagSet, args []string) error {
	var flagsOnly, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flagsOnly = append(flagsOnly, a)
		if !strings.Contains(a, "=") {
			name := strings.TrimLeft(a, "-")
			if f := fs.Lookup(name); f != nil {
				if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
					if i+1 < len(args) {
						i++
						flagsOnly = append(flagsOnly, args[i])
					}
				}
			}
		}
	}
	return fs.Parse(append(flagsOnly, positional...))
}

func cmdStatus(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	urlFlag := fs.String("url", "", "runboxd listener URL")
	adminURLFlag := fs.String("admin-url", "", "optional separate management URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	dataURL, adminURL, masterTok := resolveAdminConnection(fileEnv, *urlFlag, *adminURLFlag, *tokenFlag)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	httpClient := &http.Client{Timeout: 5 * time.Second}
	var health sandbox.Health
	resp, err := httpClient.Get(dataURL + "/health")
	if err != nil {
		return fmt.Errorf("cannot reach runboxd at %s: %w", dataURL, err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&health)
	resp.Body.Close()

	readyStatus := "not_ready"
	if rResp, rErr := httpClient.Get(dataURL + "/ready"); rErr == nil {
		var rBody map[string]string
		_ = json.NewDecoder(rResp.Body).Decode(&rBody)
		rResp.Body.Close()
		if rBody["status"] != "" {
			readyStatus = rBody["status"]
		}
	}

	roleLabel := firstNonEmpty(fileEnv["RUNBOX_ROLE"], "server")
	if roleLabel == "standalone" || roleLabel == "primary" {
		roleLabel = "server"
	}

	report := struct {
		Platform string               `json:"platform"`
		Role     string               `json:"role"`
		DataURL  string               `json:"data_url"`
		AdminUI  string               `json:"admin_ui,omitempty"`
		Health   sandbox.Health       `json:"health"`
		Ready    string               `json:"ready"`
		Overview *sandbox.Overview    `json:"overview,omitempty"`
		Nodes    []sandbox.NodeStatus `json:"nodes,omitempty"`
	}{
		Platform: fmt.Sprintf("%s/%s (%s)", plat.OSName(), runtime.GOARCH, plat.ServiceBackend()),
		Role:     roleLabel,
		DataURL:  dataURL,
		Health:   health,
		Ready:    readyStatus,
	}
	if roleLabel != "worker" && fileEnv["RUNBOX_ADMIN_ENABLED"] != "false" {
		report.AdminUI = adminURL + "/admin/"
	}

	if masterTok != "" {
		if adm, aErr := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok}); aErr == nil {
			if ov, oErr := adm.Overview(ctx, nil); oErr == nil {
				report.Overview = &ov
			}
			isCluster := strings.TrimSpace(fileEnv["RUNBOX_ADVERTISE_URL"]) != "" ||
				strings.TrimSpace(fileEnv["RUNBOX_CONTROLLER_URL"]) != "" ||
				(report.Overview != nil && report.Overview.Node == nil)
			if isCluster {
				if nodes, nErr := adm.ListNodes(ctx); nErr == nil {
					report.Nodes = nodes
				}
			}
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}

	ui := newUIStyles(stdout)
	badge := ui.warn.Render("◐ " + health.Status + " · " + readyStatus)
	if readyStatus == "ready" {
		badge = ui.ok.Render("● " + health.Status + " · ready")
	}
	rows := [][2]string{
		{"Role", strings.ToUpper(report.Role) + "  (" + report.Platform + ")"},
		{"Daemon", fmt.Sprintf("%s  %s  v%s  uptime=%ds", dataURL, badge, strings.TrimPrefix(health.Version, "v"), health.UptimeSeconds)},
	}
	if report.AdminUI != "" {
		rows = append(rows, [2]string{"Admin UI", report.AdminUI})
	}
	if report.Overview != nil {
		rows = append(rows, [2]string{
			"Workload",
			fmt.Sprintf("running=%d  queued=%d  identities=%d  jobs=%d",
				report.Overview.Running, report.Overview.Queued, report.Overview.ActiveIdentities, report.Overview.RunningJobs),
		})
		if report.Overview.Node != nil && report.Overview.Node.Pool != nil {
			p := report.Overview.Node.Pool
			imgBadge := ui.warn.Render("pulling")
			if p.ImageReady {
				imgBadge = ui.ok.Render("ready")
			}
			rows = append(rows,
				[2]string{"Image", fmt.Sprintf("%s (%s, gVisor=%t)", p.Image, imgBadge, p.GVisorAvailable)},
				[2]string{"Pool", fmt.Sprintf("spaces/shared=%d  dedicated=%d  ephemeral=%d  warm=%d/%d", p.SharedReady, p.DedicatedActive, p.EphemeralActive, p.WarmStandby, p.WarmTarget)},
			)
		}
	}
	var nodeLines []string
	if len(report.Nodes) > 0 {
		nodeLines = append(nodeLines, ui.label.Render("Cluster Nodes:"))
		for _, n := range report.Nodes {
			st := ui.ok.Render(n.Status)
			if n.Status != "ready" {
				st = ui.warn.Render(n.Status)
			}
			nodeLines = append(nodeLines, fmt.Sprintf("  • %s  %s  sched=%t  %s  workspaces=%d",
				n.ID, st, n.Schedulable, n.Endpoint, n.Assignments))
		}
	}
	fmt.Fprintln(stdout, ui.renderCard("Runbox Status", rows, strings.Join(nodeLines, "\n")))
	return nil
}

type doctorReport struct {
	OS              string          `json:"os"`
	Arch            string          `json:"arch"`
	ServiceBackend  string          `json:"service_backend"`
	RootDir         string          `json:"root_dir"`
	RootExists      bool            `json:"root_exists"`
	DockerSocket    string          `json:"docker_socket"`
	DockerAvailable bool            `json:"docker_available"`
	RegistryMirrors []string        `json:"registry_mirrors,omitempty"`
	Runtimes        map[string]bool `json:"runtimes,omitempty"`
	GVisorReady     bool            `json:"gvisor_ready"`
	Image           string          `json:"image"`
	ImagePresent    bool            `json:"image_present"`
	Hints           []string        `json:"hints,omitempty"`
}

func cmdDoctor(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	dockerSock := fs.String("docker-socket", "", "Docker Engine socket, pipe or URL")
	rootDir := fs.String("root", "", "host workspace root")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	sock := firstNonEmpty(*dockerSock, os.Getenv("RUNBOX_DOCKER_SOCKET"), fileEnv["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
	root := firstNonEmpty(*rootDir, os.Getenv("RUNBOX_ROOT"), fileEnv["RUNBOX_ROOT"], plat.DefaultRootDir())
	image := firstNonEmpty(os.Getenv("RUNBOX_POOL_IMAGE"), fileEnv["RUNBOX_POOL_IMAGE"], resolveImageName("full", version))

	rep := doctorReport{
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		ServiceBackend: plat.ServiceBackend(),
		RootDir:        root,
		DockerSocket:   sock,
		Image:          image,
	}
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		rep.RootExists = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	dkr := docker.NewDockerClient(sock)
	if err := dkr.Ping(ctx); err == nil {
		rep.DockerAvailable = true
		if dInfo, rErr := dkr.InspectDaemon(ctx); rErr == nil {
			rep.Runtimes = dInfo.Runtimes
			rep.RegistryMirrors = dInfo.RegistryMirrors
			rep.GVisorReady = dInfo.Runtimes["runsc"] || dInfo.Runtimes["runbox-runsc"]
		}
		if present, iErr := dkr.ImageExists(ctx, image); iErr == nil {
			rep.ImagePresent = present
		}
	} else {
		rep.Hints = append(rep.Hints, "Start Docker Engine / Docker Desktop and verify access to "+sock)
	}
	if rep.DockerAvailable && !rep.ImagePresent {
		rep.Hints = append(rep.Hints, "Run 'runbox pull full' to pre-download "+image)
	}
	if rep.DockerAvailable && !rep.GVisorReady && runtime.GOOS == "linux" {
		rep.Hints = append(rep.Hints, "Optional gVisor: install runsc (--host-uds=create); see https://runbox.xyun.dev/guide/deploy")
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}

	ui := newUIStyles(stdout)
	mark := func(ok bool, t, f string) string {
		if ok {
			return ui.ok.Render("✓ " + t)
		}
		return ui.warn.Render("! " + f)
	}
	mirrorText := ui.muted.Render("default (Docker Hub + Runbox mirror fallback)")
	if len(rep.RegistryMirrors) > 0 {
		mirrorText = ui.ok.Render("✓ " + strings.Join(rep.RegistryMirrors, ", "))
	}
	rows := [][2]string{
		{"Platform", fmt.Sprintf("%s/%s (%s)", plat.OSName(), rep.Arch, rep.ServiceBackend)},
		{"Root", fmt.Sprintf("%s  %s", rep.RootDir, mark(rep.RootExists, "ready", "will be created on start"))},
		{"Docker", fmt.Sprintf("%s  %s", rep.DockerSocket, mark(rep.DockerAvailable, "connected", "unreachable"))},
		{"Mirrors", mirrorText},
		{"gVisor", mark(rep.GVisorReady, "runsc available", "optional (using hardened runc)")},
		{"Image", fmt.Sprintf("%s  %s", rep.Image, mark(rep.ImagePresent, "cached locally", "not cached yet"))},
	}
	var hintLines []string
	for _, h := range rep.Hints {
		hintLines = append(hintLines, ui.muted.Render("Hint: "+h))
	}
	fmt.Fprintln(stdout, ui.renderCard("Runbox Doctor", rows, strings.Join(hintLines, "\n")))
	return nil
}

func cmdPull(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	dockerSock := fs.String("docker-socket", "", "Docker Engine socket, pipe or URL")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China fallback mirrors if host Docker pull fails")
	mirrorsFlag := fs.String("mirrors", "", "optional comma-separated fallback registry mirror hosts")
	save := fs.Bool("save", false, "record RUNBOX_POOL_IMAGE in runboxd.env")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	tier := "full"
	if fs.NArg() > 0 {
		tier = fs.Arg(0)
	}
	fileEnv := readEnvFile(*envFile)
	sock := firstNonEmpty(*dockerSock, os.Getenv("RUNBOX_DOCKER_SOCKET"), fileEnv["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
	image := resolveImageName(tier, version)
	rawMirrors := firstNonEmpty(*mirrorsFlag, os.Getenv("RUNBOX_IMAGE_MIRRORS"), fileEnv["RUNBOX_IMAGE_MIRRORS"])
	mirrors := effectivePullMirrors(rawMirrors, *chinaMirror)

	ui := newUIStyles(stdout)
	dkr := docker.NewDockerClient(sock)
	if sysMirrors := inspectSystemDockerMirrors(sock); len(sysMirrors) > 0 {
		fmt.Fprintf(stdout, "%s Pulling %s via local Docker service (using system mirrors: %s)...\n",
			ui.title.Render("→"), image, strings.Join(sysMirrors, ", "))
	} else {
		fmt.Fprintf(stdout, "%s Pulling %s via local Docker service (%s)...\n", ui.title.Render("→"), image, sock)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	used, err := pullImageInteractive(ctx, dkr, image, mirrors, stdout)
	if err != nil {
		return err
	}
	if used != "" && used != image {
		fmt.Fprintf(stdout, "%s Image ready: %s (pulled via fallback mirror %s)\n", ui.ok.Render("✓"), image, used)
	} else {
		fmt.Fprintf(stdout, "%s Image ready: %s\n", ui.ok.Render("✓"), image)
	}
	if *save {
		updates := map[string]string{"RUNBOX_POOL_IMAGE": image}
		if *chinaMirror && strings.TrimSpace(fileEnv["RUNBOX_IMAGE_MIRRORS"]) == "" {
			updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(mirrors, ",")
		}
		if err := updateEnvFile(*envFile, updates); err != nil {
			return fmt.Errorf("update %s: %w", *envFile, err)
		}
		fmt.Fprintf(stdout, "%s Saved RUNBOX_POOL_IMAGE=%s in %s\n", ui.ok.Render("✓"), image, *envFile)
	}
	return nil
}

func cmdJoin(args []string, stdout io.Writer) error {
	return cmdJoinWithInput(args, nil, stdout)
}

func cmdJoinWithInput(args []string, stdin io.Reader, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	token := fs.String("token", "", "cluster join token (rbj_...)")
	advertise := fs.String("advertise", "", "this host's reachable HTTPS/HTTP URL (e.g. https://node-2.example.com:8099)")
	portFlag := fs.String("port", "", "listen port or host:port (e.g. 8099 or :18099)")
	addrFlag := fs.String("addr", "", "alias for --port")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	allowHTTP := fs.Bool("allow-http", false, "allow internal HTTP cluster URLs")
	restart := fs.Bool("restart", false, "restart runboxd service after writing configuration")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	existing := readEnvFile(*envFile)
	listenUpdates := map[string]string{}
	if err := applyListenFlags(listenUpdates, firstNonEmpty(*portFlag, *addrFlag), ""); err != nil {
		return err
	}
	bizPort := extractPortOrDefault(firstNonEmpty(listenUpdates["RUNBOX_ADDR"], existing["RUNBOX_ADDR"], ":8099"), 8099)

	controllerPositional := ""
	if fs.NArg() > 0 {
		controllerPositional = fs.Arg(0)
	}
	tokVal := strings.TrimSpace(*token)
	advVal := strings.TrimSpace(*advertise)
	if (controllerPositional == "" || tokVal == "" || advVal == "") && stdin != nil {
		p := newPrompter(stdin, stdout, firstNonEmpty(existing["RUNBOX_LANG"], "zh"))
		if controllerPositional == "" {
			controllerPositional = p.askLine(p.tr("主节点地址（如 https://box1.example.com:8099）", "Cluster Server URL"), existing["RUNBOX_CONTROLLER_URL"])
		}
		if tokVal == "" {
			tokVal = p.askLine(p.tr("集群 Join Token（形如 rbj_...）", "Cluster Join Token (rbj_...)"), "")
		}
		if advVal == "" {
			defAdv := ""
			if ip := detectHostIP(); ip != "" {
				defAdv = fmt.Sprintf("https://%s:%d", ip, bizPort)
			}
			advVal = p.askLine(p.tr("本机对外访问地址（供 SDK 直连）", "This Worker's reachable URL"), defAdv)
		}
	}
	if controllerPositional == "" || tokVal == "" || advVal == "" {
		return errors.New("usage: runbox join <server-url> --token <join-token> --advertise <this-host-url> [--port 8099] [--env-file ...] [--restart]")
	}
	useHTTP := *allowHTTP || strings.HasPrefix(controllerPositional, "http://") || strings.HasPrefix(advVal, "http://")
	ctrlURL, err := config.EndpointWithScheme(controllerPositional, useHTTP)
	if err != nil {
		return fmt.Errorf("server URL: %w", err)
	}
	advURL, err := config.EndpointWithScheme(advVal, useHTTP)
	if err != nil {
		return fmt.Errorf("advertise URL: %w", err)
	}
	if ctrlURL == advURL {
		return errors.New("worker advertise URL must differ from server URL")
	}
	updates := map[string]string{
		"RUNBOX_ROLE":           "worker",
		"RUNBOX_CONTROLLER_URL": ctrlURL,
		"RUNBOX_ADVERTISE_URL":  advURL,
		"RUNBOX_JOIN_TOKEN":     tokVal,
		"RUNBOX_POOL_ENABLED":   "true",
		"RUNBOX_TOKEN":          "",
		"RUNBOX_ADMIN_ADDR":     "",
		"RUNBOX_ADMIN_ENABLED":  "false",
	}
	for k, v := range listenUpdates {
		updates[k] = v
	}
	if *chinaMirror && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(docker.DefaultChinaRegistryMirrors, ",")
	}
	if useHTTP {
		updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
	}
	if err := updateEnvFile(*envFile, updates); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Configured %s as cluster worker joining %s (advertising %s)\n", *envFile, ctrlURL, advURL)
	if *restart {
		return serviceControl("restart", *envFile, stdout, true)
	}
	return nil
}

func cmdRelocate(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("relocate", flag.ContinueOnError)
	fromNode := fs.String("from", "", "source node ID (node_...)")
	toNode := fs.String("to", "", "optional destination node ID (auto-selected when empty)")
	namespace := fs.String("namespace", "", "optional space/namespace filter")
	identityHash := fs.String("identity", "", "optional 64-char identity hash")
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "server URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*fromNode) == "" {
		return errors.New("usage: runbox relocate --from <node_id> [--to <node_id>] [--namespace <space>] [--identity <hash>]")
	}
	fileEnv := readEnvFile(*envFile)
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, "", *adminURLFlag, *tokenFlag)
	if masterTok == "" {
		return errors.New("master RUNBOX_TOKEN required (configure in runboxd.env or pass --token)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	res, err := adm.MigrateWorkspaces(ctx, *fromNode, sandbox.WorkspaceMigration{
		TargetNodeID: strings.TrimSpace(*toNode),
		Namespace:    strings.TrimSpace(*namespace),
		IdentityHash: strings.TrimSpace(*identityHash),
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Migrated %d workspace(s) (%d bytes) from %s to %s\n", res.Moved, res.Bytes, res.SourceNodeID, res.TargetNodeID)
	return nil
}

func cmdToken(args []string, stdout io.Writer) error {
	plat := platform.Current()
	if len(args) > 0 {
		switch args[0] {
		case "create", "issue", "list", "ls", "update", "rotate", "revoke", "rm":
			return cmdTokenAdmin(args[0], args[1:], stdout)
		}
	}

	fs := flag.NewFlagSet("token", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	raw := fs.Bool("raw", false, "output only the raw master RUNBOX_TOKEN string")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, "", "", "")
	if *raw {
		if masterTok == "" {
			return fmt.Errorf("RUNBOX_TOKEN is empty in %s", *envFile)
		}
		fmt.Fprintln(stdout, masterTok)
		return nil
	}
	if masterTok == "" {
		return fmt.Errorf("no master RUNBOX_TOKEN configured in %s (worker nodes authenticate via cluster JWTs)", *envFile)
	}
	ui := newUIStyles(stdout)
	fmt.Fprintln(stdout, ui.renderCard("Runbox Master Token", [][2]string{
		{"Config", *envFile},
		{"Admin UI", adminURL + "/admin/"},
		{"RUNBOX_TOKEN", masterTok},
	}, ui.muted.Render("Tip: run 'runbox token create <space> [--dir ...] [--isolated]' to issue isolated business space tokens.")))
	return nil
}

func cmdTokenAdmin(sub string, args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("token "+sub, flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	urlFlag := fs.String("url", "", "runboxd server URL")
	adminURLFlag := fs.String("admin-url", "", "optional separate management URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")

	dirFlag := fs.String("dir", "", "custom host workspace directory for this business space (e.g. /data/bi)")
	isolatedFlag := fs.String("isolated", "", "run a dedicated container for this space (true/false, or bare --isolated)")
	isolationFlag := fs.String("isolation", "", "default container tier: shared, dedicated, or ephemeral")
	imageFlag := fs.String("image", "", "sandbox image: full, toolbox, minimal, or custom image ref")
	cpusFlag := fs.Float64("cpus", -1, "container CPU limit (e.g. 4)")
	memoryFlag := fs.Int64("memory", -1, "container memory limit in MiB (e.g. 4096)")
	pidsFlag := fs.Int64("pids", -1, "container PIDs limit (e.g. 256)")
	netNoneFlag := fs.String("network-none", "", "disable container network (true/false, or bare --network-none)")
	runtimeFlag := fs.String("runtime", "", "OCI runtime: runc or runsc")
	idleTTLFlag := fs.String("idle-ttl", "", "container idle sleep duration (e.g. 30m or 1800s)")
	timeoutFlag := fs.String("timeout", "", "default command timeout (e.g. 60s)")
	maxUploadFlag := fs.String("max-upload", "", "max upload size (e.g. 100MiB)")
	retentionFlag := fs.String("retention", "", "workspace retention duration (e.g. 7d)")
	ttlFlag := fs.Duration("ttl", 0, "optional token expiration lifetime (e.g. 720h)")
	raw := fs.Bool("raw", false, "output only the raw token secret")

	// Normalize bare boolean flags `--isolated` and `--network-none` before flag parsing.
	normalizedArgs := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--isolated" || a == "-isolated" || a == "--network-none" || a == "-network-none" {
			if i+1 < len(args) && (args[i+1] == "true" || args[i+1] == "false") {
				normalizedArgs = append(normalizedArgs, a+"="+args[i+1])
				i++
				continue
			}
			normalizedArgs = append(normalizedArgs, a+"=true")
			continue
		}
		normalizedArgs = append(normalizedArgs, a)
	}
	if err := parseInterspersed(fs, normalizedArgs); err != nil {
		return err
	}

	fileEnv := readEnvFile(*envFile)
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, *urlFlag, *adminURLFlag, *tokenFlag)
	if masterTok == "" {
		return errors.New("master RUNBOX_TOKEN required (ensure RUNBOX_TOKEN is set in runboxd.env or pass --token)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ui := newUIStyles(stdout)

	parseOptionalSecs := func(rawVal, flagName string) (int, bool, error) {
		if strings.TrimSpace(rawVal) == "" {
			return 0, false, nil
		}
		d, pErr := config.ParseDuration(strings.TrimSpace(rawVal))
		if pErr != nil {
			return 0, false, fmt.Errorf("%s: %w", flagName, pErr)
		}
		return int(d / time.Second), true, nil
	}
	parseOptionalBytes := func(rawVal, flagName string) (int64, bool, error) {
		if strings.TrimSpace(rawVal) == "" {
			return 0, false, nil
		}
		b, pErr := config.ParseBytes(strings.TrimSpace(rawVal))
		if pErr != nil {
			return 0, false, fmt.Errorf("%s: %w", flagName, pErr)
		}
		return b, true, nil
	}

	switch sub {
	case "create", "issue":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token create <space-name> [--dir /data/bi] [--isolated] [--image full|toolbox|minimal] [--cpus 4] [--memory 4096] [--idle-ttl 30m]")
		}
		name := strings.TrimSpace(fs.Arg(0))
		idleSecs, _, err := parseOptionalSecs(*idleTTLFlag, "--idle-ttl")
		if err != nil {
			return err
		}
		timeoutSecs, _, err := parseOptionalSecs(*timeoutFlag, "--timeout")
		if err != nil {
			return err
		}
		retSecs, _, err := parseOptionalSecs(*retentionFlag, "--retention")
		if err != nil {
			return err
		}
		maxUp, _, err := parseOptionalBytes(*maxUploadFlag, "--max-upload")
		if err != nil {
			return err
		}

		spec := sandbox.SpaceSpec{
			Name:                  name,
			WorkspaceDir:          strings.TrimSpace(*dirFlag),
			Isolated:              strings.EqualFold(*isolatedFlag, "true"),
			Isolation:             strings.TrimSpace(*isolationFlag),
			Image:                 strings.TrimSpace(*imageFlag),
			NetworkNone:           strings.EqualFold(*netNoneFlag, "true"),
			Runtime:               strings.TrimSpace(*runtimeFlag),
			IdleTTLSeconds:        idleSecs,
			DefaultTimeoutSeconds: timeoutSecs,
			MaxUploadBytes:        maxUp,
			RetentionSeconds:      int64(retSecs),
		}
		if *cpusFlag >= 0 {
			spec.CPUs = *cpusFlag
		}
		if *memoryFlag >= 0 {
			spec.MemoryMB = *memoryFlag
		}
		if *pidsFlag >= 0 {
			spec.PIDs = *pidsFlag
		}

		grant := sandbox.TokenGrant{SpaceSpec: spec}
		if *ttlFlag > 0 {
			exp := time.Now().UTC().Add(*ttlFlag)
			grant.ExpiresAt = &exp
		}
		issued, err := adm.CreateToken(ctx, grant)
		if err != nil {
			return err
		}
		if *raw {
			fmt.Fprintln(stdout, issued.Token)
			return nil
		}
		dirLabel := issued.WorkspaceDir
		if dirLabel == "" {
			if issued.Isolated || issued.Image != "" || issued.CPUs > 0 || issued.MemoryMB > 0 {
				dirLabel = "<RUNBOX_ROOT>/spaces/" + issued.Name
			} else {
				dirLabel = "<RUNBOX_ROOT>/workspaces (shared)"
			}
		}
		fmt.Fprintln(stdout, ui.renderCard("Created Business Space Token", [][2]string{
			{"Space", issued.Name + "  (" + issued.ID + ")"},
			{"Workspace", dirLabel},
			{"Container", fmt.Sprintf("isolated=%t  tier=%s  image=%s", issued.Isolated, firstNonEmpty(issued.Isolation, "shared"), firstNonEmpty(issued.Image, "default"))},
			{"RUNBOX_TOKEN", ui.ok.Render(issued.Token)},
		}))
		return nil

	case "update":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token update <space-name-or-id> [--dir ...] [--isolated=true|false] [--image ...] [--cpus ...] [--memory ...] [--idle-ttl ...]")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		var patch sandbox.SpacePatch
		if *dirFlag != "" {
			v := strings.TrimSpace(*dirFlag)
			patch.WorkspaceDir = &v
		}
		if *isolatedFlag != "" {
			b := strings.EqualFold(*isolatedFlag, "true")
			patch.Isolated = &b
		}
		if *isolationFlag != "" {
			v := strings.TrimSpace(*isolationFlag)
			patch.Isolation = &v
		}
		if *imageFlag != "" {
			v := strings.TrimSpace(*imageFlag)
			patch.Image = &v
		}
		if *cpusFlag >= 0 {
			v := *cpusFlag
			patch.CPUs = &v
		}
		if *memoryFlag >= 0 {
			v := *memoryFlag
			patch.MemoryMB = &v
		}
		if *pidsFlag >= 0 {
			v := *pidsFlag
			patch.PIDs = &v
		}
		if *netNoneFlag != "" {
			b := strings.EqualFold(*netNoneFlag, "true")
			patch.NetworkNone = &b
		}
		if *runtimeFlag != "" {
			v := strings.TrimSpace(*runtimeFlag)
			patch.Runtime = &v
		}
		if secs, ok, pErr := parseOptionalSecs(*idleTTLFlag, "--idle-ttl"); pErr != nil {
			return pErr
		} else if ok {
			patch.IdleTTLSeconds = &secs
		}
		if secs, ok, pErr := parseOptionalSecs(*timeoutFlag, "--timeout"); pErr != nil {
			return pErr
		} else if ok {
			patch.DefaultTimeoutSeconds = &secs
		}
		if secs, ok, pErr := parseOptionalSecs(*retentionFlag, "--retention"); pErr != nil {
			return pErr
		} else if ok {
			s64 := int64(secs)
			patch.RetentionSeconds = &s64
		}
		if up, ok, pErr := parseOptionalBytes(*maxUploadFlag, "--max-upload"); pErr != nil {
			return pErr
		} else if ok {
			patch.MaxUploadBytes = &up
		}
		updated, err := adm.UpdateSpaceToken(ctx, ref, patch)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s Updated business space %s (%s)\n", ui.ok.Render("✓"), firstNonEmpty(updated.Name, ref), updated.ID)
		return nil

	case "list", "ls":
		list, err := adm.ListTokens(ctx)
		if err != nil {
			return err
		}
		var rows [][2]string
		for _, t := range list {
			state := "active"
			if t.RevokedAt != nil {
				state = "revoked"
			}
			label := firstNonEmpty(t.Name, strings.Join(t.Namespaces, ","))
			if t.IsMaster || t.Purpose == "master" {
				label = "default (master)"
			}
			dir := t.WorkspaceDir
			if dir == "" {
				if t.IsMaster || (!t.Isolated && t.Image == "" && t.CPUs == 0 && t.MemoryMB == 0) {
					dir = "<ROOT>/workspaces"
				} else {
					dir = "<ROOT>/spaces/" + t.Name
				}
			}
			rows = append(rows, [2]string{
				label,
				fmt.Sprintf("id=%s  dir=%s  isolated=%t  img=%s  status=%s",
					t.ID, dir, t.Isolated, firstNonEmpty(t.Image, "default"), state),
			})
		}
		fmt.Fprintln(stdout, ui.renderCard("Spaces & Tokens", rows))
		return nil

	case "rotate":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token rotate <space-name-or-id> [--raw]")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		rotated, err := adm.RotateToken(ctx, ref)
		if err != nil {
			return err
		}
		if *raw {
			fmt.Fprintln(stdout, rotated.Token)
			return nil
		}
		fmt.Fprintln(stdout, ui.renderCard("Rotated Space Token", [][2]string{
			{"Space", firstNonEmpty(rotated.Name, ref) + " (" + rotated.ID + ")"},
			{"RUNBOX_TOKEN", ui.ok.Render(rotated.Token)},
		}))
		return nil

	case "revoke", "rm":
		if fs.NArg() == 0 {
			return errors.New("usage: runbox token revoke <space-name-or-id>")
		}
		ref := strings.TrimSpace(fs.Arg(0))
		if err := adm.RevokeToken(ctx, ref); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "%s Revoked space token %s\n", ui.ok.Render("✓"), ref)
		return nil
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
