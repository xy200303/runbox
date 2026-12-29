package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
	"github.com/xy200303/runbox/internal/shared/config"
	"github.com/xy200303/runbox/internal/shared/docker"
)

const (
	defaultGitHubRepo = "xy200303/runbox"
	defaultGiteeRepo  = "xiaoyun2003/runbox"
)

func compareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	var out [3]int
	clean := strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(clean, "-+"); idx >= 0 {
		clean = clean[:idx]
	}
	parts := strings.Split(clean, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, _ := strconv.Atoi(parts[i])
		out[i] = n
	}
	return out
}

// upgradeOfficialImageTag bumps an official xy200303/runbox:v<old>[-variant]
// reference to targetVer while leaving custom user images untouched.
func upgradeOfficialImageTag(currentImage, targetVer string) (newImage string, shouldUpdateEnv bool) {
	v := strings.TrimPrefix(strings.TrimSpace(targetVer), "v")
	trimmed := strings.TrimSpace(currentImage)
	if trimmed == "" {
		return "xy200303/runbox:v" + v, false
	}
	const prefix = "xy200303/runbox:v"
	if !strings.HasPrefix(trimmed, prefix) {
		return trimmed, false
	}
	switch {
	case strings.HasSuffix(trimmed, "-minimal"):
		return fmt.Sprintf("xy200303/runbox:v%s-minimal", v), true
	case strings.HasSuffix(trimmed, "-toolbox"):
		return fmt.Sprintf("xy200303/runbox:v%s-toolbox", v), true
	default:
		return fmt.Sprintf("xy200303/runbox:v%s", v), true
	}
}

var stableReleaseTag = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

type releaseSource struct {
	name, mirror string
	web, api     string
}

// The public latest-release redirect is independent of the anonymous API
// quota. Read only its Location header, never an HTML page or an installer.
func (src releaseSource) latest(ctx context.Context, client *http.Client) (string, error) {
	// Bound the whole attempt so a stalled mirror cannot delay fallback twice.
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tag, webErr := lookupReleaseTag(ctx, client, http.MethodHead, src.web+"/releases/latest")
	if webErr == nil {
		return tag, nil
	}
	if ctx.Err() != nil {
		return "", webErr
	}
	tag, apiErr := lookupReleaseTag(ctx, client, http.MethodGet, src.api+"/releases/latest")
	if apiErr != nil {
		return "", fmt.Errorf("release page: %w, API: %w", webErr, apiErr)
	}
	return tag, nil
}

