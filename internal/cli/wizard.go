package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"charm.land/huh/v2"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
)

const (
	githubInstallScriptURL = "https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh"
	giteeInstallScriptURL  = "https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh"
)

type prompter struct {
	in      io.Reader
	scanner *bufio.Scanner
	out     io.Writer
	lang    string // "zh" or "en"
}

func newPrompter(in io.Reader, out io.Writer, lang string) *prompter {
	if in == nil {
		in = strings.NewReader("")
	}
	return &prompter{
		in:      in,
		scanner: bufio.NewScanner(in),
		out:     out,
		lang:    normalizeLang(lang),
	}
}

func normalizeLang(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(v, "en") {
		return "en"
	}
	if strings.HasPrefix(v, "zh") {
		return "zh"
	}
	return ""
}

func (p *prompter) tr(zh, en string) string {
	if p.lang == "en" {
		return en
	}
	return zh
}

func (p *prompter) println(s string) {
	fmt.Fprintln(p.out, s)
}

func (p *prompter) askLine(prompt, defaultVal string) string {
	if defaultVal != "" {
		fmt.Fprintf(p.out, "%s [%s]: ", prompt, defaultVal)
	} else {
		fmt.Fprintf(p.out, "%s: ", prompt)
	}
	if !p.scanner.Scan() {
		fmt.Fprintln(p.out)
		return defaultVal
	}
	ans := strings.TrimSpace(p.scanner.Text())
	if ans == "" {
		return defaultVal
	}
	return ans
}

func (p *prompter) askYesNo(question string, defaultYes bool) bool {
	def := "Y"
	hint := "[Y/n]"
	if !defaultYes {
		def = "N"
		hint = "[y/N]"
	}
	for {
		fmt.Fprintf(p.out, "%s %s: ", question, hint)
		if !p.scanner.Scan() {
			fmt.Fprintln(p.out)
			return defaultYes
		}
		ans := strings.ToLower(strings.TrimSpace(p.scanner.Text()))
		if ans == "" {
			ans = strings.ToLower(def)
		}
		switch ans {
		case "y", "yes", "是", "1":
			return true
		case "n", "no", "否", "0":
			return false
		default:
			p.println(p.tr("  请输入 y 或 n。", "  Please enter y or n."))
		}
	}
}

func (p *prompter) askOriginURL(label, defaultVal string) (string, bool) {
	for {
		raw := strings.TrimRight(p.askLine(label, defaultVal), "/")
		normalized, err := config.EndpointWithScheme(raw, true)
		if err == nil {
			isHTTP := strings.HasPrefix(normalized, "http://")
			return normalized, isHTTP
		}
		p.println(p.tr(
			"  请输入合法的 http(s)://主机[:端口] 地址（不含路径或查询参数，如 https://box1.example.com:8099）。",
			"  Expected a valid http(s)://host[:port] origin without path or query (e.g. https://box1.example.com:8099).",
		))
	}
}

func randomHex32() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func detectHostIP() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}
		if ip4 := ipNet.IP.To4(); ip4 != nil {
			return ip4.String()
		}
	}
	return ""
}

func ensureMasterToken(existing map[string]string, updates map[string]string) {
	if strings.TrimSpace(existing["RUNBOX_TOKEN"]) == "" && strings.TrimSpace(updates["RUNBOX_TOKEN"]) == "" {
		updates["RUNBOX_TOKEN"] = randomHex32()
	} else if tok := strings.TrimSpace(existing["RUNBOX_TOKEN"]); tok != "" && updates["RUNBOX_TOKEN"] == "" {
		updates["RUNBOX_TOKEN"] = tok
	}
}

