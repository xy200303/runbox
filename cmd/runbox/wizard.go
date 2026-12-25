package main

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
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/config"
	"github.com/xy200303/runbox/internal/pool"
	"github.com/xy200303/runbox/sdk/go"
)

const (
	githubInstallScriptURL = "https://raw.githubusercontent.com/xy200303/runbox/main/deploy/install.sh"
	giteeInstallScriptURL  = "https://gitee.com/xiaoyun2003/runbox/raw/main/deploy/install.sh"
)

type prompter struct {
	scanner *bufio.Scanner
	out     io.Writer
	lang    string // "zh" or "en"
}

func newPrompter(in io.Reader, out io.Writer, lang string) *prompter {
	if in == nil {
		in = strings.NewReader("")
	}
	return &prompter{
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

func ensureServiceTokens(existing map[string]string, updates map[string]string) {
	if strings.TrimSpace(existing["RUNBOX_TOKEN"]) == "" && strings.TrimSpace(updates["RUNBOX_TOKEN"]) == "" {
		updates["RUNBOX_TOKEN"] = randomHex32()
	} else if tok := strings.TrimSpace(existing["RUNBOX_TOKEN"]); tok != "" && updates["RUNBOX_TOKEN"] == "" {
		updates["RUNBOX_TOKEN"] = tok
	}
	if strings.TrimSpace(existing["RUNBOX_ADMIN_TOKEN"]) == "" && strings.TrimSpace(updates["RUNBOX_ADMIN_TOKEN"]) == "" {
		updates["RUNBOX_ADMIN_TOKEN"] = randomHex32()
	} else if tok := strings.TrimSpace(existing["RUNBOX_ADMIN_TOKEN"]); tok != "" && updates["RUNBOX_ADMIN_TOKEN"] == "" {
		updates["RUNBOX_ADMIN_TOKEN"] = tok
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
	presetAddr       string
	presetAdminAddr  string
}

func cmdSetup(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	langFlag := fs.String("lang", "", "pre-select language (zh or en)")
	portFlag := fs.String("port", "", "business API port or host:port (e.g. 8099 or :18099)")
	addrFlag := fs.String("addr", "", "alias for --port (host:port)")
	adminPortFlag := fs.String("admin-port", "", "Admin UI port or host:port (e.g. 8100 or 127.0.0.1:18100)")
	adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
	chinaMirror := fs.Bool("china-mirror", false, "configure mainland China Docker Hub registry mirrors")
	noCheckPort := fs.Bool("no-port-check", false, "skip local TCP port occupancy check")
	noRestart := fs.Bool("no-restart", false, "write configuration without restarting systemd service")
	skipProbe := fs.Bool("skip-probe", false, "skip HTTP preflight probe against primary node")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	existing := readEnvFile(*envFile)
	p := newPrompter(stdin, stdout, firstNonEmpty(*langFlag, existing["RUNBOX_LANG"]))

	p.println("")
	p.println("============================================================")
	p.println("  Runbox Setup / Runbox 安装与配置向导")
	p.println("============================================================")

	if normalizeLang(*langFlag) == "" {
		p.println("请选择语言 / Select language:")
		p.println("  1) 简体中文 [默认 / Default]")
		p.println("  2) English")
		for {
			choice := p.askLine("请输入编号 / Enter choice [1-2]", "1")
			switch strings.ToLower(choice) {
			case "1", "zh", "zh-cn":
				p.lang = "zh"
			case "2", "en":
				p.lang = "en"
			default:
				p.println("  请输入 1 或 2 / Please enter 1 or 2.")
				continue
			}
			break
		}
	}

	return runInteractiveModeWizard(p, wizardOptions{
		envFile:          *envFile,
		existing:         existing,
		doRestart:        !*noRestart,
		doProbe:          !*skipProbe,
		askImageAndPorts: true,
		checkOccupancy:   !*noCheckPort,
		chinaMirror:      *chinaMirror,
		presetAddr:       firstNonEmpty(*portFlag, *addrFlag),
		presetAdminAddr:  firstNonEmpty(*adminPortFlag, *adminAddrFlag),
	})
}

func runInteractiveModeWizard(p *prompter, opts wizardOptions) error {
	if p.lang == "" {
		p.lang = "zh"
	}
	existing := opts.existing

	p.println("")
	p.println(p.tr("[1/3] 请选择部署模式:", "[1/3] Select deployment mode:"))
	p.println(p.tr(
		"  1) 单机部署 (standalone) · 零域名配置开箱即用，后续可一行命令无损升级为集群 [默认]",
		"  1) Standalone single host (standalone) · Zero domain setup, upgradeable to cluster anytime [Default]",
	))
	p.println(p.tr(
		"  2) 初始化集群主节点 (primary) · 多机部署第 1 台，内置 SQLite 并接收从节点加入",
		"  2) Initialize cluster Primary (primary) · First cluster host, built-in SQLite + Worker registration",
	))
	p.println(p.tr(
		"  3) 加入已有集群 (worker) · 多机部署第 2..N 台，输入主节点地址与 Join Token",
		"  3) Join existing cluster (worker) · Compute host joining a Primary / Controller",
	))

	role := "standalone"
	for {
		choice := strings.ToLower(p.askLine(p.tr("请输入编号 [1-3]", "Enter choice [1-3]"), "1"))
		switch choice {
		case "1", "standalone":
			role = "standalone"
		case "2", "primary":
			role = "primary"
		case "3", "worker":
			role = "worker"
		default:
			p.println(p.tr("  请输入 1、2 或 3。", "  Please enter 1, 2, or 3."))
			continue
		}
		break
	}

	p.println("")
	p.println(p.tr("[2/3] 填写配置参数（自动检测端口占用）:", "[2/3] Configure parameters (with automatic port conflict check):"))

	addr := firstNonEmpty(opts.presetAddr, existing["RUNBOX_ADDR"], ":8099")
	if norm, _, err := normalizeListenAddr(addr, ""); err == nil {
		addr = norm
	}
	bizPort := extractPortOrDefault(addr, 8099)

	adminAddr := firstNonEmpty(opts.presetAdminAddr, existing["RUNBOX_ADMIN_ADDR"], "127.0.0.1:8100")
	if norm, _, err := normalizeListenAddr(adminAddr, "127.0.0.1"); err == nil {
		adminAddr = norm
	}
	adminEnabled := "true"
	poolEnabled := "true"
	schedulable := "true"
	allowHTTP := existing["RUNBOX_ALLOW_HTTP_CLUSTER"] == "true"
	controllerURL := ""
	advertiseURL := ""
	joinToken := ""
	localIP := detectHostIP()

	bizPrompt := p.tr("业务接口监听端口或地址（可直接输入端口号，如 8099）", "Business API port or listen address (e.g. 8099 or :8099)")
	adminPrompt := p.tr("Admin 管理后台监听端口或地址（默认仅本机回环）", "Admin listen port or address (loopback by default)")

	switch role {
	case "standalone":
		if opts.askImageAndPorts {
			addr, bizPort = askAvailableListenAddr(p, bizPrompt, addr, "", 0, opts.checkOccupancy)
			if p.askYesNo(p.tr("是否开启本机 Admin 管理后台?", "Enable local Admin UI & Management API?"), true) {
				adminEnabled = "true"
				adminAddr, _ = askAvailableListenAddr(p, adminPrompt, adminAddr, "127.0.0.1", bizPort, opts.checkOccupancy)
			} else {
				adminEnabled = "false"
			}
		}

	case "primary":
		if opts.askImageAndPorts {
			addr, bizPort = askAvailableListenAddr(p, bizPrompt, addr, "", 0, opts.checkOccupancy)
		}
		defAdv := existing["RUNBOX_ADVERTISE_URL"]
		if defAdv != "" {
			defAdv = replaceOriginPort(defAdv, bizPort)
		} else if localIP != "" {
			defAdv = fmt.Sprintf("https://%s:%d", localIP, bizPort)
		}
		var isHTTP bool
		advertiseURL, isHTTP = p.askOriginURL(
			p.tr("主节点对外访问地址（供 SDK 与从节点连接）", "Primary reachable URL (for SDKs & Workers)"),
			defAdv,
		)
		controllerURL = advertiseURL
		if isHTTP {
			allowHTTP = true
		}
		if opts.askImageAndPorts {
			adminAddr, _ = askAvailableListenAddr(p, adminPrompt, adminAddr, "127.0.0.1", bizPort, opts.checkOccupancy)
		}
		if p.askYesNo(p.tr("主节点是否同时运行沙箱容器 (schedulable)?", "Also run sandbox containers on this Primary host?"), true) {
			schedulable = "true"
			poolEnabled = "true"
		} else {
			schedulable = "false"
			poolEnabled = "false"
		}

	case "worker":
		adminEnabled = "false"
		var ctrlHTTP, advHTTP bool
		for {
			controllerURL, ctrlHTTP = p.askOriginURL(
				p.tr("主节点地址（如 https://box1.example.com:8099）", "Primary / Controller URL"),
				existing["RUNBOX_CONTROLLER_URL"],
			)
			if !opts.doProbe || probeHealth(controllerURL) == nil {
				break
			}
			if p.askYesNo(
				p.tr("未能连通主节点 "+controllerURL+"/health，是否仍使用该地址?", "Could not reach "+controllerURL+"/health. Use this URL anyway?"),
				false,
			) {
				break
			}
		}
		for {
			joinToken = p.askLine(p.tr("集群 Join Token（形如 rbj_...）", "Cluster Join Token (rbj_...)"), existing["RUNBOX_JOIN_TOKEN"])
			if joinToken != "" && !strings.ContainsAny(joinToken, " \t\r\n") {
				break
			}
			p.println(p.tr("  Join Token 不能为空且不能包含空格。", "  Join Token cannot be empty or contain spaces."))
		}
		if opts.askImageAndPorts {
			addr, bizPort = askAvailableListenAddr(p, bizPrompt, addr, "", 0, opts.checkOccupancy)
		}
		defAdv := existing["RUNBOX_ADVERTISE_URL"]
		if defAdv == "" || defAdv == controllerURL {
			defAdv = ""
			if localIP != "" {
				cand := fmt.Sprintf("https://%s:%d", localIP, bizPort)
				if cand != controllerURL {
					defAdv = cand
				}
			}
		} else {
			defAdv = replaceOriginPort(defAdv, bizPort)
		}
		for {
			advertiseURL, advHTTP = p.askOriginURL(
				p.tr("本机对外访问地址（供 SDK 直连）", "This Worker's reachable URL (for direct SDK traffic)"),
				defAdv,
			)
			if advertiseURL != controllerURL {
				break
			}
			p.println(p.tr("  从节点对外地址不能与主节点地址相同。", "  Worker URL must differ from Primary / Controller URL."))
		}
		if ctrlHTTP || advHTTP {
			allowHTTP = true
		}
	}

	imageSpec := existing["RUNBOX_POOL_IMAGE"]
	warmPool := firstNonEmpty(existing["RUNBOX_WARM_POOL_SIZE"], "1")
	if poolEnabled == "true" && opts.askImageAndPorts {
		p.println(p.tr("选择默认沙箱容器镜像:", "Select default sandbox container image:"))
		p.println(p.tr(
			"  1) full    · 全功能（Python / Node / 编译工具 / 中文 XeLaTeX / LibreOffice / 科学计算）[默认]",
			"  1) full    · Python, Node, compilers, Chinese XeLaTeX, LibreOffice, scientific stack [Default]",
		))
		p.println(p.tr(
			"  2) toolbox · 开发构建（Python / Node / C/C++ 编译 / pytest / TypeScript / 代码检查）",
			"  2) toolbox · Python, Node, C/C++ build tools, pytest, TypeScript, linters",
		))
		p.println(p.tr(
			"  3) minimal · 轻量基础（Python / Node.js / Git / ripgrep / PDF 文本提取）",
			"  3) minimal · Python, Node.js, Git, ripgrep, PDF text extraction",
		))
		for {
			imgAns := strings.ToLower(p.askLine(p.tr("请输入镜像编号 [1-3]", "Enter image choice [1-3]"), "1"))
			switch imgAns {
			case "1", "full":
				imageSpec = resolveImageName("full", version)
			case "2", "toolbox":
				imageSpec = resolveImageName("toolbox", version)
			case "3", "minimal":
				imageSpec = resolveImageName("minimal", version)
			default:
				p.println(p.tr("  请输入 1、2 或 3。", "  Please enter 1, 2, or 3."))
				continue
			}
			break
		}
		for {
			wAns := p.askLine(p.tr("无状态一次性容器预热池数量（0 表示不预热）", "Warm standby pool size (0 disables pre-warming)"), warmPool)
			if n, err := strconv.Atoi(wAns); err == nil && n >= 0 && n <= 64 {
				warmPool = strconv.Itoa(n)
				break
			}
			p.println(p.tr("  请输入 0 到 64 之间的整数。", "  Please enter an integer between 0 and 64."))
		}
	}

	useChinaMirrors := opts.chinaMirror || p.lang == "zh"

	p.println("")
	p.println(p.tr("[3/3] 配置确认:", "[3/3] Review configuration:"))
	p.println(fmt.Sprintf("  - %s: %s", p.tr("部署模式", "Mode"), role))
	p.println(fmt.Sprintf("  - %s: %s", p.tr("业务监听", "Listen address"), addr))
	if controllerURL != "" {
		p.println(fmt.Sprintf("  - %s: %s", p.tr("主节点地址", "Primary URL"), controllerURL))
	}
	if advertiseURL != "" {
		p.println(fmt.Sprintf("  - %s: %s", p.tr("本机对外地址", "Advertise URL"), advertiseURL))
	}
	if adminEnabled == "true" {
		p.println(fmt.Sprintf("  - %s: %s", p.tr("管理端监听", "Admin listener"), adminAddr))
	}
	if poolEnabled == "true" {
		imgDisplay := imageSpec
		if imgDisplay == "" {
			imgDisplay = resolveImageName("full", version)
		}
		p.println(fmt.Sprintf("  - %s: %s (warm=%s)", p.tr("沙箱池镜像", "Pool image"), imgDisplay, warmPool))
		if useChinaMirrors {
			p.println(fmt.Sprintf("  - %s: %s", p.tr("镜像加速回退", "Mirror fallback"), strings.Join(pool.DefaultChinaRegistryMirrors, ", ")))
		}
	}

	if !p.askYesNo(p.tr("确认写入配置并应用?", "Save configuration and apply?"), true) {
		p.println(p.tr("已取消配置变更。", "Configuration canceled."))
		return nil
	}

	updates := map[string]string{
		"RUNBOX_LANG":           p.lang,
		"RUNBOX_ROLE":           role,
		"RUNBOX_ADDR":           addr,
		"RUNBOX_ADMIN_ENABLED":  adminEnabled,
		"RUNBOX_ADMIN_ADDR":     adminAddr,
		"RUNBOX_POOL_ENABLED":   poolEnabled,
		"RUNBOX_SCHEDULABLE":    schedulable,
		"RUNBOX_WARM_POOL_SIZE": warmPool,
	}
	if imageSpec != "" {
		updates["RUNBOX_POOL_IMAGE"] = imageSpec
	}
	if useChinaMirrors && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(pool.DefaultChinaRegistryMirrors, ",")
	}
	switch role {
	case "standalone":
		updates["RUNBOX_CONTROLLER_URL"] = ""
		updates["RUNBOX_ADVERTISE_URL"] = ""
		updates["RUNBOX_JOIN_TOKEN"] = ""
		ensureServiceTokens(existing, updates)
	case "primary":
		updates["RUNBOX_CONTROLLER_URL"] = controllerURL
		updates["RUNBOX_ADVERTISE_URL"] = advertiseURL
		updates["RUNBOX_JOIN_TOKEN"] = ""
		if allowHTTP {
			updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
		}
		ensureServiceTokens(existing, updates)
	case "worker":
		updates["RUNBOX_CONTROLLER_URL"] = controllerURL
		updates["RUNBOX_ADVERTISE_URL"] = advertiseURL
		updates["RUNBOX_JOIN_TOKEN"] = joinToken
		updates["RUNBOX_TOKEN"] = ""
		updates["RUNBOX_ADMIN_TOKEN"] = ""
		if allowHTTP {
			updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
		}
	}

	if err := updateEnvFile(opts.envFile, updates); err != nil {
		return err
	}
	p.println(p.tr("配置已保存至 "+opts.envFile, "Configuration saved to "+opts.envFile))

	if opts.doRestart {
		if opts.chinaMirror {
			if changed, mErr := mergeDockerDaemonMirrors(defaultDockerDaemonJSON, defaultChinaDockerDaemonMirrors); mErr == nil && changed {
				p.println(p.tr("已将国内 Docker Hub 镜像加速源合并至 /etc/docker/daemon.json", "Merged China Docker Hub registry mirrors into /etc/docker/daemon.json"))
				reloadDockerDaemon(p.out)
			}
		}
		if poolEnabled == "true" {
			targetImg := firstNonEmpty(imageSpec, resolveImageName("full", version))
			sock := firstNonEmpty(os.Getenv("RUNBOX_DOCKER_SOCKET"), existing["RUNBOX_DOCKER_SOCKET"], "/var/run/docker.sock")
			dkr := pool.NewDockerClient(sock)
			checkCtx, cancelCheck := context.WithTimeout(context.Background(), 5*time.Second)
			pingOK := dkr.Ping(checkCtx) == nil
			cached := false
			if pingOK {
				cached, _ = dkr.ImageExists(checkCtx, targetImg)
			}
			cancelCheck()
			if pingOK && !cached {
				p.println(p.tr("正在拉取沙箱镜像 "+targetImg+" ...", "Pulling sandbox image "+targetImg+" ..."))
				pullCtx, cancelPull := context.WithTimeout(context.Background(), 20*time.Minute)
				mirrors := effectivePullMirrors(updates["RUNBOX_IMAGE_MIRRORS"], useChinaMirrors)
				if _, pullErr := pullImageInteractive(pullCtx, dkr, targetImg, mirrors, opts.chinaMirror, p.out); pullErr != nil {
					p.println(p.tr(
						"提示: 预拉取镜像未完成，runboxd 启动后将继续在后台自动重试: "+pullErr.Error(),
						"Note: foreground image pull did not complete; runboxd will retry in the background: "+pullErr.Error(),
					))
				} else {
					p.println(p.tr("沙箱镜像拉取完成: "+targetImg, "Sandbox image ready: "+targetImg))
				}
				cancelPull()
			}
		}
		if err := serviceControl("restart", opts.envFile, p.out, true); err != nil {
			p.println(p.tr("提示: 服务重启返回错误（请确认 Docker 与 systemd 状态）: "+err.Error(), "Note: service restart returned an error (check Docker & systemd): "+err.Error()))
		}
	}

	p.println("")
	p.println(p.tr("常用命令:", "Next commands:"))
	p.println(p.tr("  查看运行状态:   sudo runbox status", "  Check status:     sudo runbox status"))
	if role != "worker" {
		p.println(p.tr("  导出业务密钥:   export RUNBOX_TOKEN=\"$(sudo runbox token --raw)\"", "  Export token:     export RUNBOX_TOKEN=\"$(sudo runbox token --raw)\""))
	}
	if role == "standalone" {
		p.println(p.tr(
			fmt.Sprintf("  升级为集群主控: sudo runbox cluster init --advertise https://box1.example.com:%d", bizPort),
			fmt.Sprintf("  Promote to cluster: sudo runbox cluster init --advertise https://box1.example.com:%d", bizPort),
		))
	} else if role == "primary" {
		p.println(p.tr("  获取从节点命令: sudo runbox join-command", "  Worker join cmd:  sudo runbox join-command"))
	}
	return nil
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
	if len(args) == 0 || (strings.HasPrefix(args[0], "-") && !slices.Contains(args, "-h") && !slices.Contains(args, "--help")) {
		fs := flag.NewFlagSet("mode", flag.ContinueOnError)
		envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
		langFlag := fs.String("lang", "", "ui language (zh or en)")
		portFlag := fs.String("port", "", "business API port or host:port")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "Admin UI port or host:port")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		noCheckPort := fs.Bool("no-port-check", false, "skip local TCP port occupancy check")
		noRestart := fs.Bool("no-restart", false, "write configuration without restarting systemd service")
		skipProbe := fs.Bool("skip-probe", false, "skip HTTP preflight probe")
		if err := parseInterspersed(fs, args); err != nil {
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
	case "standalone":
		fs := flag.NewFlagSet("mode standalone", flag.ContinueOnError)
		envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
		portFlag := fs.String("port", "", "business API port or host:port (e.g. 8099 or :18099)")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "Admin UI port or host:port (e.g. 8100 or 127.0.0.1:18100)")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
		restart := fs.Bool("restart", false, "restart runboxd service after switching")
		if err := parseInterspersed(fs, rest); err != nil {
			return err
		}
		existing := readEnvFile(*envFile)
		updates := map[string]string{
			"RUNBOX_ROLE":           "standalone",
			"RUNBOX_CONTROLLER_URL": "",
			"RUNBOX_ADVERTISE_URL":  "",
			"RUNBOX_JOIN_TOKEN":     "",
			"RUNBOX_ADMIN_ENABLED":  "true",
			"RUNBOX_POOL_ENABLED":   "true",
		}
		if err := applyListenFlags(updates, firstNonEmpty(*portFlag, *addrFlag), firstNonEmpty(*adminPortFlag, *adminAddrFlag)); err != nil {
			return err
		}
		if *chinaMirror && strings.TrimSpace(existing["RUNBOX_IMAGE_MIRRORS"]) == "" {
			updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(pool.DefaultChinaRegistryMirrors, ",")
		}
		ensureServiceTokens(existing, updates)
		if err := updateEnvFile(*envFile, updates); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Switched %s to standalone mode\n", *envFile)
		if *restart {
			return serviceControl("restart", *envFile, stdout, true)
		}
		return nil

	case "primary":
		return cmdClusterInit(rest, stdin, stdout)

	case "worker":
		return cmdJoinWithInput(rest, stdin, stdout)

	case "controller":
		fs := flag.NewFlagSet("mode controller", flag.ContinueOnError)
		advertise := fs.String("advertise", "", "controller reachable URL (e.g. https://ctrl.example.com:8099)")
		portFlag := fs.String("port", "", "business API port or host:port")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "Admin UI port or host:port")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		allowHTTP := fs.Bool("allow-http", false, "allow internal HTTP cluster URLs")
		envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
		restart := fs.Bool("restart", false, "restart runboxd service after switching")
		if err := parseInterspersed(fs, rest); err != nil {
			return err
		}
		ctrlURL, err := config.EndpointWithScheme(strings.TrimSpace(*advertise), *allowHTTP || strings.HasPrefix(strings.TrimSpace(*advertise), "http://"))
		if err != nil {
			return fmt.Errorf("controller --advertise URL required: %w", err)
		}
		existing := readEnvFile(*envFile)
		updates := map[string]string{
			"RUNBOX_ROLE":           "controller",
			"RUNBOX_CONTROLLER_URL": ctrlURL,
			"RUNBOX_ADVERTISE_URL":  "",
			"RUNBOX_JOIN_TOKEN":     "",
			"RUNBOX_POOL_ENABLED":   "false",
			"RUNBOX_SCHEDULABLE":    "false",
			"RUNBOX_ADMIN_ENABLED":  "true",
		}
		if err := applyListenFlags(updates, firstNonEmpty(*portFlag, *addrFlag), firstNonEmpty(*adminPortFlag, *adminAddrFlag)); err != nil {
			return err
		}
		if *allowHTTP || strings.HasPrefix(ctrlURL, "http://") {
			updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
		}
		ensureServiceTokens(existing, updates)
		if err := updateEnvFile(*envFile, updates); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Switched %s to pure controller mode (%s)\n", *envFile, ctrlURL)
		if *restart {
			return serviceControl("restart", *envFile, stdout, true)
		}
		return nil

	default:
		return fmt.Errorf("unknown mode %q (expected standalone, primary, worker, or controller)", target)
	}
}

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

