package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"charm.land/huh/v2"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
)

func collectWizardSelectionsHuh(p *prompter, opts wizardOptions) (*wizardSelections, error) {
	plat := platform.Current()
	existing := opts.existing
	ui := newUIStyles(p.out)

	defaults := wizardDefaults(opts)
	modeChoice := defaults.modeChoice
	if err := runHuhField(
		p.in,
		p.out,
		huh.NewSelect[string]().
			Title(p.tr("选择部署模式", "Select deployment mode")).
			Description(p.tr("使用 ↑/↓ 选择本机角色，按 Enter 确认", "Use ↑/↓ to select host role, Enter to confirm")).
			Options(
				huh.NewOption(p.tr("单机服务 (server)       单端口承载沙箱 API 与 /admin 管理台", "Single-host Server      Unified port for API & Admin (/admin/)"), "server"),
				huh.NewOption(p.tr("集群主节点 (cluster)    内置 SQLite 主控，接收从节点注册", "Cluster Server          Built-in SQLite master + Worker join"), "cluster-server"),
				huh.NewOption(p.tr("集群从节点 (worker)     连接已有主节点，承载沙箱容器算力", "Cluster Worker          Compute host joining an existing Server"), "worker"),
			).
			Value(&modeChoice),
	); err != nil {
		return nil, err
	}
	ui.printRailStep(p.out, p.tr("部署模式", "Deployment mode"), modeChoiceLabel(p, modeChoice))

	prefAddr := defaults.addr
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
	adminEnabled := modeChoice != "worker" && defaults.adminEnabled == "true"
	schedulable := defaults.schedulable == "true"
	controllerInput := existing["RUNBOX_CONTROLLER_URL"]
	joinTokenInput := existing["RUNBOX_JOIN_TOKEN"]

	if opts.askImageAndPorts {
		if err := runHuhField(
			p.in,
			p.out,
			huh.NewInput().
				Prompt("› ").
				Title(p.tr("服务监听端口或地址", "Service listen port or address")).
				Description(p.tr("沙箱 API 与 /admin 共用该端口，可直接填端口号（如 8099 或 :8099）", "Serves both API and Admin (/admin/) (e.g. 8099 or :8099)")).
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
					Title(p.tr("开启 /admin 网页管理后台?", "Enable Runbox Admin at /admin/?")).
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
			ui.printRailStep(p.out, p.tr("管理后台", "Admin"), adminSummary)
		}
	}
	addr, bizPort, _ := normalizeListenAddr(addrInput, "")

	adminAddr, adminErr := wizardAdminAddr(opts, bizPort)
	if adminErr != nil {
		return nil, adminErr
	}

	localIP := detectHostIP()
	advertiseURL := ""
	controllerURL := ""
	allowHTTP := defaults.allowHTTP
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
					if !validWizardToken(t) {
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

	imageSpec := defaults.imageSpec
	warmPool := defaults.warmPool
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
					if _, ok := parseWarmPool(v); !ok {
						return errors.New(p.tr("请输入 0 到 64 之间的整数", "Enter an integer between 0 and 64"))
					}
					return nil
				}),
		); err != nil {
			return nil, err
		}
		warmPool, _ = parseWarmPool(warmPool)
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