func applyListenFlags(updates map[string]string, portOrAddr, adminPortOrAddr string) error {
	var bizPort int
	if strings.TrimSpace(portOrAddr) != "" {
		norm, pt, err := normalizeListenAddr(portOrAddr, "")
		if err != nil {
			return fmt.Errorf("--port/--addr: %w", err)
		}
		updates["RUNBOX_ADDR"] = norm
		bizPort = pt
	}
	if strings.TrimSpace(adminPortOrAddr) != "" {
		norm, pt, err := normalizeListenAddr(adminPortOrAddr, "127.0.0.1")
		if err != nil {
			return fmt.Errorf("--admin-port/--admin-addr: %w", err)
		}
		if bizPort > 0 && pt == bizPort {
			return fmt.Errorf("--admin-port (%d) cannot be identical to --port (%d)", pt, bizPort)
		}
		updates["RUNBOX_ADMIN_ADDR"] = norm
	}
	return nil
}

type wizardOptions struct {
	envFile          string
	existing         map[string]string
	doRestart        bool
	doProbe          bool
	askImageAndPorts bool
	checkOccupancy   bool
	chinaMirror      bool
	alreadyInstalled bool
	railOpen         bool
	presetAddr       string
	presetAdminAddr  string
}

type wizardSelections struct {
	modeChoice    string // "server", "cluster-server", or "worker"
	role          string // "server" or "worker"
	addr          string
	bizPort       int
	adminEnabled  string
	adminAddr     string
	poolEnabled   string
	schedulable   string
	allowHTTP     bool
	controllerURL string
	advertiseURL  string
	joinToken     string
	imageSpec     string
	warmPool      string
	mergeDaemon   bool
}

func normalizeRoleLabel(rawRole, advertiseURL string) string {
	r := strings.ToLower(strings.TrimSpace(rawRole))
	switch r {
	case "worker":
		return "worker"
	case "primary":
		return "server (cluster)"
	case "", "standalone", "server":
		if strings.TrimSpace(advertiseURL) != "" {
			return "server (cluster)"
		}
		return "server"
	default:
		return r
	}
}

func currentModeChoice(existing map[string]string) string {
	r := strings.ToLower(strings.TrimSpace(existing["RUNBOX_ROLE"]))
	if r == "worker" {
		return "worker"
	}
	if r == "primary" || strings.TrimSpace(existing["RUNBOX_CONTROLLER_URL"]) != "" || strings.TrimSpace(existing["RUNBOX_ADVERTISE_URL"]) != "" {
		return "cluster-server"
	}
	return "server"
}