// cmdClusterInit promotes a standalone host in-place to a cluster Primary while
// preserving all existing workspace directories, identities, and tokens.
func cmdClusterInit(args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("cluster init", flag.ContinueOnError)
	advertise := fs.String("advertise", "", "reachable URL of this Primary host (e.g. https://box1.example.com:8099)")
	portFlag := fs.String("port", "", "business API port or host:port")
	addrFlag := fs.String("addr", "", "alias for --port")
	adminPortFlag := fs.String("admin-port", "", "Admin UI port or host:port")
	adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
	chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
	schedulable := fs.Bool("schedulable", true, "run sandbox workloads locally on this Primary host")
	allowHTTP := fs.Bool("allow-http", false, "allow internal HTTP cluster URLs")
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	restart := fs.Bool("restart", false, "restart runboxd service after configuring")
	if err := parseInterspersed(fs, args); err != nil {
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
		rawAdv = p.askLine(p.tr("主节点对外访问地址（如 https://box1.example.com:8099）", "Primary reachable URL (e.g. https://box1.example.com:8099)"), defAdv)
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
		"RUNBOX_ROLE":           "primary",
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
		updates["RUNBOX_IMAGE_MIRRORS"] = strings.Join(pool.DefaultChinaRegistryMirrors, ",")
	}
	if isHTTP {
		updates["RUNBOX_ALLOW_HTTP_CLUSTER"] = "true"
	}
	ensureServiceTokens(existing, updates)
	if err := updateEnvFile(*envFile, updates); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Promoted %s to cluster primary (%s, schedulable=%s). Existing standalone workspaces remain bound to this host.\n", *envFile, advURL, schedStr)
	if *restart {
		return serviceControl("restart", *envFile, stdout, true)
	}
	return nil
}

func cmdJoinCommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("join-command", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "primary management URL")
	adminTokenFlag := fs.String("admin-token", os.Getenv("RUNBOX_ADMIN_TOKEN"), "management bearer token")
	workerAdv := fs.String("advertise", "https://<worker-host>:8099", "placeholder or target Worker reachable URL")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	fileEnv := readEnvFile(*envFile)
	adminURL := *adminURLFlag
	if adminURL == "" {
		adminURL = normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_ADMIN_URL"), fileEnv["RUNBOX_ADMIN_ADDR"]), "http://127.0.0.1:8100")
	}
	adminTok := firstNonEmpty(*adminTokenFlag, fileEnv["RUNBOX_ADMIN_TOKEN"])
	if adminTok == "" {
		return errors.New("management token required (pass --admin-token or configure RUNBOX_ADMIN_TOKEN in /etc/runbox/runboxd.env)")
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: adminTok})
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
	fmt.Fprintf(stdout, "# Existing host with runbox installed:\nsudo runbox join %s --token '%s' --advertise %s%s --restart\n\n# Fresh host one-line install + join (Mainland China / Gitee mirror):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --mirror cn --controller %s --join-token '%s' --advertise %s%s\n\n# Fresh host one-line install + join (Global / GitHub):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --controller %s --join-token '%s' --advertise %s%s\n",
		joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag,
		giteeInstallScriptURL, joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag,
		githubInstallScriptURL, joinCfg.ControllerURL, secret.Token, *workerAdv, allowFlag)
	return nil
}

