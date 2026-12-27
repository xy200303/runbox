package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"strings"

	"charm.land/huh/v2"

	"github.com/xy200303/runbox/internal/cli/platform"
)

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
	if done, err := parseManagedFlags(fs, args, stdout); done || err != nil {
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