func wizardDefaults(opts wizardOptions) wizardSelections {
	e := opts.existing
	return wizardSelections{
		modeChoice:   currentModeChoice(e),
		addr:         firstNonEmpty(opts.presetAddr, e["RUNBOX_ADDR"], ":8099"),
		adminEnabled: boolStr(e["RUNBOX_ADMIN_ENABLED"] != "false"),
		schedulable:  boolStr(e["RUNBOX_SCHEDULABLE"] != "false"),
		allowHTTP:    e["RUNBOX_ALLOW_HTTP_CLUSTER"] == "true",
		imageSpec:    e["RUNBOX_POOL_IMAGE"],
		warmPool:     firstNonEmpty(e["RUNBOX_WARM_POOL_SIZE"], "1"),
	}
}
func validWizardToken(s string) bool {
	s = strings.TrimSpace(s)
	return s != "" && !strings.ContainsAny(s, " \t\r\n")
}
func parseWarmPool(s string) (string, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return strconv.Itoa(n), err == nil && n >= 0 && n <= 64
}
func wizardAdminAddr(opts wizardOptions, bizPort int) (string, error) {
	var adminAddr string
	if strings.TrimSpace(opts.presetAdminAddr) != "" {
		norm, pt, err := normalizeListenAddr(opts.presetAdminAddr, "127.0.0.1")
		if err != nil {
			return "", err
		}
		if pt == bizPort {
			return "", fmt.Errorf("--admin-port (%d) cannot match --port (%d)", pt, bizPort)
		}
		adminAddr = norm
	}
	return adminAddr, nil
}
func wizardEnvironment(lang string, existing map[string]string, sel *wizardSelections, useChinaFallback bool) map[string]string {
	updates := map[string]string{
		"RUNBOX_LANG":           lang,
		"RUNBOX_ROLE":           sel.role,
		"RUNBOX_ADDR":           sel.addr,
		"RUNBOX_ADMIN_ENABLED":  sel.adminEnabled,
		"RUNBOX_ADMIN_ADDR":     sel.adminAddr,
		"RUNBOX_POOL_ENABLED":   sel.poolEnabled,
		"RUNBOX_SCHEDULABLE":    sel.schedulable,
		"RUNBOX_WARM_POOL_SIZE": sel.warmPool,
	}
	if strings.TrimSpace(existing["RUNBOX_ROOT"]) == "" {
		updates["RUNBOX_ROOT"] = platform.Current().DefaultRootDir()
	}
	if sel.imageSpec != "" {
		updates["RUNBOX_POOL_IMAGE"] = sel.imageSpec
	}
	if useChinaFallback && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(docker.DefaultChinaRegistryMirrors, ",")
	}

	switch sel.modeChoice {
	case "server":
		updates["RUNBOX_CONTROLLER_URL"] = ""
		updates["RUNBOX_ADVERTISE_URL"] = ""
		updates["RUNBOX_JOIN_TOKEN"] = ""
		ensureMasterToken(existing, updates)
	case "cluster-server":
		updates["RUNBOX_CONTROLLER_URL"] = sel.controllerURL
		updates["RUNBOX_ADVERTISE_URL"] = sel.advertiseURL
		updates["RUNBOX_JOIN_TOKEN"] = ""
		if sel.allowHTTP {
			updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
		}
		ensureMasterToken(existing, updates)
	case "worker":
		updates["RUNBOX_CONTROLLER_URL"] = sel.controllerURL
		updates["RUNBOX_ADVERTISE_URL"] = sel.advertiseURL
		updates["RUNBOX_JOIN_TOKEN"] = sel.joinToken
		updates["RUNBOX_TOKEN"] = ""
		if sel.allowHTTP {
			updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
		}
	}

	return updates
}

func runInteractiveModeWizard(p *prompter, opts wizardOptions) error {
	if p.lang == "" {
		p.lang = "zh"
	}
	var sel *wizardSelections
	var err error
	if isInteractiveTTY(p.in, p.out) {
		if !opts.railOpen {
			plat := platform.Current()
			verStr := "v" + strings.TrimPrefix(version, "v")
			newUIStyles(p.out).printRailHeader(
				p.out,
				"Runbox Mode",
				fmt.Sprintf("%s · %s/%s", verStr, plat.OSName(), runtime.GOARCH),
				[][2]string{{p.tr("配置文件", "Config"), opts.envFile}},
			)
			opts.railOpen = true
		}
		sel, err = collectWizardSelectionsHuh(p, opts)
	} else {
		sel, err = collectWizardSelectionsAccessible(p, opts)
	}
	if err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			if opts.railOpen {
				newUIStyles(p.out).printRailEnd(p.out, false, p.tr("已取消配置变更。", "Configuration canceled."))
			} else {
				p.println(p.tr("已取消配置变更。", "Configuration canceled."))
			}
			return nil
		}
		return err
	}
	if sel == nil {
		return nil
	}
	return applyWizardSelections(p, opts, sel)
}

func modeChoiceLabel(p *prompter, modeChoice string) string {
	switch modeChoice {
	case "cluster-server":
		return p.tr("集群主节点 (server + cluster)", "Cluster Server")
	case "worker":
		return p.tr("集群从节点 (worker)", "Cluster Worker")
	default:
		return p.tr("单机服务 (server)", "Single-host Server")
	}
}

func maskSecretPreview(secret string) string {
	s := strings.TrimSpace(secret)
	if len(s) <= 8 {
		return "••••••••"
	}
	return s[:6] + "••••" + s[len(s)-2:]
}

