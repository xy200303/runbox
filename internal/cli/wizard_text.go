package cli

import (
	"fmt"
	"strings"
)

func collectWizardSelectionsAccessible(p *prompter, opts wizardOptions) (*wizardSelections, error) {
	existing := opts.existing
	defaults := wizardDefaults(opts)

	p.println("")
	p.println(p.tr("[1/3] 请选择部署模式:", "[1/3] Select deployment mode:"))
	p.println(p.tr(
		"  1) 单机服务 (server) · 单端口同时承载沙箱 API 与 /admin 后台 [默认]",
		"  1) Single-host Server (server) · Unified port for API & Admin (/admin/) [Default]",
	))
	p.println(p.tr(
		"  2) 集群主节点 (server + cluster) · 多机第 1 台，内置 SQLite 并接收从节点加入",
		"  2) Cluster Server (server + cluster) · First cluster host, built-in SQLite + Worker registration",
	))
	p.println(p.tr(
		"  3) 加入已有集群 (worker) · 多机第 2..N 台，输入主节点地址与 Join Token",
		"  3) Cluster Worker (worker) · Compute host joining an existing Server",
	))

	modeChoice := defaults.modeChoice
	defaultChoice := map[string]string{"server": "1", "cluster-server": "2", "worker": "3"}[modeChoice]
	role := "server"
	for {
		choice := strings.ToLower(p.askLine(p.tr("请输入编号 [1-3]", "Enter choice [1-3]"), defaultChoice))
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

	addr := defaults.addr
	if norm, _, err := normalizeListenAddr(addr, ""); err == nil {
		addr = norm
	}
	bizPort := extractPortOrDefault(addr, 8099)

	adminAddr, adminErr := wizardAdminAddr(opts, bizPort)
	if adminErr != nil {
		return nil, adminErr
	}

	adminEnabled := defaults.adminEnabled
	poolEnabled := "true"
	schedulable := defaults.schedulable
	allowHTTP := defaults.allowHTTP
	controllerURL := ""
	advertiseURL := ""
	joinToken := ""
	localIP := detectHostIP()

	bizPrompt := p.tr("统一监听端口或地址（API 与 /admin 共用，可直接填如 8099）", "Service listen port or address (serves both API & /admin, e.g. 8099)")

	switch modeChoice {
	case "server":
		if opts.askImageAndPorts {
			addr, bizPort = askAvailableListenAddr(p, bizPrompt, addr, "", 0, opts.checkOccupancy)
			if p.askYesNo(p.tr("是否开启 /admin 网页管理后台?", "Enable Runbox Admin at /admin/?"), adminEnabled == "true") {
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
		if p.askYesNo(p.tr("主节点是否同时运行沙箱容器 (schedulable)?", "Also run sandbox containers on this host?"), schedulable == "true") {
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
			if validWizardToken(joinToken) {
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

	imageSpec := defaults.imageSpec
	warmPool := defaults.warmPool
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
			if n, ok := parseWarmPool(wAns); ok {
				warmPool = n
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
