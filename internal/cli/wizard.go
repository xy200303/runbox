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
	sandbox "github.com/xy200303/runbox/sdk/go/runbox"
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

func cmdSetup(args []string, stdin io.Reader, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	langFlag := fs.String("lang", "", "pre-select language (zh or en)")
	portFlag := fs.String("port", "", "unified service port or host:port (e.g. 8099 or :18099)")
	addrFlag := fs.String("addr", "", "alias for --port (host:port)")
	adminPortFlag := fs.String("admin-port", "", "optional separate Admin UI port or host:port")
	adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
	chinaMirror := fs.Bool("china-mirror", false, "configure mainland China Docker Hub registry mirrors if none configured")
	alreadyInstalled := fs.Bool("already-installed", false, "show existing-installation menu before reconfiguring")
	noCheckPort := fs.Bool("no-port-check", false, "skip local TCP port occupancy check")
	noRestart := fs.Bool("no-restart", false, "write configuration without restarting background service")
	skipProbe := fs.Bool("skip-probe", false, "skip HTTP preflight probe against cluster server")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	existing := readEnvFile(*envFile)
	p := newPrompter(stdin, stdout, firstNonEmpty(*langFlag, existing["RUNBOX_LANG"]))
	useHuh := isInteractiveTTY(stdin, stdout)
	ui := newUIStyles(stdout)
	verStr := "v" + strings.TrimPrefix(version, "v")

	if useHuh {
		ui.printRailHeader(
			stdout,
			"Runbox Setup",
			fmt.Sprintf("%s · %s/%s", verStr, plat.OSName(), runtime.GOARCH),
			[][2]string{
				{"Service", plat.ServiceBackend()},
				{"Config", *envFile},
			},
		)
	} else {
		fmt.Fprintln(stdout)
		fmt.Fprintln(stdout, ui.renderCard(
			fmt.Sprintf("Runbox Setup · %s (%s/%s)", verStr, plat.OSName(), runtime.GOARCH),
			[][2]string{
				{"Service", plat.ServiceBackend()},
				{"Config", *envFile},
			},
		))
	}

	if normalizeLang(*langFlag) == "" {
		if useHuh {
			chosenLang := firstNonEmpty(p.lang, "zh")
			err := runHuhField(
				stdin,
				stdout,
				huh.NewSelect[string]().
					Title("请选择语言 / Select language").
					Options(
						huh.NewOption("简体中文 (Chinese)", "zh"),
						huh.NewOption("English", "en"),
					).
					Value(&chosenLang),
			)
			if err != nil {
				if errors.Is(err, huh.ErrUserAborted) {
					ui.printRailEnd(stdout, false, "已取消 / Canceled.")
					return nil
				}
				return err
			}
			p.lang = chosenLang
			ui.printRailStep(stdout, p.tr("界面语言", "Language"), p.tr("简体中文", "English"))
		} else {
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
	}

	if *alreadyInstalled {
		action := "exit"
		curRole := normalizeRoleLabel(existing["RUNBOX_ROLE"], existing["RUNBOX_ADVERTISE_URL"])
		curAddr := firstNonEmpty(existing["RUNBOX_ADDR"], ":8099")
		installedRows := [][2]string{
			{p.tr("当前角色", "Current role"), curRole},
			{p.tr("服务监听", "Listen address"), curAddr},
		}
		if useHuh {
			ui.printRailSection(
				stdout,
				p.tr("检测到已安装最新版本 "+verStr, "Runbox "+verStr+" is already installed"),
				installedRows,
			)
			err := runHuhField(
				stdin,
				stdout,
				huh.NewSelect[string]().
					Title(p.tr("选择要执行的操作", "Choose an action")).
					Options(
						huh.NewOption(p.tr("保持现有配置并退出（推荐）", "Keep current configuration and exit"), "exit"),
						huh.NewOption(p.tr("重新配置（部署模式 / 端口 / 沙箱镜像）", "Reconfigure mode, listen port & image"), "setup"),
						huh.NewOption(p.tr("重启 Runbox 后台服务", "Restart Runbox background service"), "restart"),
					).
					Value(&action),
			)
			if err != nil {
				if errors.Is(err, huh.ErrUserAborted) {
					ui.printRailEnd(stdout, false, p.tr("保持现有配置，未做变更。", "Kept existing configuration."))
					return nil
				}
				return err
			}
			if action == "exit" {
				ui.printRailEnd(stdout, true, p.tr("保持现有配置，未做变更。", "Kept existing configuration."))
				return nil
			}
			if action == "restart" {
				ui.printRailStep(stdout, p.tr("执行操作", "Action"), p.tr("重启后台服务", "Restart service"))
				if rErr := serviceControl("restart", *envFile, stdout, true); rErr != nil {
					ui.printRailEnd(stdout, false, rErr.Error())
					return rErr
				}
				ui.printRailEnd(stdout, true, p.tr("后台服务已重启。", "Background service restarted."))
				return nil
			}
			ui.printRailStep(stdout, p.tr("执行操作", "Action"), p.tr("重新配置", "Reconfigure"))
		} else {
			fmt.Fprintln(stdout, ui.renderCard(
				p.tr("检测到已安装最新版本 "+verStr, "Runbox "+verStr+" is Already Installed"),
				installedRows,
			))
			p.println(p.tr("  1) 保持现有配置并退出 [默认]\n  2) 修改配置（进入配置向导）\n  3) 重启后台服务", "  1) Keep current config & exit [Default]\n  2) Reconfigure\n  3) Restart service"))
			ans := p.askLine(p.tr("请输入编号 [1-3]", "Enter choice [1-3]"), "1")
			switch ans {
			case "2":
				action = "setup"
			case "3":
				action = "restart"
			default:
				return nil
			}
			if action == "restart" {
				return serviceControl("restart", *envFile, stdout, true)
			}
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
		railOpen:         useHuh,
		presetAddr:       firstNonEmpty(*portFlag, *addrFlag),
		presetAdminAddr:  firstNonEmpty(*adminPortFlag, *adminAddrFlag),
	})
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

func collectWizardSelectionsHuh(p *prompter, opts wizardOptions) (*wizardSelections, error) {
	plat := platform.Current()
	existing := opts.existing
	ui := newUIStyles(p.out)

	modeChoice := currentModeChoice(existing)
	if err := runHuhField(
		p.in,
		p.out,
		huh.NewSelect[string]().
			Title(p.tr("选择部署模式", "Select deployment mode")).
			Description(p.tr("使用 ↑/↓ 选择本机角色，按 Enter 确认", "Use ↑/↓ to select host role, Enter to confirm")).
			Options(
				huh.NewOption(p.tr("单机服务 (server)       单端口承载沙箱 API 与 /admin 管理台", "Single-host Server      Unified port for API & /admin console"), "server"),
				huh.NewOption(p.tr("集群主节点 (cluster)    内置 SQLite 主控，接收从节点注册", "Cluster Server          Built-in SQLite master + Worker join"), "cluster-server"),
				huh.NewOption(p.tr("集群从节点 (worker)     连接已有主节点，承载沙箱容器算力", "Cluster Worker          Compute host joining an existing Server"), "worker"),
			).
			Value(&modeChoice),
	); err != nil {
		return nil, err
	}
	ui.printRailStep(p.out, p.tr("部署模式", "Deployment mode"), modeChoiceLabel(p, modeChoice))

	prefAddr := firstNonEmpty(opts.presetAddr, existing["RUNBOX_ADDR"], ":8099")
	defAddr, bizPort, origPort, shifted := suggestFreeListenAddr(prefAddr, "", 0, true)
	if !opts.checkOccupancy {
		if norm, pt, nErr := normalizeListenAddr(prefAddr, ""); nErr == nil {
			defAddr, bizPort, shifted = norm, pt, false
		}
	}
	if shifted {
		ui.printRailNote(p.out, true, p.tr(
			fmt.Sprintf("端口 %d 已被本机其他进程占用，已自动切换为空闲地址 %s", origPort, defAddr),
			fmt.Sprintf("Port %d is already in use; switched default to free address %s", origPort, defAddr),
		))
	}

	addrInput := defAddr
	adminEnabled := modeChoice != "worker" && existing["RUNBOX_ADMIN_ENABLED"] != "false"
	schedulable := existing["RUNBOX_SCHEDULABLE"] != "false"
	controllerInput := existing["RUNBOX_CONTROLLER_URL"]
	joinTokenInput := existing["RUNBOX_JOIN_TOKEN"]

	if opts.askImageAndPorts {
		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("服务监听端口或地址", "Service listen port or address")).
				Description(p.tr("沙箱 API 与 /admin 共用该端口，可直接填端口号（如 8099 或 :8099）", "Serves both API and /admin console (e.g. 8099 or :8099)")).
				Value(&addrInput).
				Validate(func(v string) error {
					norm, _, nErr := normalizeListenAddr(v, "")
					if nErr != nil {
						return errors.New(p.tr("请输入有效端口号 (1-65535) 或 主机:端口", "Enter a valid port (1-65535) or host:port"))
					}
					if opts.checkOccupancy && !isListenAddrFree(norm, true) {
						return fmt.Errorf(p.tr("地址 %s 当前已被其他进程占用，请换一个端口", "%s is already in use by another process"), norm)
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		normAddr, _, _ := normalizeListenAddr(addrInput, "")
		ui.printRailStep(p.out, p.tr("监听地址", "Listen address"), normAddr)

		if modeChoice == "server" {
			if err := runHuhField(
				p.in,
				p.out,
				huh.NewConfirm().
					Title(p.tr("开启 /admin 网页管理后台?", "Enable /admin Web Console?")).
					Description(p.tr("支持在浏览器管理业务空间密钥、预热池与容器运行状态", "Manage space tokens, warm pools, and live containers in browser")).
					Affirmative(p.tr("开启", "Enable")).
					Negative(p.tr("关闭", "Disable")).
					Value(&adminEnabled),
			); err != nil {
				return nil, err
			}
			adminSummary := p.tr("关闭", "Disabled")
			if adminEnabled {
				adminSummary = p.tr("开启 (/admin)", "Enabled (/admin)")
			}
			ui.printRailStep(p.out, p.tr("管理后台", "Web Console"), adminSummary)
		}
	}
	addr, bizPort, _ := normalizeListenAddr(addrInput, "")

	var adminAddr string
	if strings.TrimSpace(opts.presetAdminAddr) != "" {
		norm, pt, err := normalizeListenAddr(opts.presetAdminAddr, "127.0.0.1")
		if err != nil {
			return nil, err
		}
		if pt == bizPort {
			return nil, fmt.Errorf("--admin-port (%d) cannot match --port (%d)", pt, bizPort)
		}
		adminAddr = norm
	}

	localIP := detectHostIP()
	advertiseURL := ""
	controllerURL := ""
	allowHTTP := existing["RUNBOX_ALLOW_HTTP_CLUSTER"] == "true"
	role := "server"

	switch modeChoice {
	case "cluster-server":
		adminEnabled = true
		defAdv := existing["RUNBOX_ADVERTISE_URL"]
		if defAdv != "" {
			defAdv = replaceOriginPort(defAdv, bizPort)
		} else if localIP != "" {
			defAdv = fmt.Sprintf("https://%s:%d", localIP, bizPort)
		}
		advInput := defAdv
		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("主节点对外访问地址", "Cluster Server reachable URL")).
				Description(p.tr("供业务 SDK 与集群从节点访问的完整地址（如 https://box1.example.com:8099）", "Reachable origin for SDKs and Workers (e.g. https://box1.example.com:8099)")).
				Placeholder("https://box1.example.com:8099").
				Value(&advInput).
				Validate(func(v string) error {
					_, e := config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(v), "/"), true)
					if e != nil {
						return errors.New(p.tr("请输入合法的 http(s)://主机[:端口]", "Expected http(s)://host[:port]"))
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		advertiseURL, _ = config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(advInput), "/"), true)
		controllerURL = advertiseURL
		if strings.HasPrefix(advertiseURL, "http://") {
			allowHTTP = true
		}
		ui.printRailStep(p.out, p.tr("主节点地址", "Advertise URL"), advertiseURL)

		if err := runHuhField(
			p.in,
			p.out,
			huh.NewConfirm().
				Title(p.tr("主节点同时运行沙箱容器?", "Also run sandbox containers on this host?")).
				Description(p.tr("开启后本机既做控制面也承载容器；关闭后仅做纯调度控制节点", "Disable if this Server should act as a dedicated control-plane node")).
				Affirmative(p.tr("开启调度", "Yes")).
				Negative(p.tr("仅做主控", "Control-only")).
				Value(&schedulable),
		); err != nil {
			return nil, err
		}
		schedLabel := p.tr("仅做控制节点", "Control-plane only")
		if schedulable {
			schedLabel = p.tr("参与运行容器", "Schedulable")
		}
		ui.printRailStep(p.out, p.tr("本机调度", "Local scheduling"), schedLabel)

	case "worker":
		role = "worker"
		adminEnabled = false
		for {
			if err := runHuhField(
				p.in,
				p.out,
				huh.NewInput().
					Prompt("› ").
					Title(p.tr("主节点地址", "Cluster Server URL")).
					Description(p.tr("填入集群主节点的对外访问地址（如 https://box1.example.com:8099）", "Reachable URL of the Cluster Server (e.g. https://box1.example.com:8099)")).
					Placeholder("https://box1.example.com:8099").
					Value(&controllerInput).
					Validate(func(v string) error {
						_, e := config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(v), "/"), true)
						if e != nil {
							return errors.New(p.tr("请输入合法的 http(s)://主机[:端口]", "Expected http(s)://host[:port]"))
						}
						return nil
					}),
			); err != nil {
				return nil, err
			}
			controllerURL, _ = config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(controllerInput), "/"), true)
			if !opts.doProbe || probeHealth(controllerURL) == nil {
				break
			}
			useAnyway := false
			if err := runHuhField(
				p.in,
				p.out,
				huh.NewConfirm().
					Title(p.tr("未能连通 "+controllerURL+"/health，是否仍使用该地址?", "Could not reach "+controllerURL+"/health. Use this URL anyway?")).
					Affirmative(p.tr("继续使用", "Use anyway")).
					Negative(p.tr("重新输入", "Re-enter")).
					Value(&useAnyway),
			); err != nil {
				return nil, err
			}
			if useAnyway {
				break
			}
		}
		ui.printRailStep(p.out, p.tr("主节点地址", "Cluster Server"), controllerURL)

		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("集群 Join Token", "Cluster Join Token")).
				Description(p.tr("在主节点执行 runbox join-command 获取（形如 rbj_...）", "Run 'runbox join-command' on the Cluster Server to get token (rbj_...)")).
				Value(&joinTokenInput).
				Validate(func(v string) error {
					t := strings.TrimSpace(v)
					if t == "" || strings.ContainsAny(t, " \t\r\n") {
						return errors.New(p.tr("Join Token 不能为空且不能包含空格", "Join Token cannot be empty or contain spaces"))
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		joinTokenInput = strings.TrimSpace(joinTokenInput)
		ui.printRailStep(p.out, "Join Token", maskSecretPreview(joinTokenInput))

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
		advInput := defAdv
		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("本机对外访问地址", "This Worker's reachable URL")).
				Description(p.tr("供业务 SDK 直连本机沙箱的地址，不能与主节点地址相同", "Direct URL for SDK sandbox traffic; must differ from Server URL")).
				Value(&advInput).
				Validate(func(v string) error {
					normAdv, e := config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(v), "/"), true)
					if e != nil {
						return errors.New(p.tr("请输入合法的 http(s)://主机[:端口]", "Expected http(s)://host[:port]"))
					}
					if normAdv == controllerURL {
						return errors.New(p.tr("从节点地址不能与主节点地址相同", "Worker URL must differ from Server URL"))
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		advertiseURL, _ = config.EndpointWithScheme(strings.TrimRight(strings.TrimSpace(advInput), "/"), true)
		if strings.HasPrefix(controllerURL, "http://") || strings.HasPrefix(advertiseURL, "http://") {
			allowHTTP = true
		}
		ui.printRailStep(p.out, p.tr("本机对外地址", "Worker URL"), advertiseURL)
	}

	poolEnabled := true
	if modeChoice == "cluster-server" && !schedulable {
		poolEnabled = false
	}

	imageSpec := existing["RUNBOX_POOL_IMAGE"]
	warmPool := firstNonEmpty(existing["RUNBOX_WARM_POOL_SIZE"], "1")
	mergeDaemonMirrors := opts.chinaMirror

	if poolEnabled && opts.askImageAndPorts {
		tierChoice := "full"
		if strings.HasSuffix(imageSpec, "-toolbox") {
			tierChoice = "toolbox"
		} else if strings.HasSuffix(imageSpec, "-minimal") {
			tierChoice = "minimal"
		}

		sock := firstNonEmpty(os.Getenv("RUNBOX_DOCKER_SOCKET"), existing["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
		sysMirrors := inspectSystemDockerMirrors(sock)
		if len(sysMirrors) > 0 {
			ui.printRailNote(p.out, false, p.tr(
				"已检测到本机 Docker 镜像加速源 ("+strings.Join(sysMirrors, ", ")+")，将直接复用",
				"Detected local Docker registry mirrors ("+strings.Join(sysMirrors, ", ")+"); reusing directly",
			))
			mergeDaemonMirrors = false
		}

		if err := runHuhField(
			p.in,
			p.out,
			huh.NewSelect[string]().
				Title(p.tr("选择默认沙箱容器镜像", "Select default sandbox container image")).
				Description(p.tr("使用 ↑/↓ 选择预装运行环境，按 Enter 确认", "Use ↑/↓ to choose pre-installed runtime tier, Enter to confirm")).
				Options(
					huh.NewOption(p.tr("full      全功能 · Python / Node / 编译工具 / 中文 XeLaTeX / LibreOffice / 科学计算", "full      Full stack · Python, Node, compilers, XeLaTeX, LibreOffice, SciPy"), "full"),
					huh.NewOption(p.tr("toolbox   开发构建 · Python / Node / C/C++ 编译 / pytest / TypeScript / 代码检查", "toolbox   Dev & build · Python, Node, C/C++ toolchain, pytest, TypeScript"), "toolbox"),
					huh.NewOption(p.tr("minimal   轻量基础 · Python / Node.js / Git / ripgrep / PDF 文本提取", "minimal   Lightweight · Python, Node.js, Git, ripgrep, PDF text extraction"), "minimal"),
				).
				Value(&tierChoice),
		); err != nil {
			return nil, err
		}
		imageSpec = resolveImageName(tierChoice, version)
		ui.printRailStep(p.out, p.tr("默认沙箱镜像", "Default image"), tierChoice+" ("+imageSpec+")")

		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("容器预热池数量", "Warm standby pool size")).
				Description(p.tr("常驻待命的空沙箱数（范围 0–64，填 0 表示按需启动不预热）", "Pre-warmed idle containers ready for instant claim (0–64, 0 disables)")).
				Value(&warmPool).
				Validate(func(v string) error {
					n, e := strconv.Atoi(strings.TrimSpace(v))
					if e != nil || n < 0 || n > 64 {
						return errors.New(p.tr("请输入 0 到 64 之间的整数", "Enter an integer between 0 and 64"))
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		warmPool = strings.TrimSpace(warmPool)
		ui.printRailStep(p.out, p.tr("预热池容量", "Warm pool size"), warmPool)

		if len(sysMirrors) == 0 && p.lang == "zh" && !opts.chinaMirror {
			mergeDaemonMirrors = true
			if err := runHuhField(
				p.in,
				p.out,
				huh.NewConfirm().
					Title("写入国内 Docker 镜像加速源到 daemon.json?").
					Description("本机尚未配置镜像加速源，写入后可加快沙箱镜像拉取").
					Affirmative("配置加速").
					Negative("暂不修改").
					Value(&mergeDaemonMirrors),
			); err != nil {
				return nil, err
			}
			mirrorSummary := "暂不修改"
			if mergeDaemonMirrors {
				mirrorSummary = "写入 daemon.json"
			}
			ui.printRailStep(p.out, "镜像加速源", mirrorSummary)
		}
	}

	sel := &wizardSelections{
		modeChoice:    modeChoice,
		role:          role,
		addr:          addr,
		bizPort:       bizPort,
		adminEnabled:  boolStr(adminEnabled),
		adminAddr:     adminAddr,
		poolEnabled:   boolStr(poolEnabled),
		schedulable:   boolStr(schedulable),
		allowHTTP:     allowHTTP,
		controllerURL: controllerURL,
		advertiseURL:  advertiseURL,
		joinToken:     joinTokenInput,
		imageSpec:     imageSpec,
		warmPool:      warmPool,
		mergeDaemon:   mergeDaemonMirrors,
	}

	ui.printRailSection(p.out, p.tr("配置总览", "Configuration Summary"), buildReviewRows(p, sel))
	confirmed := true
	if err := runHuhField(
		p.in,
		p.out,
		huh.NewConfirm().
			Title(p.tr("确认写入配置并应用?", "Save configuration and apply?")).
			Affirmative(p.tr("确认应用", "Save & Apply")).
			Negative(p.tr("取消", "Cancel")).
			Value(&confirmed),
	); err != nil {
		return nil, err
	}
	if !confirmed {
		ui.printRailEnd(p.out, false, p.tr("已取消配置变更。", "Configuration canceled."))
		return nil, nil
	}
	ui.printRailStep(p.out, p.tr("确认变更", "Confirmation"), p.tr("写入配置并应用", "Save & Apply"))
	return sel, nil
}

func collectWizardSelectionsAccessible(p *prompter, opts wizardOptions) (*wizardSelections, error) {
	existing := opts.existing

	p.println("")
	p.println(p.tr("[1/3] 请选择部署模式:", "[1/3] Select deployment mode:"))
	p.println(p.tr(
		"  1) 单机服务 (server) · 单端口同时承载沙箱 API 与 /admin 后台 [默认]",
		"  1) Single-host Server (server) · Unified port for API & /admin console [Default]",
	))
	p.println(p.tr(
		"  2) 集群主节点 (server + cluster) · 多机第 1 台，内置 SQLite 并接收从节点加入",
		"  2) Cluster Server (server + cluster) · First cluster host, built-in SQLite + Worker registration",
	))
	p.println(p.tr(
		"  3) 加入已有集群 (worker) · 多机第 2..N 台，输入主节点地址与 Join Token",
		"  3) Cluster Worker (worker) · Compute host joining an existing Server",
	))

	modeChoice := "server"
	role := "server"
	for {
		choice := strings.ToLower(p.askLine(p.tr("请输入编号 [1-3]", "Enter choice [1-3]"), "1"))
		switch choice {
		case "1", "server", "standalone":
			modeChoice = "server"
			role = "server"
		case "2", "primary", "cluster":
			modeChoice = "cluster-server"
			role = "server"
		case "3", "worker":
			modeChoice = "worker"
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

	var adminAddr string
	if strings.TrimSpace(opts.presetAdminAddr) != "" {
		norm, pt, err := normalizeListenAddr(opts.presetAdminAddr, "127.0.0.1")
		if err != nil {
			return nil, err
		}
		if pt == bizPort {
			return nil, fmt.Errorf("--admin-port (%d) cannot match --port (%d)", pt, bizPort)
		}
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

	bizPrompt := p.tr("统一监听端口或地址（API 与 /admin 共用，可直接填如 8099）", "Service listen port or address (serves both API & /admin, e.g. 8099)")

	switch modeChoice {
	case "server":
		if opts.askImageAndPorts {
			addr, bizPort = askAvailableListenAddr(p, bizPrompt, addr, "", 0, opts.checkOccupancy)
			if p.askYesNo(p.tr("是否开启 /admin 网页管理后台?", "Enable /admin Web Console?"), true) {
				adminEnabled = "true"
			} else {
				adminEnabled = "false"
			}
		}
	case "cluster-server":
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
			p.tr("主节点对外访问地址（供 SDK 与从节点连接）", "Cluster Server reachable URL (for SDKs & Workers)"),
			defAdv,
		)
		controllerURL = advertiseURL
		if isHTTP {
			allowHTTP = true
		}
		if p.askYesNo(p.tr("主节点是否同时运行沙箱容器 (schedulable)?", "Also run sandbox containers on this host?"), true) {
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
				p.tr("主节点地址（如 https://box1.example.com:8099）", "Cluster Server URL"),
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
			p.println(p.tr("  从节点对外地址不能与主节点地址相同。", "  Worker URL must differ from Server URL."))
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

	sel := &wizardSelections{
		modeChoice:    modeChoice,
		role:          role,
		addr:          addr,
		bizPort:       bizPort,
		adminEnabled:  adminEnabled,
		adminAddr:     adminAddr,
		poolEnabled:   poolEnabled,
		schedulable:   schedulable,
		allowHTTP:     allowHTTP,
		controllerURL: controllerURL,
		advertiseURL:  advertiseURL,
		joinToken:     joinToken,
		imageSpec:     imageSpec,
		warmPool:      warmPool,
		mergeDaemon:   opts.chinaMirror,
	}

	printReviewCard(p, sel)
	if !p.askYesNo(p.tr("确认写入配置并应用?", "Save configuration and apply?"), true) {
		p.println(p.tr("已取消配置变更。", "Configuration canceled."))
		return nil, nil
	}
	return sel, nil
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
			rows = append(rows, [2]string{p.tr("管理台地址", "Admin console"), "http://" + sel.adminAddr + "/admin/"})
		} else {
			rows = append(rows, [2]string{p.tr("管理台路径", "Admin console"), normalizeLocalURL(sel.addr, "http://127.0.0.1:8099") + "/admin/"})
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

	updates := map[string]string{
		"RUNBOX_LANG":           p.lang,
		"RUNBOX_ROLE":           sel.role,
		"RUNBOX_ADDR":           sel.addr,
		"RUNBOX_ADMIN_ENABLED":  sel.adminEnabled,
		"RUNBOX_ADMIN_ADDR":     sel.adminAddr,
		"RUNBOX_POOL_ENABLED":   sel.poolEnabled,
		"RUNBOX_SCHEDULABLE":    sel.schedulable,
		"RUNBOX_WARM_POOL_SIZE": sel.warmPool,
	}
	if strings.TrimSpace(existing["RUNBOX_ROOT"]) == "" {
		updates["RUNBOX_ROOT"] = plat.DefaultRootDir()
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

	if err := updateEnvFile(opts.envFile, updates); err != nil {
		return err
	}
	noteOK(p.tr("配置已保存至 "+opts.envFile, "Configuration saved to "+opts.envFile))

	if opts.doRestart {
		sock := firstNonEmpty(os.Getenv("RUNBOX_DOCKER_SOCKET"), existing["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
		if sel.mergeDaemon {
			if len(inspectSystemDockerMirrors(sock)) == 0 {
				if changed, mErr := mergeDockerDaemonMirrors(plat.DefaultDockerDaemonJSON(), defaultChinaDockerDaemonMirrors); mErr == nil && changed {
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
			noteWarn(p.tr("服务启动提示: "+err.Error(), "Service start note: "+err.Error()))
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
		nextRows = append(nextRows, [2]string{p.tr("网页管理后台", "Web Console"), ui.code.Render(adminLink)})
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
	case "server", "standalone":
		fs := flag.NewFlagSet("mode server", flag.ContinueOnError)
		envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
		portFlag := fs.String("port", "", "service port or host:port (e.g. 8099 or :18099)")
		addrFlag := fs.String("addr", "", "alias for --port")
		adminPortFlag := fs.String("admin-port", "", "optional separate Admin UI port or host:port")
		adminAddrFlag := fs.String("admin-addr", "", "alias for --admin-port")
		chinaMirror := fs.Bool("china-mirror", false, "enable mainland China registry mirror fallback")
		restart := fs.Bool("restart", false, "restart runboxd service after switching")
		if err := parseInterspersed(fs, rest); err != nil {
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
	fileEnv := readEnvFile(*envFile)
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
	fmt.Fprintf(stdout, "# Existing Linux / macOS / Windows host with runbox installed:\nsudo runbox join %s --token '%s' --advertise %s%s --restart\n\n# Fresh Linux / macOS host (Mainland China / Gitee mirror):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --mirror cn --controller %s --join-token '%s' --advertise %s%s\n\n# Fresh Linux / macOS host (Global / GitHub):\ncurl -fL --progress-bar %s -o install.sh && sudo sh install.sh -y --controller %s --join-token '%s' --advertise %s%s\n",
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

	fileEnv := readEnvFile(*envFile)
	schedVal := "false"
	if enable {
		schedVal = "true"
	}
	_ = updateEnvFile(*envFile, map[string]string{"RUNBOX_SCHEDULABLE": schedVal})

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

func cmdServiceAction(action string, args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet(action, flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	wait := fs.Bool("wait", action != "stop", "wait briefly for /health after start or restart")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	return serviceControl(action, *envFile, stdout, *wait)
}

func serviceControl(action, envFile string, stdout io.Writer, waitReady bool) error {
	plat := platform.Current()
	if err := plat.ServiceControl(action, envFile, stdout); err != nil {
		return err
	}
	if !waitReady || action == "stop" {
		return nil
	}
	fileEnv := readEnvFile(envFile)
	dataURL := normalizeLocalURL(firstNonEmpty(os.Getenv("RUNBOX_URL"), fileEnv["RUNBOX_ADDR"]), "http://127.0.0.1:8099")
	c := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := c.Get(dataURL + "/health"); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("runboxd did not respond at %s/health within 10s (run 'runbox logs -n 30' to inspect)", dataURL)
}

func cmdLogs(args []string, stdout io.Writer) error {
	plat := platform.Current()
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	follow := fs.Bool("f", false, "follow live log output")
	lines := fs.Int("n", 100, "number of recent log lines")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}
	return plat.StreamLogs(*lines, *follow, *envFile, stdout)
}