func buildReviewRows(p *prompter, sel *wizardSelections) [][2]string {
	rows := [][2]string{
		{p.tr("节点角色", "Role"), sel.role},
		{p.tr("监听地址", "Listen address"), sel.addr},
	}
	if sel.controllerURL != "" {
		rows = append(rows, [2]string{p.tr("集群地址", "Cluster URL"), sel.controllerURL})
	}
	if sel.advertiseURL != "" && sel.advertiseURL != sel.controllerURL {
		rows = append(rows, [2]string{p.tr("本机对外地址", "Advertise URL"), sel.advertiseURL})
	}
	if sel.adminEnabled == "true" {
		if sel.adminAddr != "" {
			rows = append(rows, [2]string{p.tr("管理台地址", "Admin URL"), "http://" + sel.adminAddr + "/admin/"})
		} else {
			rows = append(rows, [2]string{p.tr("管理台路径", "Admin URL"), normalizeLocalURL(sel.addr, "http://127.0.0.1:8099") + "/admin/"})
		}
	}
	if sel.poolEnabled == "true" {
		imgDisplay := firstNonEmpty(sel.imageSpec, resolveImageName("full", version))
		rows = append(rows, [2]string{p.tr("沙箱池镜像", "Pool image"), fmt.Sprintf("%s (warm=%s)", imgDisplay, sel.warmPool)})
	}
	return rows
}

func printReviewCard(p *prompter, sel *wizardSelections) {
	ui := newUIStyles(p.out)
	fmt.Fprintln(p.out)
	fmt.Fprintln(p.out, ui.renderCard(p.tr("配置总览", "Configuration Summary"), buildReviewRows(p, sel)))
}

