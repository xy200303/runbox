package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

func cmdCluster(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: runbox cluster <init|join|join-command|schedule> [options]")
	}
	switch args[0] {
	case "init":
		return cmdClusterInit(args[1:], stdin, stdout)
	case "join":
		return cmdJoinWithInput(args[1:], stdin, stdout)
	case "join-command":
		return cmdJoinCommand(args[1:], stdout)
	case "schedule":
		return cmdSchedule(args[1:], stdout)
	default:
		return fmt.Errorf("unknown cluster subcommand %q (expected init, join, join-command, or schedule)", args[0])
	}
}

func cmdClusterInit(args []string, stdin io.Reader, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("cluster init", flag.ContinueOnError)
	advertise := fs.String("advertise", "", "reachable URL of this Cluster Server (e.g. https://box1.example.com:8099)")
	portFlag := fs.String("port", "", "service port or host:port")
	addrFlag := fs.String("addr", "", "alias for --port")
	adminPortFlag := fs.String("admin-port", "", "optional separate Admin UI port or host:port")
	adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
	schedulable := fs.Bool("schedulable", true, "run sandbox workloads locally on this server")
	allowHTTP := fs.Bool("allow-http", false, "allow internal HTTP cluster URLs")
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	restart := fs.Bool("restart", false, "restart runboxd service after configuring")
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
		return err
	}
	existing := readEnvFile(*envFile)
	listenUpdates := map[string]string{}
	if err := applyListenFlags(listenUpdates, firstNonEmpty(*portFlag, *addrFlag), firstNonEmpty(*adminPortFlag, *adminAddrFlag)); err != nil {
		return err
	}
	bizPort := extractPortOrDefault(firstNonEmpty(listenUpdates["RUNBOX_ADDR"], existing["RUNBOX_ADDR"], ":8099"), 8099)

	rawAdv := strings.TrimSpace(*advertise)
	if rawAdv == "" && fs.NArg() > 0 {
		rawAdv = strings.TrimSpace(fs.Arg(0))
	}
	if rawAdv == "" && stdin != nil {
		p := newPrompter(stdin, stdout, firstNonEmpty(existing["RUNBOX_LANG"], "zh"))
		defAdv := existing["RUNBOX_ADVERTISE_URL"]
		if defAdv == "" {
			if ip := detectHostIP(); ip != "" {
				defAdv = fmt.Sprintf("https://%s:%d", ip, bizPort)
			}
		}
		rawAdv = p.askLine(p.tr("主节点对外访问地址（如 https://box1.example.com:8099）", "Cluster Server reachable URL (e.g. https://box1.example.com:8099)"), defAdv)
	}
	isHTTP := *allowHTTP || strings.HasPrefix(rawAdv, "http://")
	advURL, err := config.EndpointWithScheme(rawAdv, isHTTP)
	if err != nil {
		return fmt.Errorf("usage: runbox cluster init --advertise <https://host:8099> [--port 8099] [--schedulable=true|false] [--restart]: %w", err)
	}
	poolOn := "true"
	schedStr := "true"
	if !*schedulable {
		poolOn = "false"
		schedStr = "false"
	}
	updates := map[string]string{
		"RUNBOX_ROLE":           "server",
		"RUNBOX_CONTROLLER_URL": advURL,
		"RUNBOX_ADVERTISE_URL":  advURL,
		"RUNBOX_JOIN_TOKEN":     "",
		"RUNBOX_ADMIN_ENABLED":  "true",
		"RUNBOX_SCHEDULABLE":    schedStr,
		"RUNBOX_POOL_ENABLED":   poolOn,
	}
	for k, v := range listenUpdates {
		updates[k] = v
	}
	if *chinaMirror && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(docker.DefaultChinaRegistryMirrors, ",")
	}
	if isHTTP {
		updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
	}
	ensureMasterToken(existing, updates)
	if err := updateEnvFile(*envFile, updates); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Enabled cluster mode on %s (%s, schedulable=%s). Existing spaces and workspaces remain bound to this host.\n", *envFile, advURL, schedStr)
	if *restart {
		return serviceControl("restart", *envFile, stdout, true)
	}
	return nil
}