func cmdSchedule(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	adminURLFlag := fs.String("admin-url", "", "primary management URL")
	adminTokenFlag := fs.String("admin-token", os.Getenv("RUNBOX_ADMIN_TOKEN"), "management bearer token")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return errors.New("usage: runbox schedule <on|off> [--env-file /etc/runbox/runboxd.env]")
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

	fileEnv := readEnvFile(*envFile)
	schedVal := "false"
	if enable {
		schedVal = "true"
	}
	_ = updateEnvFile(*envFile, map[string]string{"RUNBOX_SCHEDULABLE": schedVal})

	adminURL := *adminURLFlag
	if adminURL == "" {
		adminURL = normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_ADMIN_URL"), fileEnv["RUNBOX_ADMIN_ADDR"]), "http://127.0.0.1:8100")
	}
	adminTok := firstNonEmpty(*adminTokenFlag, fileEnv["RUNBOX_ADMIN_TOKEN"])
	if adminTok == "" {
		fmt.Fprintf(stdout, "Updated RUNBOX_SCHEDULABLE=%s in %s (restart runboxd to apply).\n", schedVal, *envFile)
		return nil
	}
	adm, err := sandbox.NewAdminClient(sandbox.AdminClientOptions{BaseURL: adminURL, Token: adminTok})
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
	return errors.New("no embedded primary local node found")
}

