// Command runbox manages a host runboxd installation, business space tokens,
// container images, self-upgrades and cluster membership across Linux, macOS and Windows.
package cli

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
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
	if len(args) > 0 && args[0] == "--uac-child" {
		p, ok := platform.Current().(interface {
			ElevatedArgs([]string) ([]string, error)
		})
		if !ok {
			return errors.New("UAC is only available on Windows")
		}
		var err error
		args, err = p.ElevatedArgs(args[1:])
		if err != nil {
			return err
		}
	}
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
	values, _ := loadEnvFile(path)
	return values
}

// An explicit credential allows Admin commands to run without reading the
// service configuration. A protected file should not look like an empty token.
func readAdminEnvFile(path, token string) (map[string]string, error) {
	values, err := loadEnvFile(path)
	if err != nil && !os.IsNotExist(err) && firstNonEmpty(token, os.Getenv("RUNBOX_TOKEN")) == "" {
		return nil, fmt.Errorf("cannot read %s: %w. Use an authorized terminal or provide RUNBOX_TOKEN", path, err)
	}
	return values, nil
}

func loadEnvFile(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\uFEFF"))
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
	return out, sc.Err()
}

func updateEnvFile(path string, updates map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var lines []string
	seen := map[string]bool{}
	if raw, err := os.ReadFile(path); err == nil {
		for _, line := range strings.Split(strings.ReplaceAll(strings.TrimPrefix(string(raw), "\uFEFF"), "\r\n", "\n"), "\n") {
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
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read existing configuration %s: %w", path, err)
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
	var tmp *os.File
	var err error
	if p, ok := platform.Current().(interface {
		CreateConfigTemp(string) (*os.File, error)
	}); ok {
		tmp, err = p.CreateConfigTemp(path)
	} else {
		tmp, err = os.CreateTemp(filepath.Dir(path), ".runbox-*.tmp")
	}
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.WriteString(content)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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
			flagsOnly = append(flagsOnly, "--")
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

func cmdPull(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("pull", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	dockerSock := fs.String("docker-socket", "", "Docker Engine socket, pipe or URL")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China fallback mirrors if host Docker pull fails")
	mirrorsFlag := fs.String("mirrors", "", "optional comma-separated fallback registry mirror hosts")
	save := fs.Bool("save", false, "record RUNBOX_POOL_IMAGE in runboxd.env")
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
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
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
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
	fileEnv, err := readAdminEnvFile(*envFile, *tokenFlag)
	if err != nil {
		return err
	}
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

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