func lookupReleaseTag(ctx context.Context, client *http.Client, method, endpoint string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	var tag string
	if method == http.MethodHead {
		switch resp.StatusCode {
		case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		default:
			return "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		target, err := resp.Location()
		prefix := strings.TrimSuffix(req.URL.Path, "/latest") + "/tag/"
		if err != nil || target.Scheme != req.URL.Scheme || target.Host != req.URL.Host || target.User != nil ||
			!strings.HasPrefix(target.Path, prefix) {
			return "", errors.New("unexpected release redirect")
		}
		tag = strings.TrimPrefix(target.Path, prefix)
	} else {
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		var payload struct {
			TagName string `json:"tag_name"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
			return "", fmt.Errorf("decode release: %w", err)
		}
		tag = strings.TrimSpace(payload.TagName)
	}
	if !stableReleaseTag.MatchString(tag) {
		return "", errors.New("missing or invalid stable release tag")
	}
	return "v" + strings.TrimPrefix(tag, "v"), nil
}

func detectMirrorAndLatestVersion(ctx context.Context, mirrorMode, preferLang string, transport http.RoundTripper) (string, string, error) {
	ghRepo := firstNonEmpty(os.Getenv("RUNBOX_GITHUB_REPO"), defaultGitHubRepo)
	gtRepo := firstNonEmpty(os.Getenv("RUNBOX_GITEE_REPO"), defaultGiteeRepo)
	sources := []releaseSource{
		{"GitHub", "global", "https://github.com/" + ghRepo, "https://api.github.com/repos/" + ghRepo},
		{"Gitee", "cn", "https://gitee.com/" + gtRepo, "https://gitee.com/api/v5/repos/" + gtRepo},
	}
	if mirrorMode == "cn" || (mirrorMode != "global" && strings.HasPrefix(strings.ToLower(preferLang), "zh")) {
		sources[0], sources[1] = sources[1], sources[0]
	}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	var failures []error
	for _, src := range sources {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		tag, err := src.latest(ctx, client)
		if err == nil {
			return src.mirror, tag, nil
		}
		failures = append(failures, fmt.Errorf("%s: %w", src.name, err))
	}
	return "", "", errors.Join(failures...)
}

func downloadAssetFromReleaseBase(ctx context.Context, baseReleaseURL, assetName, destPath string, stdout io.Writer) error {
	expectedSHA := ""
	metaClient := &http.Client{Timeout: 10 * time.Second}
	if sReq, sErr := http.NewRequestWithContext(ctx, http.MethodGet, baseReleaseURL+"/SHA256SUMS", nil); sErr == nil {
		if sResp, dErr := metaClient.Do(sReq); dErr == nil {
			if sResp.StatusCode == http.StatusOK {
				raw, _ := io.ReadAll(io.LimitReader(sResp.Body, 64<<10))
				for _, line := range strings.Split(string(raw), "\n") {
					fields := strings.Fields(line)
					if len(fields) >= 2 && fields[1] == assetName {
						expectedSHA = strings.ToLower(fields[0])
						break
					}
				}
			}
			sResp.Body.Close()
		}
	}

	// Windows ZIP packages are unpacked directly by the elevated process.
	if strings.HasSuffix(assetName, ".zip") && expectedSHA == "" {
		return fmt.Errorf("missing SHA-256 checksum for %s", assetName)
	}
	c := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseReleaseURL+"/"+assetName, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("release download HTTP %d", resp.StatusCode)
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(out, hasher)

	forceTTY := os.Getenv("RUNBOX_INSTALL_TTY") != ""
	onProg, finish := newByteProgressPrinter(stdout, assetName, forceTTY)
	defer finish()

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 64<<10)
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := writer.Write(buf[:n]); wErr != nil {
				return wErr
			}
			downloaded += int64(n)
			onProg(downloaded, total)
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	if expectedSHA != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != expectedSHA {
			return fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expectedSHA, actual)
		}
	}
	return nil
}

func downloadReleaseAsset(ctx context.Context, mirrorMode, tag, assetName, destPath string, stdout io.Writer) error {
	gtRepo := firstNonEmpty(os.Getenv("RUNBOX_GITEE_REPO"), defaultGiteeRepo)
	ghRepo := firstNonEmpty(os.Getenv("RUNBOX_GITHUB_REPO"), defaultGitHubRepo)
	gtBase := fmt.Sprintf("https://gitee.com/%s/releases/download/%s", gtRepo, tag)
	ghBase := fmt.Sprintf("https://github.com/%s/releases/download/%s", ghRepo, tag)

	if mirrorMode == "cn" {
		if err := downloadAssetFromReleaseBase(ctx, gtBase, assetName, destPath, stdout); err == nil {
			return nil
		}
		return downloadAssetFromReleaseBase(ctx, ghBase, assetName, destPath, stdout)
	}
	if err := downloadAssetFromReleaseBase(ctx, ghBase, assetName, destPath, stdout); err == nil {
		return nil
	}
	return downloadAssetFromReleaseBase(ctx, gtBase, assetName, destPath, stdout)
}

func cmdUpgrade(args []string, stdin io.Reader, stdout io.Writer) error {
	return runUpgrade(platform.Current(), args, stdin, stdout)
}

func runUpgrade(plat platform.Adapter, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	envFile := fs.String("env-file", plat.DefaultEnvFile(), "path to runboxd.env")
	targetFlag := fs.String("version", "", "target version tag (default: latest release)")
	mirrorFlag := fs.String("mirror", firstNonEmpty(os.Getenv("RUNBOX_MIRROR"), "auto"), "download mirror: auto | cn | global")
	force := fs.Bool("force", false, "reinstall even if already on target version")
	checkOnly := fs.Bool("check", false, "only check for updates without installing")
	reconfigure := fs.Bool("reconfigure", false, "open interactive setup wizard after upgrading")
	noRestart := fs.Bool("no-restart", false, "do not restart runboxd service after upgrading")
	if err := parseInterspersed(fs, args); err != nil {
		return err
	}

	ui := newUIStyles(stdout)
	existing, configErr := config.ReadEnvFile(*envFile)
	lang := firstNonEmpty(existing["RUNBOX_LANG"], "zh")
	tr := func(zh, en string) string {
		if strings.HasPrefix(strings.ToLower(lang), "en") {
			return en
		}
		return zh
	}

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	mirrorMode := strings.ToLower(strings.TrimSpace(*mirrorFlag))
	targetTag := strings.TrimSpace(*targetFlag)
	if targetTag == "" {
		resolvedMirror, latestTag, err := detectMirrorAndLatestVersion(ctx, mirrorMode, lang, http.DefaultTransport)
		if err != nil {
			return fmt.Errorf("%s: %w", tr(
				"无法查询最新版本，可用 runbox upgrade --version vX.Y.Z 指定已发布的版本",
				"could not query latest Runbox release. Specify a published tag with runbox upgrade --version vX.Y.Z",
			), err)
		}
		if mirrorMode == "auto" || mirrorMode == "" {
			mirrorMode = resolvedMirror
		}
		targetTag = latestTag
	} else {
		targetTag = "v" + strings.TrimPrefix(targetTag, "v")
		if mirrorMode == "auto" || mirrorMode == "" {
			if lang == "zh" {
				mirrorMode = "cn"
			} else {
				mirrorMode = "global"
			}
		}
	}

	if strings.ContainsAny(targetTag, "/\\:?#") {
		return fmt.Errorf("invalid release tag %q", targetTag)
	}
	cmp := compareSemver(version, targetTag)
	role := normalizeRoleLabel(existing["RUNBOX_ROLE"], existing["RUNBOX_ADVERTISE_URL"])
	addr := firstNonEmpty(existing["RUNBOX_ADDR"], ":8099")

	if *checkOnly {
		versionLabel := tr("最新版本", "Latest")
		stateText := ui.ok.Render(tr("已是最新版本", "Up to date"))
		if strings.TrimSpace(*targetFlag) != "" {
			// An explicit target skips discovery and may be older than the latest release.
			versionLabel = tr("目标版本", "Target")
			stateText = ui.ok.Render(tr("无需升级", "No upgrade needed"))
		}
		if cmp < 0 {
			stateText = ui.warn.Render(tr("发现新版本 "+targetTag, "Update available: "+targetTag))
		}
		fmt.Fprintln(stdout, ui.renderCard(
			tr("Runbox 版本检查", "Runbox Version Check"),
			[][2]string{
				{tr("当前版本", "Installed"), "v" + strings.TrimPrefix(version, "v")},
				{versionLabel, targetTag},
				{tr("状态", "Status"), stateText},
				{tr("系统平台", "Platform"), fmt.Sprintf("%s/%s (%s)", plat.OSName(), runtime.GOARCH, plat.ServiceBackend())},
			},
		))
		return nil
	}

	// The elevated process must install the same release without another lookup.
	if cmp < 0 || *force || *reconfigure {
		if err := fs.Set("version", targetTag); err != nil {
			return err
		}
		if err := fs.Set("mirror", mirrorMode); err != nil {
			return err
		}
		if done, err := authorizeCommand(plat, fs, stdout); done || err != nil {
			return err
		}
	}

	setupArgs := []string{"--env-file", *envFile}
	if *noRestart {
		setupArgs = append(setupArgs, "--no-restart")
	}
	if cmp >= 0 && !*force {
		rows := [][2]string{
			{tr("当前版本", "Version"), ui.ok.Render("v" + strings.TrimPrefix(version, "v"))},
		}
		if configErr == nil {
			rows = append(rows, [2]string{tr("部署模式", "Role"), role}, [2]string{tr("监听地址", "Listen"), addr})
		}
		rows = append(rows, [2]string{tr("配置文件", "Config"), *envFile})
		fmt.Fprintln(stdout, ui.renderCard(
			tr("Runbox 已是最新版本", "Runbox is Already Up to Date"),
			rows,
			ui.muted.Render(tr(
				"提示: 运行 'runbox setup' 修改配置，或加 '--force' 重新安装当前版本。",
				"Tip: run 'runbox setup' to reconfigure, or pass '--force' to reinstall.",
			)),
		))
		if *reconfigure {
			return cmdSetup(setupArgs, stdin, stdout)
		}
		return nil
	}

	assetName, format, err := plat.ReleaseAssetName(targetTag, runtime.GOARCH)
	if err != nil {
		return err
	}

	mirrorLabel := "GitHub Release"
	if mirrorMode == "cn" {
		mirrorLabel = "Gitee CDN (SHA-256 verified)"
	}
	fmt.Fprintln(stdout, ui.renderCard(
		tr("Runbox 无损升级", "Runbox In-Place Upgrade"),
		[][2]string{
			{tr("版本变更", "Version"), fmt.Sprintf("v%s  →  %s", strings.TrimPrefix(version, "v"), ui.ok.Render(targetTag))},
			{tr("安装包", "Package"), assetName},
			{tr("下载源", "Source"), mirrorLabel},
			{tr("保留配置", "Preserved"), fmt.Sprintf("%s (role=%s, addr=%s)", *envFile, role, addr)},
		},
	))

	tmpDir, err := os.MkdirTemp("", "runbox-upgrade-*")
	if err != nil {
		return err
	}
	_ = os.Chmod(tmpDir, 0o755)
	defer os.RemoveAll(tmpDir)

	pkgPath := filepath.Join(tmpDir, assetName)
	if err := downloadReleaseAsset(ctx, mirrorMode, targetTag, assetName, pkgPath, stdout); err != nil {
		return fmt.Errorf("download %s: %w", assetName, err)
	}

	// Pre-pull the matching sandbox container image via the host Docker service
	// BEFORE restarting runboxd so the daemon cutover window stays minimal.
	if existing["RUNBOX_POOL_ENABLED"] != "false" && role != "controller" {
		newImg, updateEnv := upgradeOfficialImageTag(existing["RUNBOX_POOL_IMAGE"], targetTag)
		sock := firstNonEmpty(os.Getenv("RUNBOX_DOCKER_SOCKET"), existing["RUNBOX_DOCKER_SOCKET"], plat.DefaultDockerEndpoint())
		dkr := docker.NewDockerClient(sock)
		pingCtx, cancelPing := context.WithTimeout(ctx, 4*time.Second)
		dockerOK := dkr.Ping(pingCtx) == nil
		cached := false
		if dockerOK {
			cached, _ = dkr.ImageExists(pingCtx, newImg)
		}
		cancelPing()

		if dockerOK && !cached {
			fmt.Fprintf(stdout, "%s %s\n", ui.title.Render("→"), tr("正在通过本机 Docker 服务预拉取新版沙箱镜像 "+newImg+" ...", "Pre-pulling new sandbox image "+newImg+" via local Docker service..."))
			mirrors := effectivePullMirrors(existing["RUNBOX_IMAGE_MIRRORS"], mirrorMode == "cn")
			if _, pErr := pullImageInteractive(ctx, dkr, newImg, mirrors, stdout); pErr != nil {
				fmt.Fprintf(stdout, "%s %s\n", ui.warn.Render("!"), tr("镜像预拉取未完成，服务重启后将在后台继续拉取: "+pErr.Error(), "Image pre-pull incomplete; daemon will continue in background: "+pErr.Error()))
			}
		}
		if updateEnv {
			if err := updateEnvFile(*envFile, map[string]string{"RUNBOX_POOL_IMAGE": newImg}); err != nil {
				return fmt.Errorf("save pool image in %s: %w", *envFile, err)
			}
		}
	}

	if err := plat.InstallPackage(pkgPath, format, *envFile, stdout); err != nil {
		return fmt.Errorf("install %s: %w", assetName, err)
	}

	if !*noRestart {
		if err := serviceControl("restart", *envFile, stdout, true); err != nil {
			return fmt.Errorf("installed %s but failed to restart runboxd: %w", targetTag, err)
		}
	}

	fmt.Fprintf(stdout, "%s %s\n", ui.ok.Render("✓"), tr("已成功升级至 "+targetTag+"（原有配置与工作区已完整保留）", "Upgraded to "+targetTag+" (configuration and workspaces preserved)"))
	if *reconfigure {
		return cmdSetup(setupArgs, stdin, stdout)
	}
	return nil
}