func applyWizardSelections(p *prompter, opts wizardOptions, sel *wizardSelections) error {
	plat := platform.Current()
	ui := newUIStyles(p.out)
	existing := opts.existing
	useChinaFallback := opts.chinaMirror || sel.mergeDaemon || p.lang == "zh"

	noteOK := func(msg string) {
		if opts.railOpen {
			ui.printRailNote(p.out, false, msg)
		} else {
			fmt.Fprintf(p.out, "%s %s\n", ui.ok.Render("✓"), msg)
		}
	}
	noteWarn := func(msg string) {
		if opts.railOpen {
			ui.printRailNote(p.out, true, msg)
		} else {
			fmt.Fprintf(p.out, "%s %s\n", ui.warn.Render("!"), msg)
		}
	}

	updates := wizardEnvironment(p.lang, existing, sel, useChinaFallback)
	if err := updateEnvFile(opts.envFile, updates); err != nil {
		return err
	}
	noteOK(p.tr("配置已保存至 "+opts.envFile, "Configuration saved to "+opts.envFile))

	if opts.doRestart {
		sock := firstNonEmpty(os.Getenv("RUNBOX_DOCKER_SOCKET"), existing["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
		if sel.mergeDaemon {
			if len(inspectSystemDockerMirrors(sock)) == 0 {
				changed, err := mergeDockerDaemonMirrors(plat.DefaultDockerDaemonJSON(), defaultChinaDockerDaemonMirrors)
				if err != nil {
					return fmt.Errorf("configure Docker mirrors: %w", err)
				}
				if changed {
					noteOK(p.tr("已将国内镜像加速源合并至 "+plat.DefaultDockerDaemonJSON(), "Merged registry mirrors into "+plat.DefaultDockerDaemonJSON()))
					plat.ReloadDocker(p.out)
				}
			}
		}
		if sel.poolEnabled == "true" {
			targetImg := firstNonEmpty(sel.imageSpec, resolveImageName("full", version))
			dkr := docker.NewDockerClient(sock)
			checkCtx, cancelCheck := context.WithTimeout(context.Background(), 5*time.Second)
			pingOK := dkr.Ping(checkCtx) == nil
			cached := false
			if pingOK {
				cached, _ = dkr.ImageExists(checkCtx, targetImg)
			}
			cancelCheck()
			if pingOK && !cached {
				if opts.railOpen {
					fmt.Fprintf(p.out, "  %s  %s\n", ui.rail.Render("│"), p.tr("正在拉取沙箱镜像 "+targetImg+" ...", "Pulling sandbox image "+targetImg+" ..."))
				} else {
					fmt.Fprintf(p.out, "%s %s\n", ui.title.Render("→"), p.tr("正在通过本机 Docker 服务拉取沙箱镜像 "+targetImg+" ...", "Pulling sandbox image "+targetImg+" via local Docker service..."))
				}
				pullCtx, cancelPull := context.WithTimeout(context.Background(), 20*time.Minute)
				mirrors := effectivePullMirrors(updates["RUNBOX_IMAGE_MIRRORS"], useChinaFallback)
				if _, pullErr := pullImageInteractive(pullCtx, dkr, targetImg, mirrors, p.out); pullErr != nil {
					noteWarn(p.tr(
						"预拉取镜像未完成，后台服务启动后将继续自动重试: "+pullErr.Error(),
						"Foreground image pull incomplete; daemon will retry in background: "+pullErr.Error(),
					))
				} else {
					noteOK(p.tr("沙箱镜像已就绪: "+targetImg, "Sandbox image ready: "+targetImg))
				}
				cancelPull()
			}
		}
		var svcBuf strings.Builder
		svcOut := p.out
		if opts.railOpen {
			svcOut = &svcBuf
		}
		if err := serviceControl("restart", opts.envFile, svcOut, true); err != nil {
			return fmt.Errorf("%s: %w", p.tr("配置已保存，但重启服务失败", "configuration saved but service restart failed"), err)
		} else if opts.railOpen {
			msg := strings.TrimSpace(svcBuf.String())
			if msg == "" {
				msg = p.tr("后台服务已重启就绪", "Background service restarted")
			}
			for _, line := range strings.Split(msg, "\n") {
				if trimmed := strings.TrimSpace(line); trimmed != "" {
					noteOK(trimmed)
				}
			}
		}
	}

	prefix := "sudo "
	if runtime.GOOS == "windows" {
		prefix = ""
	}
	var nextRows [][2]string
	nextRows = append(nextRows, [2]string{p.tr("查看运行状态", "Check status"), ui.code.Render(prefix + "runbox status")})
	if sel.role != "worker" {
		adminLink := normalizeLocalURL(sel.addr, "http://127.0.0.1:8099") + "/admin/"
		if sel.adminAddr != "" {
			adminLink = normalizeLocalURL(sel.adminAddr, "http://127.0.0.1:8100") + "/admin/"
		}
		nextRows = append(nextRows, [2]string{p.tr("网页管理后台", "Admin"), ui.code.Render(adminLink)})
		if runtime.GOOS == "windows" {
			nextRows = append(nextRows, [2]string{p.tr("导出主密钥", "Export token"), ui.code.Render("$env:RUNBOX_TOKEN = (runbox token --raw)")})
		} else {
			nextRows = append(nextRows, [2]string{p.tr("导出主密钥", "Export token"), ui.code.Render(fmt.Sprintf("export RUNBOX_TOKEN=\"$(%srunbox token --raw)\"", prefix))})
		}
		nextRows = append(nextRows, [2]string{p.tr("新建业务空间", "New space token"), ui.code.Render(prefix + "runbox token create bi --isolated")})
	}
	if sel.modeChoice == "cluster-server" {
		nextRows = append(nextRows, [2]string{p.tr("获取入群命令", "Worker join cmd"), ui.code.Render(prefix + "runbox join-command")})
	}
	nextRows = append(nextRows, [2]string{p.tr("一键版本升级", "Self-upgrade"), ui.code.Render(prefix + "runbox upgrade")})

	if opts.railOpen {
		ui.printRailSection(p.out, p.tr("常用命令", "Next Commands"), nextRows)
		ui.printRailEnd(p.out, true, p.tr("Runbox 配置已完成", "Runbox configuration complete"))
	} else {
		fmt.Fprintln(p.out)
		fmt.Fprintln(p.out, ui.renderCard(p.tr("常用命令", "Next Commands"), nextRows))
	}
	return nil
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func probeHealth(originURL string) error {
	c := &http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(strings.TrimRight(originURL, "/") + "/health")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func cmdMode(args []string, stdin io.Reader, stdout io.Writer) error {
	plat := platform.Current()
	if len(args) == 0 || (strings.HasPrefix(args[0], "-") && !slices.Contains(args, "-h") && !slices.Contains(args, "--help")) {
		fs := flag.NewFlagSet("mode", flag.ContinueOnError)
		envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
		langFlag := fs.String("lang", "", "ui language (zh or en)")
		portFlag := fs.String("port", "", "service port or host:port")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "optional separate Admin UI port or host:port")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		noCheckPort := fs.Bool("no-port-check", false, "skip local TCP port occupancy check")
		noRestart := fs.Bool("no-restart", false, "write configuration without restarting service")
		skipProbe := fs.Bool("skip-probe", false, "skip HTTP preflight probe")
		if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
			return err
		}
		existing := readEnvFile(*envFile)
		p := newPrompter(stdin, stdout, firstNonEmpty(*langFlag, existing["RUNBOX_LANG"], "zh"))
		askPorts := firstNonEmpty(*portFlag, *addrFlag, *adminPortFlag, *adminAddrFlag) != ""
		return runInteractiveModeWizard(p, wizardOptions{
			envFile:          *envFile,
			existing:         existing,
			doRestart:        !*noRestart,
			doProbe:          !*skipProbe,
			askImageAndPorts: askPorts,
			checkOccupancy:   !*noCheckPort,
			presetAddr:       firstNonEmpty(*portFlag, *addrFlag),
			presetAdminAddr:  firstNonEmpty(*adminPortFlag, *adminAddrFlag),
		})
	}

	target := strings.ToLower(strings.TrimSpace(args[0]))
	rest := args[1:]
	switch target {
	case "server", "standalone":
		fs := flag.NewFlagSet("mode server", flag.ContinueOnError)
		envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
		portFlag := fs.String("port", "", "service port or host:port (e.g. 8099 or :18099)")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "optional separate Admin UI port or host:port")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
		restart := fs.Bool("restart", false, "restart runboxd service after switching")
		if done, err := parseManagedFlags(fs, rest, stdout); done || err != nil {
			return err
		}
		existing := readEnvFile(*envFile)
		updates := map[string]string{
			"RUNBOX_ROLE":           "server",
			"RUNBOX_CONTROLLER_URL": "",
			"RUNBOX_ADVERTISE_URL":  "",
			"RUNBOX_JOIN_TOKEN":     "",
			"RUNBOX_ADMIN_ENABLED":  "true",
			"RUNBOX_ADMIN_ADDR":     "",
			"RUNBOX_POOL_ENABLED":   "true",
		}
		if err := applyListenFlags(updates, firstNonEmpty(*portFlag, *addrFlag), firstNonEmpty(*adminPortFlag, *adminAddrFlag)); err != nil {
			return err
		}
		if *chinaMirror && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
			updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(docker.DefaultChinaRegistryMirrors, ",")
		}
		ensureMasterToken(existing, updates)
		if err := updateEnvFile(*envFile, updates); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Switched %s to single-host server mode\n", *envFile)
		if *restart {
			return serviceControl("restart", *envFile, stdout, true)
		}
		return nil

	case "primary", "cluster":
		return cmdClusterInit(rest, stdin, stdout)

	case "worker":
		return cmdJoinWithInput(rest, stdin, stdout)

	default:
		return fmt.Errorf("unknown mode %q (expected server or worker)", target)
	}
}
