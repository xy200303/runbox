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
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/xy200303/runbox/internal/cli/platform"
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

func detectMirrorAndLatestVersion(ctx context.Context, mirrorMode, preferLang string) (resolvedMirror string, tag string, err error) {
	mode := strings.ToLower(strings.TrimSpace(mirrorMode))
	if mode == "" {
		mode = "auto"
	}
	ghRepo := firstNonEmpty(os.Getenv("RUNBOX_GITHUB_REPO"), defaultGitHubRepo)
	gtRepo := firstNonEmpty(os.Getenv("RUNBOX_GITEE_REPO"), defaultGiteeRepo)

	fetchGitee := func() (string, error) {
		c := &http.Client{Timeout: 4 * time.Second}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://gitee.com/%s/raw/packages/latest.txt", gtRepo), nil)
		resp, e := c.Do(req)
		if e != nil {
			return "", e
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("gitee HTTP %d", resp.StatusCode)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		v := strings.TrimSpace(string(raw))
		if v == "" {
			return "", errors.New("empty latest.txt")
		}
		return "v" + strings.TrimPrefix(v, "v"), nil
	}

	fetchGitHub := func() (string, error) {
		c := &http.Client{Timeout: 4 * time.Second}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://api.github.com/repos/%s/releases/latest", ghRepo), nil)
		resp, e := c.Do(req)
		if e != nil {
			return "", e
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("github HTTP %d", resp.StatusCode)
		}
		var payload struct {
			TagName string `json:"tag_name"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&payload); err != nil || payload.TagName == "" {
			return "", errors.New("missing tag_name")
		}
		return "v" + strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v"), nil
	}

	switch mode {
	case "cn":
		if v, e := fetchGitee(); e == nil {
			return "cn", v, nil
		}
		if v, e := fetchGitHub(); e == nil {
			return "cn", v, nil
		}
	case "global":
		if v, e := fetchGitHub(); e == nil {
			return "global", v, nil
		}
		if v, e := fetchGitee(); e == nil {
			return "cn", v, nil
		}
	default:
		if preferLang == "zh" {
			if v, e := fetchGitee(); e == nil {
				return "cn", v, nil
			}
		}
		if v, e := fetchGitHub(); e == nil {
			return "global", v, nil
		}
		if v, e := fetchGitee(); e == nil {
			return "cn", v, nil
		}
	}
	return "", "", errors.New("could not query latest Runbox release from Gitee or GitHub")
}

func downloadAssetFromGiteeChunks(ctx context.Context, tag, assetName, destPath string, stdout io.Writer) error {
	gtRepo := firstNonEmpty(os.Getenv("RUNBOX_GITEE_REPO"), defaultGiteeRepo)
	baseURL := fmt.Sprintf("https://gitee.com/%s/raw/packages/%s", gtRepo, tag)
	metaClient := &http.Client{Timeout: 10 * time.Second}

	getSmall := func(u string) (string, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		resp, err := metaClient.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return string(b), err
	}

	partsTxt, err := getSmall(baseURL + "/" + assetName + ".parts")
	if err != nil {
		return err
	}
	var parts []string
	for _, line := range strings.Split(partsTxt, "\n") {
		if p := strings.TrimSpace(line); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return errors.New("empty .parts manifest")
	}

	expectedSHA := ""
	if sumsTxt, sErr := getSmall(baseURL + "/SHA256SUMS"); sErr == nil {
		for _, line := range strings.Split(sumsTxt, "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == assetName {
				expectedSHA = strings.ToLower(fields[0])
				break
			}
		}
	}

	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	hasher := sha256.New()
	writer := io.MultiWriter(out, hasher)
	dlClient := &http.Client{Timeout: 5 * time.Minute}

	forceTTY := os.Getenv("RUNBOX_INSTALL_TTY") != ""
	onProg, finish := newByteProgressPrinter(stdout, assetName, forceTTY)
	defer finish()

	var totalEst int64 = int64(len(parts)) * (7 << 20)
	var downloaded int64

	for i, part := range parts {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/"+part, nil)
		resp, err := dlClient.Do(req)
		if err != nil {
			return err
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return fmt.Errorf("chunk %s returned HTTP %d", part, resp.StatusCode)
		}
		if i == len(parts)-1 && resp.ContentLength > 0 {
			totalEst = downloaded + resp.ContentLength
		}
		buf := make([]byte, 64<<10)
		for {
			n, rErr := resp.Body.Read(buf)
			if n > 0 {
				if _, wErr := writer.Write(buf[:n]); wErr != nil {
					resp.Body.Close()
					return wErr
				}
				downloaded += int64(n)
				onProg(downloaded, totalEst)
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				resp.Body.Close()
				return rErr
			}
		}
		resp.Body.Close()
	}
	onProg(downloaded, downloaded)

	if expectedSHA != "" {
		actual := hex.EncodeToString(hasher.Sum(nil))
		if actual != expectedSHA {
			return fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", assetName, expectedSHA, actual)
		}
	}
	return nil
}

func downloadAssetFromGitHub(ctx context.Context, tag, assetName, destPath string, stdout io.Writer) error {
	ghRepo := firstNonEmpty(os.Getenv("RUNBOX_GITHUB_REPO"), defaultGitHubRepo)
	dlURL := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", ghRepo, tag, assetName)
	c := &http.Client{Timeout: 10 * time.Minute}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github release HTTP %d", resp.StatusCode)
	}
	out, err := os.Create(destPath)
	if err != nil {
		return err
	}
	defer out.Close()

	forceTTY := os.Getenv("RUNBOX_INSTALL_TTY") != ""
	onProg, finish := newByteProgressPrinter(stdout, assetName, forceTTY)
	defer finish()

	total := resp.ContentLength
	var downloaded int64
	buf := make([]byte, 64<<10)
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := out.Write(buf[:n]); wErr != nil {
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
	return nil
}

func downloadReleaseAsset(ctx context.Context, mirrorMode, tag, assetName, destPath string, stdout io.Writer) error {
	if mirrorMode == "cn" {
		if err := downloadAssetFromGiteeChunks(ctx, tag, assetName, destPath, stdout); err == nil {
			return nil
		}
		return downloadAssetFromGitHub(ctx, tag, assetName, destPath, stdout)
	}
	if err := downloadAssetFromGitHub(ctx, tag, assetName, destPath, stdout); err == nil {
		return nil
	}
	return downloadAssetFromGiteeChunks(ctx, tag, assetName, destPath, stdout)
}

func cmdUpgrade(args []string, stdin io.Reader, stdout io.Writer) error {
	plat := platform.Current()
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
	existing := readEnvFile(*envFile)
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
		resolvedMirror, latestTag, err := detectMirrorAndLatestVersion(ctx, mirrorMode, lang)
		if err != nil {
			return err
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

	cmp := compareSemver(version, targetTag)
	role := firstNonEmpty(existing["RUNBOX_ROLE"], "standalone")
	addr := firstNonEmpty(existing["RUNBOX_ADDR"], ":8099")

	if *checkOnly {
		stateText := ui.ok.Render(tr("已是最新版本", "Up to date"))
		if cmp < 0 {
			stateText = ui.warn.Render(tr("发现新版本 "+targetTag, "Update available: "+targetTag))
		}
		fmt.Fprintln(stdout, ui.renderCard(
			tr("Runbox 版本检查", "Runbox Version Check"),
			[][2]string{
				{tr("当前版本", "Installed"), "v" + strings.TrimPrefix(version, "v")},
				{tr("最新版本", "Latest"), targetTag},
				{tr("状态", "Status"), stateText},
				{tr("系统平台", "Platform"), fmt.Sprintf("%s/%s (%s)", plat.OSName(), runtime.GOARCH, plat.ServiceBackend())},
			},
		))
		return nil
	}

	if cmp >= 0 && !*force {
		fmt.Fprintln(stdout, ui.renderCard(
			tr("Runbox 已是最新版本", "Runbox is Already Up to Date"),
			[][2]string{
				{tr("当前版本", "Version"), ui.ok.Render("v" + strings.TrimPrefix(version, "v"))},
				{tr("部署模式", "Role"), role},
				{tr("监听地址", "Listen"), addr},
				{tr("配置文件", "Config"), *envFile},
			},
			ui.muted.Render(tr(
				"提示: 运行 'runbox setup' 修改配置，或加 '--force' 重新安装当前版本。",
				"Tip: run 'runbox setup' to reconfigure, or pass '--force' to reinstall.",
			)),
		))
		if *reconfigure {
			return cmdSetup([]string{"--env-file", *envFile}, stdin, stdout)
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
			_ = updateEnvFile(*envFile, map[string]string{"RUNBOX_POOL_IMAGE": newImg})
		}
	}

	if err := plat.InstallPackage(pkgPath, format, *envFile, stdout); err != nil {
		return fmt.Errorf("install %s: %w", assetName, err)
	}

	if !*noRestart {
		if err := serviceControl("restart", *envFile, stdout, true); err != nil {
			fmt.Fprintf(stdout, "%s %v\n", ui.warn.Render("!"), err)
		}
	}

	fmt.Fprintf(stdout, "%s %s\n", ui.ok.Render("✓"), tr("已成功升级至 "+targetTag+"（原有配置与工作区已完整保留）", "Upgraded to "+targetTag+" (configuration and workspaces preserved)"))
	if *reconfigure {
		return cmdSetup([]string{"--env-file", *envFile}, stdin, stdout)
	}
	return nil
}
