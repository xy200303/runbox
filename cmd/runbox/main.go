// Command runbox manages a host runboxd installation, container images and
// cluster membership.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/pool"
	"github.com/xy200303/runbox/sdk/go"
)

var version = sandbox.Version

const defaultEnvFile = "/etc/runbox/runboxd.env"

func main() {
	stdin := io.Reader(os.Stdin)
	if ttyPath := os.Getenv("RUNBOX_INSTALL_TTY"); ttyPath != "" && ttyPath != "-" {
		if f, err := os.Open(ttyPath); err == nil {
			defer f.Close()
			stdin = f
		}
	}
	if err := runCLIWithInput(os.Args[1:], stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "runbox:", err)
		os.Exit(1)
	}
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
	fmt.Fprintln(w, `Usage: runbox <command> [options]

Setup & Mode Switching:
  setup          Interactive bilingual wizard (language -> deployment mode -> config)
  mode           Switch service mode (standalone, primary, worker, controller)
  cluster        Manage cluster promotion (init, join, join-command, schedule)
  join           Join this host to a cluster Primary / Controller
  join-command   Print ready-to-run Worker join commands from a Primary
  schedule       Enable or pause local container scheduling on a Primary (on|off)

Service Lifecycle:
  start          Start the runboxd systemd service
  stop           Stop the runboxd systemd service
  restart        Restart the runboxd systemd service
  status         Show daemon role, health, container pool state and cluster nodes
  logs           View or follow (-f) runboxd service logs
  doctor         Check Docker Engine, gVisor runtime, image and host directories

Images, Workspaces & Credentials:
  pull           Pull or switch the sandbox container image with live progress & mirror fallback
  mirror         Configure mainland China Docker Hub registry mirrors in daemon.json & runboxd.env
  relocate       Live-migrate workspaces from one host node to another
  token          Show configured tokens (--raw, --admin) or recover container bootstrap token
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

// parseInterspersed allows CLI flags to appear either before or after positional arguments.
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
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	urlFlag := fs.String("url", "", "runboxd data listener URL")
	adminURLFlag := fs.String("admin-url", "", "runboxd management URL")
	adminTokenFlag := fs.String("admin-token", os.Getenv("RUNBOX_ADMIN_TOKEN"), "management bearer token")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	dataURL := *urlFlag
	if dataURL == "" {
		dataURL = normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_URL"), fileEnv["RUNBOX_ADDR"]), "http://127.0.0.1:8099")
	}
	adminURL := *adminURLFlag
	if adminURL == "" {
		adminURL = normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_ADMIN_URL"), fileEnv["RUNBOX_ADMIN_ADDR"]), "http://127.0.0.1:8100")
	}
	adminTok := firstNonEmpty(*adminTokenFlag, fileEnv["RUNBOX_ADMIN_TOKEN"])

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

	report := struct {
		Role     string               `json:"role"`
		DataURL  string               `json:"data_url"`
		Health   sandbox.Health       `json:"health"`
		Ready    string               `json:"ready"`
		Overview *sandbox.Overview    `json:"overview,omitempty"`
		Nodes    []sandbox.NodeStatus `json:"nodes,omitempty"`
	}{
		Role:    firstNonEmpty(fileEnv["RUNBOX_ROLE"], "standalone"),
		DataURL: dataURL,
		Health:  health,
		Ready:   readyStatus,
	}

	if adminTok != "" {
		if adm, aErr := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: adminTok}); aErr == nil {
			if ov, oErr := adm.Overview(ctx, nil); oErr == nil {
				report.Overview = &ov
			}
			if nodes, nErr := adm.ListNodes(ctx); nErr == nil {
				report.Nodes = nodes
			}
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}

	fmt.Fprintf(stdout, "Role:     %s\nDaemon:   %s (%s, ready=%s, version=%s, uptime=%ds)\n",
		report.Role, dataURL, health.Status, readyStatus, health.Version, health.UptimeSeconds)
	if report.Overview != nil {
		fmt.Fprintf(stdout, "Workload: running=%d queued=%d active_identities=%d running_jobs=%d\n",
			report.Overview.Running, report.Overview.Queued, report.Overview.ActiveIdentities, report.Overview.RunningJobs)
		if report.Overview.Node != nil && report.Overview.Node.Pool != nil {
			p := report.Overview.Node.Pool
			fmt.Fprintf(stdout, "Pool:     image=%s (ready=%t, gvisor=%t) shared=%d dedicated=%d ephemeral=%d warm=%d/%d\n",
				p.Image, p.ImageReady, p.GVisorAvailable, p.SharedReady, p.DedicatedActive, p.EphemeralActive, p.WarmStandby, p.WarmTarget)
		}
	}
	if len(report.Nodes) > 0 {
		fmt.Fprintln(stdout, "Nodes:")
		for _, n := range report.Nodes {
			fmt.Fprintf(stdout, "  - %s  status=%s  schedulable=%t  endpoint=%s  assignments=%d\n",
				n.ID, n.Status, n.Schedulable, n.Endpoint, n.Assignments)
		}
	}
	return nil
}

type doctorReport struct {
	OS              string          `json:"os"`
	Arch            string          `json:"arch"`
	RootDir         string          `json:"root_dir"`
	RootExists      bool            `json:"root_exists"`
	DockerSocket    string          `json:"docker_socket"`
	DockerAvailable bool            `json:"docker_available"`
	Runtimes        map[string]bool `json:"runtimes,omitempty"`
	GVisorReady     bool            `json:"gvisor_ready"`
	Image           string          `json:"image"`
	ImagePresent    bool            `json:"image_present"`
	Hints           []string        `json:"hints,omitempty"`
}

func cmdDoctor(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	dockerSock := fs.String("docker-socket", "", "Docker Engine socket or URL")
	rootDir := fs.String("root", "", "host workspace root")
	asJSON := fs.Bool("json", false, "output JSON")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	sock := firstNonEmpty(*dockerSock, os.Getenv("RUNBOX_DOCKER_SOCKET"), fileEnv["RUNBOX_DOCKER_SOCKET"], "/var/run/docker.sock")
	root := firstNonEmpty(*rootDir, os.Getenv("RUNBOX_ROOT"), fileEnv["RUNBOX_ROOT"], "/var/lib/runbox")
	image := firstNonEmpty(os.Getenv("RUNBOX_POOL_IMAGE"), fileEnv["RUNBOX_POOL_IMAGE"], resolveImageName("full", version))

	rep := doctorReport{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		RootDir:      root,
		DockerSocket: sock,
		Image:        image,
	}
	if info, err := os.Stat(root); err == nil && info.IsDir() {
		rep.RootExists = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	dkr := pool.NewDockerClient(sock)
	if err := dkr.Ping(ctx); err == nil {
		rep.DockerAvailable = true
		if rt, rErr := dkr.DetectRuntimes(ctx); rErr == nil {
			rep.Runtimes = rt
			rep.GVisorReady = rt["runsc"] || rt["runbox-runsc"]
		}
		if present, iErr := dkr.ImageExists(ctx, image); iErr == nil {
			rep.ImagePresent = present
		}
	} else {
		rep.Hints = append(rep.Hints, "Start Docker Engine and verify permissions on "+sock)
	}
	if rep.DockerAvailable && !rep.ImagePresent {
		rep.Hints = append(rep.Hints, "Run 'runbox pull full' to pre-download "+image)
	}
	if rep.DockerAvailable && !rep.GVisorReady {
		rep.Hints = append(rep.Hints, `Optional gVisor strong isolation: install runsc and add {"runtimes":{"runsc":{"path":"/usr/local/bin/runsc","runtimeArgs":["--host-uds=create"]}}} to /etc/docker/daemon.json`)
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rep)
	}
	fmt.Fprintf(stdout, "Platform: %s/%s\n", rep.OS, rep.Arch)
	fmt.Fprintf(stdout, "Root:     %s (exists=%t)\n", rep.RootDir, rep.RootExists)
	fmt.Fprintf(stdout, "Docker:   %s (available=%t)\n", rep.DockerSocket, rep.DockerAvailable)
	fmt.Fprintf(stdout, "gVisor:   available=%t\n", rep.GVisorReady)
	fmt.Fprintf(stdout, "Image:    %s (cached=%t)\n", rep.Image, rep.ImagePresent)
	for _, h := range rep.Hints {
		fmt.Fprintf(stdout, "Hint:     %s\n", h)
	}
	return nil
}

func cmdPull(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	dockerSock := fs.String("docker-socket", "", "Docker Engine socket or URL")
	chinaMirror := fs.Bool("china-mirror", false, "prefer mainland China Docker Hub pull-through mirrors")
	mirrorsFlag := fs.String("mirrors", "", "optional comma-separated registry mirror hosts")
	save := fs.Bool("save", false, "record RUNBOX_POOL_IMAGE in runboxd.env")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	tier := "full"
	if fs.NArg() > 0 {
		tier = fs.Arg(0)
	}
	fileEnv := readEnvFile(*envFile)
	sock := firstNonEmpty(*dockerSock, os.Getenv("RUNBOX_DOCKER_SOCKET"), fileEnv["RUNBOX_DOCKER_SOCKET"], "/var/run/docker.sock")
	image := resolveImageName(tier, version)
	rawMirrors := firstNonEmpty(*mirrorsFlag, os.Getenv("RUNBOX_IMAGE_MIRRORS"), fileEnv["RUNBOX_IMAGE_MIRRORS"])
	preferChina := *chinaMirror || strings.EqualFold(os.Getenv("RUNBOX_PREFER_CHINA_MIRROR"), "true")
	mirrors := effectivePullMirrors(rawMirrors, preferChina)

	fmt.Fprintf(stdout, "Pulling %s via %s...\n", image, sock)
	dkr := pool.NewDockerClient(sock)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	used, err := pullImageInteractive(ctx, dkr, image, mirrors, preferChina, stdout)
	if err != nil {
		return err
	}
	if used != "" && used != image {
		fmt.Fprintf(stdout, "Image ready: %s (pulled via mirror %s)\n", image, used)
	} else {
		fmt.Fprintf(stdout, "Image ready: %s\n", image)
	}
	if *save {
		updates := map[string]string{"RUNBOX_POOL_IMAGE": image}
		if preferChina && strings.TrimSpace(fileEnv["RUNBOX_IMAGE_MIRRORS"]) == "" {
			updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(mirrors, ",")
		}
		if err := updateEnvFile(*envFile, updates); err != nil {
			return fmt.Errorf("update %s: %w", *envFile, err)
		}
		fmt.Fprintf(stdout, "Saved RUNBOX_POOL_IMAGE=%s in %s\n", image, *envFile)
	}
	return nil
}

func cmdJoin(args []string, stdout io.Writer) error {
	return cmdJoinWithInput(args, nil, stdout)
}

func cmdJoinWithInput(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	token := fs.String("token", "", "cluster join token (rbj_...)")
	advertise := fs.String("advertise", "", "this host's reachable HTTPS/HTTP URL (e.g. https://node-2.example.com:8099)")
	portFlag := fs.String("port", "", "business API port or host:port (e.g. 8099 or :18099)")
	addrFlag := fs.String("addr", "", "alias for --port")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	allowHTTP := fs.Bool("allow-http", false, "allow internal HTTP cluster URLs")
	restart := fs.Bool("restart", false, "restart systemd runboxd.service after writing configuration")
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
			controllerPositional = p.askLine(p.tr("主节点地址（如 https://box1.example.com:8099）", "Primary / Controller URL"), existing["RUNBOX_CONTROLLER_URL"])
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
		return errors.New("usage: runbox join <primary-url> --token <join-token> --advertise <this-host-url> [--port 8099] [--env-file /etc/runbox/runboxd.env] [--restart]")
	}
	useHTTP := *allowHTTP || strings.HasPrefix(controllerPositional, "http://") || strings.HasPrefix(advVal, "http://")
	ctrlURL, err := config.EndpointWithScheme(controllerPositional, useHTTP)
	if err != nil {
		return fmt.Errorf("primary URL: %w", err)
	}
	advURL, err := config.EndpointWithScheme(advVal, useHTTP)
	if err != nil {
		return fmt.Errorf("advertise URL: %w", err)
	}
	if ctrlURL == advURL {
		return errors.New("worker advertise URL must differ from primary URL")
	}
	updates := map[string]string{
		"RUNBOX_ROLE":           "worker",
		"RUNBOX_CONTROLLER_URL": ctrlURL,
		"RUNBOX_ADVERTISE_URL":  advURL,
		"RUNBOX_JOIN_TOKEN":     tokVal,
		"RUNBOX_POOL_ENABLED":   "true",
		"RUNBOX_TOKEN":          "",
		"RUNBOX_ADMIN_TOKEN":    "",
		"RUNBOX_ADMIN_ENABLED":  "false",
	}
	for k, v := range listenUpdates {
		updates[k] = v
	}
	if *chinaMirror && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(pool.DefaultChinaRegistryMirrors, ",")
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
	fs := flag.NewFlagSet("relocate", flag.ContinueOnError)
	fromNode := fs.String("from", "", "source node ID (node_...)")
	toNode := fs.String("to", "", "optional destination node ID (auto-selected when empty)")
	namespace := fs.String("namespace", "", "optional namespace filter")
	identityHash := fs.String("identity", "", "optional 64-char identity hash")
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "primary management URL")
	adminTokenFlag := fs.String("admin-token", os.Getenv("RUNBOX_ADMIN_TOKEN"), "management bearer token")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*fromNode) == "" {
		return errors.New("usage: runbox relocate --from <node_id> [--to <node_id>] [--namespace <ns>] [--identity <hash>]")
	}
	fileEnv := readEnvFile(*envFile)
	adminURL := *adminURLFlag
	if adminURL == "" {
		adminURL = normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_ADMIN_URL"), fileEnv["RUNBOX_ADMIN_ADDR"]), "http://127.0.0.1:8100")
	}
	adminTok := firstNonEmpty(*adminTokenFlag, fileEnv["RUNBOX_ADMIN_TOKEN"])
	if adminTok == "" {
		return errors.New("management token required (pass --admin-token or RUNBOX_ADMIN_TOKEN)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: adminTok})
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
	if len(args) > 0 && (args[0] == "show" || args[0] == "reset") {
		op := args[0]
		fs := flag.NewFlagSet("token", flag.ContinueOnError)
		envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
		rootFlag := fs.String("root", "", "host data root")
		if err := parseInterspersed(fs, args[1:]); err != nil {
			return err
		}
		fileEnv := readEnvFile(*envFile)
		root := firstNonEmpty(*rootFlag, os.Getenv("RUNBOX_ROOT"), fileEnv["RUNBOX_ROOT"], "/var/lib/runbox")
		sockPath := filepath.Join(root, "state", "admin.sock")
		transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
		}}
		defer transport.CloseIdleConnections()
		client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
		resp, err := client.Post("http://local/"+op, "application/octet-stream", nil)
		if err != nil {
			return fmt.Errorf("cannot reach local admin socket at %s: %w", sockPath, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return errors.New("bootstrap credential unavailable or already claimed")
		}
		val, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, strings.TrimSpace(string(val)))
		return nil
	}

	fs := flag.NewFlagSet("token", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	raw := fs.Bool("raw", false, "output only the raw token string for shell substitution")
	adminOnly := fs.Bool("admin", false, "select RUNBOX_ADMIN_TOKEN instead of RUNBOX_TOKEN")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	bizTok := strings.TrimSpace(fileEnv["RUNBOX_TOKEN"])
	admTok := strings.TrimSpace(fileEnv["RUNBOX_ADMIN_TOKEN"])
	if *raw {
		selected := bizTok
		if *adminOnly {
			selected = admTok
		}
		if selected == "" {
			return fmt.Errorf("requested token is empty in %s", *envFile)
		}
		fmt.Fprintln(stdout, selected)
		return nil
	}
	if bizTok == "" && admTok == "" {
		return fmt.Errorf("no host tokens configured in %s (worker nodes authenticate via cluster JWTs)", *envFile)
	}
	fmt.Fprintf(stdout, "Config:       %s\nRUNBOX_TOKEN: %s\nADMIN_TOKEN:  %s\n", *envFile, bizTok, admTok)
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