func cmdJoinCommand(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("join-command", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "server URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")
	workerAdv := fs.String("advertise", "https://<worker-host>:8099", "placeholder or target Worker reachable URL")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv, err := readAdminEnvFile(*envFile, *tokenFlag)
	if err != nil {
		return err
	}
	_, adminURL, masterTok := resolveAdminConnection(fileEnv, "", *adminURLFlag, *tokenFlag)
	if masterTok == "" {
		return errors.New("master RUNBOX_TOKEN required (configure RUNBOX_TOKEN in runboxd.env or pass --token)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	joinCfg, err := adm.GetJoin(ctx)
	if err != nil {
		return err
	}
	secret, err := adm.RevealJoin(ctx)
	if err != nil {
		return err
	}
	allowFlag := ""
	if strings.HasPrefix(joinCfg.ControllerURL, "http://") || fileEnv["RUNBOX_ALLOW_HTTP_CLUSTER"] == "true" {
		allowFlag = " --allow-http"
	}
	quotePS := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	fmt.Fprintf(stdout, "# Existing Windows host (PowerShell)\nrunbox join %s --token %s --advertise %s%s --restart\n\n",
		quotePS(joinCfg.ControllerURL), quotePS(secret.Token), quotePS(*workerAdv), allowFlag)
	fmt.Fprintf(stdout, "# Existing Linux / macOS host with runbox installed:\nsudo runbox join %s --token '%s' --advertise %s%s --restart\n\n# Fresh Linux / macOS host (Mainland China / Gitee mirror):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --mirror cn --controller %s --join-token '%s' --advertise %s%s\n\n# Fresh Linux / macOS host (Global / GitHub):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --controller %s --join-token '%s' --advertise %s%s\n",
		joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag,
		giteeInstallScriptURL, joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag,
		githubInstallScriptURL, joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag)
	return nil
}

func cmdSchedule(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "server URL")
	tokenFlag := fs.String("token", "", "master RUNBOX_TOKEN")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: runbox schedule <on|off> [--env-file ...]")
	}
	var enable bool
	switch strings.ToLower(fs.Arg(0)) {
	case "on", "enable", "true":
		enable = true
	case "off", "disable", "pause", "false":
		enable = false
	default:
		return errors.New("usage: runbox schedule <on|off>")
	}
	if done, err := authorizeCommand(plat, fs, stdout); done || err != nil {
		return err
	}

	fileEnv := readEnvFile(*envFile)
	schedVal := "false"
	if enable {
		schedVal = "true"
	}
	if err := updateEnvFile(*envFile, map[string]string{"RUNBOX_SCHEDULABLE": schedVal}); err != nil {
		return fmt.Errorf("persist scheduling policy in %s: %w", *envFile, err)
	}

	_, adminURL, masterTok := resolveAdminConnection(fileEnv, "", *adminURLFlag, *tokenFlag)
	if masterTok == "" {
		fmt.Fprintf(stdout, "Updated RUNBOX_SCHEDULABLE=%s in %s (restart runboxd to apply).\n", schedVal, *envFile)
		return nil
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: masterTok})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nodes, err := adm.ListNodes(ctx)
	if err != nil {
		fmt.Fprintf(stdout, "Updated RUNBOX_SCHEDULABLE=%s in %s (daemon not reachable online: %v).\n", schedVal, *envFile, err)
		return nil
	}
	for _, n := range nodes {
		if n.Local || strings.HasPrefix(n.ID, "node_primary_") {
			if enable {
				if err := adm.ResumeNode(ctx, n.ID); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "Local scheduling enabled on %s\n", n.ID)
			} else {
				if err := adm.DrainNode(ctx, n.ID); err != nil {
					return err
				}
				fmt.Fprintf(stdout, "Local scheduling paused (draining) on %s\n", n.ID)
			}
			return nil
		}
	}
	return errors.New("no embedded local cluster node found")
}
