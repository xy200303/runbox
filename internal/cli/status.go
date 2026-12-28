package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
)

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
	fileEnv, configErr := config.ReadEnvFile(*envFile)
	dataURL, adminURL, masterTok := resolveAdminConnection(fileEnv, *urlFlag, *adminURLFlag, *tokenFlag)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	httpClient := &http.Client{Timeout: 5 * time.Second}
	var health sandbox.Health
	resp, err := httpClient.Get(dataURL + "/health")
	if err != nil {
		if os.IsPermission(configErr) && firstNonEmpty(*urlFlag, os.Getenv("RUNBOX_URL")) == "" {
			return fmt.Errorf("cannot read the protected service configuration %s or reach the default address. Pass --url with the configured service address: %w", *envFile, err)
		}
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