func cmdServiceAction(action string, args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	envFile := fs.String("env-file", defaultEnvFile, "path to runboxd.env")
	wait := fs.Bool("wait", action != "stop", "wait briefly for /ready after start or restart")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	return serviceControl(action, *envFile, stdout, *wait)
}

func serviceControl(action, envFile string, stdout io.Writer, waitReady bool) error {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return errors.New("systemctl not found on PATH; run 'runboxd' directly in non-systemd environments")
	}
	cmd := exec.Command("systemctl", action, "runboxd.service")
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("systemctl %s runboxd.service: %w", action, err)
	}
	fmt.Fprintf(stdout, "runboxd service %sed.\n", strings.TrimSuffix(action, "e"))
	if !waitReady || action == "stop" {
		return nil
	}
	fileEnv := readEnvFile(envFile)
	dataURL := normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_URL"), fileEnv["RUNBOX_ADDR"]), "http://127.0.0.1:8099")
	c := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := c.Get(dataURL + "/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return nil
}

func cmdLogs(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	follow := fs.Bool("f", false, "follow live log output")
	lines := fs.Int("n", 100, "number of recent log lines")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	if _, err := exec.LookPath("journalctl"); err != nil {
		return errors.New("journalctl not found on PATH")
	}
	jArgs := []string{"-u", "runboxd.service", "-n", strconv.Itoa(*lines)}
	if *follow {
		jArgs = append(jArgs, "-f")
	} else {
		jArgs = append(jArgs, "--no-pager")
	}
	cmd := exec.Command("journalctl", jArgs...)
	cmd.Stdout = stdout
	cmd.Stderr = stdout
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
