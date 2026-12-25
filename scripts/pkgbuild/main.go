// Command pkgbuild cross-compiles Linux host binaries (runbox and runboxd) and
// packages self-contained .deb and .rpm installers without external dpkg/rpm tools.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type PackageAssets struct {
	Version       string
	GoArch        string // "amd64" or "arm64"
	RunboxBin     []byte
	RunboxdBin    []byte
	SystemdUnit   []byte
	EnvConfig     []byte
	PostInst      []byte
	PreRm         []byte
	BuildUnixTime int64
}

type pkgEntry struct {
	Path     string // absolute Unix path starting with "/"
	Mode     uint32 // full st_mode including S_IFDIR / S_IFREG
	IsDir    bool
	IsConfig bool
	Data     []byte
}

func main() {
	version := flag.String("version", "0.6.0", "release version (e.g. 0.6.0)")
	outDir := flag.String("out", "dist/packages", "output directory for release packages")
	mirrorOut := flag.String("mirror-out", "", "optional directory to write 7 MiB chunked Gitee raw mirror tree")
	pushOrphan := flag.String("push-orphan", "", "optional git remote URL to force-push mirror-out as orphan branch 'packages'")
	archs := flag.String("archs", "amd64,arm64", "comma-separated Go architectures")
	platforms := flag.String("platforms", "linux,darwin,windows", "comma-separated target OS platforms")
	repoRoot := flag.String("root", ".", "repository root directory")
	flag.Parse()

	ver := strings.TrimPrefix(strings.TrimSpace(*version), "v")
	if ver == "" {
		ver = "0.6.0"
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatalf("create output dir: %v", err)
	}

	linuxDir := filepath.Join(*repoRoot, "deploy", "linux")
	unit, err := readLF(filepath.Join(linuxDir, "runboxd.service"))
	if err != nil {
		fatalf("read runboxd.service: %v", err)
	}
	envCfg, err := readLF(filepath.Join(linuxDir, "runboxd.env"))
	if err != nil {
		fatalf("read runboxd.env: %v", err)
	}
	postinst, err := readLF(filepath.Join(linuxDir, "postinst.sh"))
	if err != nil {
		fatalf("read postinst.sh: %v", err)
	}
	prerm, err := readLF(filepath.Join(linuxDir, "prerm.sh"))
	if err != nil {
		fatalf("read prerm.sh: %v", err)
	}
	installShPath := filepath.Join(*repoRoot, "deploy", "install.sh")
	installPs1Path := filepath.Join(*repoRoot, "deploy", "install.ps1")
	installShRaw, _ := readLF(installShPath)
	installPs1Raw, _ := os.ReadFile(installPs1Path)
	darwinPlistRaw, _ := readLF(filepath.Join(*repoRoot, "deploy", "darwin", "dev.xyun.runboxd.plist"))

	wantOS := map[string]bool{}
	for _, p := range strings.Split(*platforms, ",") {
		if trimmed := strings.ToLower(strings.TrimSpace(p)); trimmed != "" {
			wantOS[trimmed] = true
		}
	}

	now := time.Now().UTC().Unix()
	var builtPackages []string
	for _, rawArch := range strings.Split(*archs, ",") {
		arch := strings.TrimSpace(rawArch)
		if arch == "" {
			continue
		}

		if wantOS["linux"] {
			cliBin, err := buildTargetBinary(*repoRoot, "./cmd/runbox", "linux", arch, ver)
			if err != nil {
				fatalf("build linux runbox (%s): %v", arch, err)
			}
			daemonBin, err := buildTargetBinary(*repoRoot, "./cmd/runboxd", "linux", arch, ver)
			if err != nil {
				fatalf("build linux runboxd (%s): %v", arch, err)
			}
			assets := PackageAssets{
				Version:       ver,
				GoArch:        arch,
				RunboxBin:     cliBin,
				RunboxdBin:    daemonBin,
				SystemdUnit:   unit,
				EnvConfig:     envCfg,
				PostInst:      postinst,
				PreRm:         prerm,
				BuildUnixTime: now,
			}
			debName := fmt.Sprintf("runbox_%s_%s.deb", ver, debArch(arch))
			debPath := filepath.Join(*outDir, debName)
			if err := WriteDeb(debPath, assets); err != nil {
				fatalf("write %s: %v", debName, err)
			}
			builtPackages = append(builtPackages, debPath)
			fmt.Printf("Built %s\n", debPath)

			rpmName := fmt.Sprintf("runbox-%s-1.%s.rpm", ver, rpmArch(arch))
			rpmPath := filepath.Join(*outDir, rpmName)
			if err := WriteRPM(rpmPath, assets); err != nil {
				fatalf("write %s: %v", rpmName, err)
			}
			builtPackages = append(builtPackages, rpmPath)
			fmt.Printf("Built %s\n", rpmPath)
		}

		if wantOS["darwin"] {
			cliBin, err := buildTargetBinary(*repoRoot, "./cmd/runbox", "darwin", arch, ver)
			if err != nil {
				fatalf("build darwin runbox (%s): %v", arch, err)
			}
			daemonBin, err := buildTargetBinary(*repoRoot, "./cmd/runboxd", "darwin", arch, ver)
			if err != nil {
				fatalf("build darwin runboxd (%s): %v", arch, err)
			}
			tgzName := fmt.Sprintf("runbox_%s_darwin_%s.tar.gz", ver, arch)
			tgzPath := filepath.Join(*outDir, tgzName)
			if err := WriteDarwinTarGz(tgzPath, cliBin, daemonBin, envCfg, darwinPlistRaw, installShRaw, now); err != nil {
				fatalf("write %s: %v", tgzName, err)
			}
			builtPackages = append(builtPackages, tgzPath)
			fmt.Printf("Built %s\n", tgzPath)
		}

		if wantOS["windows"] {
			cliBin, err := buildTargetBinary(*repoRoot, "./cmd/runbox", "windows", arch, ver)
			if err != nil {
				fatalf("build windows runbox.exe (%s): %v", arch, err)
			}
			daemonBin, err := buildTargetBinary(*repoRoot, "./cmd/runboxd", "windows", arch, ver)
			if err != nil {
				fatalf("build windows runboxd.exe (%s): %v", arch, err)
			}
			zipName := fmt.Sprintf("runbox_%s_windows_%s.zip", ver, arch)
			zipPath := filepath.Join(*outDir, zipName)
			if err := WriteWindowsZip(zipPath, cliBin, daemonBin, envCfg, installPs1Raw, now); err != nil {
				fatalf("write %s: %v", zipName, err)
			}
			builtPackages = append(builtPackages, zipPath)
			fmt.Printf("Built %s\n", zipPath)
		}
	}

	if strings.TrimSpace(*mirrorOut) != "" {
		if err := WriteMirrorTree(*mirrorOut, ver, installShPath, builtPackages, 7<<20); err != nil {
			fatalf("write mirror tree: %v", err)
		}
		if len(installPs1Raw) > 0 {
			_ = os.WriteFile(filepath.Join(*mirrorOut, "install.ps1"), installPs1Raw, 0o644)
		}
		fmt.Printf("Built chunked mirror tree in %s\n", *mirrorOut)
		if strings.TrimSpace(*pushOrphan) != "" {
			if err := PushOrphanPackagesBranch(*mirrorOut, ver, strings.TrimSpace(*pushOrphan)); err != nil {
				fatalf("push orphan packages branch: %v", err)
			}
			fmt.Printf("Published orphan branch 'packages' to %s\n", *pushOrphan)
		}
	}
}

// WriteDarwinTarGz packages macOS Intel/Apple Silicon host binaries and launchd config.
func WriteDarwinTarGz(outPath string, runboxBin, runboxdBin, envCfg, plistCfg, installSh []byte, mtimeUnix int64) error {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(gz)
	mt := time.Unix(mtimeUnix, 0).UTC()
	addFile := func(name string, mode int64, data []byte) error {
		if len(data) == 0 {
			return nil
		}
		hdr := &tar.Header{
			Name:     name,
			Mode:     mode,
			Size:     int64(len(data)),
			ModTime:  mt,
			Typeflag: tar.TypeReg,
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	if err := addFile("runbox", 0o755, runboxBin); err != nil {
		return err
	}
	if err := addFile("runboxd", 0o755, runboxdBin); err != nil {
		return err
	}
	if err := addFile("runboxd.env.example", 0o600, envCfg); err != nil {
		return err
	}
	if err := addFile("dev.xyun.runboxd.plist", 0o644, plistCfg); err != nil {
		return err
	}
	if err := addFile("install.sh", 0o755, installSh); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	return os.WriteFile(outPath, buf.Bytes(), 0o644)
}

// WriteWindowsZip packages Windows x64/ARM64 host executables and PowerShell installer.
func WriteWindowsZip(outPath string, runboxExe, runboxdExe, envCfg, installPs1 []byte, mtimeUnix int64) error {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	mt := time.Unix(mtimeUnix, 0).UTC()
	addFile := func(name string, data []byte) error {
		if len(data) == 0 {
			return nil
		}
		hdr := &zip.FileHeader{
			Name:   name,
			Method: zip.Deflate,
		}
		hdr.Modified = mt
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	if err := addFile("runbox.exe", runboxExe); err != nil {
		return err
	}
	if err := addFile("runboxd.exe", runboxdExe); err != nil {
		return err
	}
	if err := addFile("runboxd.env.example", envCfg); err != nil {
		return err
	}
	if err := addFile("install.ps1", installPs1); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return os.WriteFile(outPath, buf.Bytes(), 0o644)
}

// WriteMirrorTree splits built .deb/.rpm packages into <= chunkBytes pieces
// (7 MiB by default, staying below Gitee's 10 MB anonymous raw CDN ceiling)
// alongside SHA256SUMS, per-package .parts lists, latest.txt and install.sh.
func WriteMirrorTree(mirrorRoot, ver, installScriptPath string, packagePaths []string, chunkBytes int) error {
	if chunkBytes <= 0 {
		chunkBytes = 7 << 20
	}
	tag := "v" + strings.TrimPrefix(ver, "v")
	verDir := filepath.Join(mirrorRoot, tag)
	if err := os.RemoveAll(mirrorRoot); err != nil {
		return err
	}
	if err := os.MkdirAll(verDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(mirrorRoot, "latest.txt"), []byte(tag+"\n"), 0o644); err != nil {
		return err
	}
	if installRaw, err := readLF(installScriptPath); err == nil {
		if err := os.WriteFile(filepath.Join(mirrorRoot, "install.sh"), installRaw, 0o755); err != nil {
			return err
		}
	}

	sorted := append([]string(nil), packagePaths...)
	sort.Strings(sorted)
	var sumLines []string
	for _, pkgPath := range sorted {
		data, err := os.ReadFile(pkgPath)
		if err != nil {
			return err
		}
		base := filepath.Base(pkgPath)
		digest := sha256.Sum256(data)
		sumLines = append(sumLines, fmt.Sprintf("%s  %s", hex.EncodeToString(digest[:]), base))

		var partNames []string
		for idx, offset := 0, 0; offset < len(data); idx, offset = idx+1, offset+chunkBytes {
			end := offset + chunkBytes
			if end > len(data) {
				end = len(data)
			}
			partName := fmt.Sprintf("%s.part%02d", base, idx)
			if err := os.WriteFile(filepath.Join(verDir, partName), data[offset:end], 0o644); err != nil {
				return err
			}
			partNames = append(partNames, partName)
		}
		partsList := strings.Join(partNames, "\n") + "\n"
		if err := os.WriteFile(filepath.Join(verDir, base+".parts"), []byte(partsList), 0o644); err != nil {
			return err
		}
	}
	sumsContent := strings.Join(sumLines, "\n") + "\n"
	return os.WriteFile(filepath.Join(verDir, "SHA256SUMS"), []byte(sumsContent), 0o644)
}

// PushOrphanPackagesBranch publishes mirrorRoot as a single-commit orphan branch
// named "packages" so release binaries never bloat main branch git history.
func PushOrphanPackagesBranch(mirrorRoot, ver, remoteURL string) error {
	gitDir := filepath.Join(mirrorRoot, ".git")
	defer os.RemoveAll(gitDir)

	runGit := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Dir = mirrorRoot
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("git %s: %w (%s)", args[0], err, strings.TrimSpace(out.String()))
		}
		return nil
	}
	steps := [][]string{
		{"init"},
		{"checkout", "-b", "packages"},
		{"config", "user.name", "runbox-release"},
		{"config", "user.email", "release@runbox.xyun.dev"},
		{"add", "-A"},
		{"commit", "-m", "chore(packages): publish v" + strings.TrimPrefix(ver, "v") + " installer packages"},
		{"push", "--force", remoteURL, "packages:packages"},
	}
	for _, s := range steps {
		if err := runGit(s...); err != nil {
			return err
		}
	}
	return nil
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "pkgbuild: "+format+"\n", args...)
	os.Exit(1)
}

func readLF(p string) ([]byte, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), nil
}

func buildTargetBinary(repoRoot, pkg, goos, goarch, ver string) ([]byte, error) {
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	tmp, err := os.CreateTemp("", "runbox-bin-*"+ext)
	if err != nil {
		return nil, err
	}
	outPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(outPath)

	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", fmt.Sprintf("-s -w -X main.version=%s", ver), "-o", outPath, pkg)
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return os.ReadFile(outPath)
}

func debArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "amd64"
	case "arm64":
		return "arm64"
	default:
		return goarch
	}
}

func rpmArch(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	default:
		return goarch
	}
}

func rpmArchNum(goarch string) uint16 {
	if goarch == "arm64" {
		return 19
	}
	return 1
}

func layoutEntries(a PackageAssets) []pkgEntry {
	const (
		sIFDIR = 0o040000
		sIFREG = 0o100000
	)
	entries := []pkgEntry{
		{Path: "/etc/runbox", Mode: sIFDIR | 0o750, IsDir: true},
		{Path: "/etc/runbox/runboxd.env", Mode: sIFREG | 0o600, IsConfig: true, Data: a.EnvConfig},
		{Path: "/lib/systemd/system/runboxd.service", Mode: sIFREG | 0o644, Data: a.SystemdUnit},
		{Path: "/usr/bin/runbox", Mode: sIFREG | 0o755, Data: a.RunboxBin},
		{Path: "/usr/bin/runboxd", Mode: sIFREG | 0o755, Data: a.RunboxdBin},
		{Path: "/var/lib/runbox", Mode: sIFDIR | 0o755, IsDir: true},
		{Path: "/var/lib/runbox/state", Mode: sIFDIR | 0o700, IsDir: true},
		{Path: "/var/lib/runbox/workspaces", Mode: sIFDIR | 0o711, IsDir: true},
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return entries
}

// WriteDeb writes a Debian binary package (format 2.0) to outPath.
func WriteDeb(outPath string, a PackageAssets) error {
	if a.BuildUnixTime == 0 {
		a.BuildUnixTime = time.Now().UTC().Unix()
	}
	mtime := time.Unix(a.BuildUnixTime, 0).UTC()
	entries := layoutEntries(a)

	var totalBytes int64
	var md5Buf bytes.Buffer
	for _, e := range entries {
		if !e.IsDir {
			totalBytes += int64(len(e.Data))
			sum := md5.Sum(e.Data)
			fmt.Fprintf(&md5Buf, "%s  %s\n", hex.EncodeToString(sum[:]), strings.TrimPrefix(e.Path, "/"))
		}
	}
	installedKB := (totalBytes + 1023) / 1024
	if installedKB < 1 {
		installedKB = 1
	}

	controlText := fmt.Sprintf(strings.Join([]string{
		"Package: runbox",
		"Version: %s",
		"Section: admin",
		"Priority: optional",
		"Architecture: %s",
		"Recommends: docker.io | docker-ce",
		"Installed-Size: %d",
		"Maintainer: Runbox Contributors <noreply@runbox.xyun.dev>",
		"Homepage: https://runbox.xyun.dev",
		"Description: Runbox host container pool daemon and operations CLI",
		" Manages 3-tier Linux sandbox containers (shared, dedicated, ephemeral),",
		" bare-disk fast file channels, and zero-dependency clusters for AI agents.",
		"",
	}, "\n"), a.Version, debArch(a.GoArch), installedKB)

	controlTarGz, err := buildTarGz(mtime, []tarItem{
		{Name: "./control", Mode: 0o644, Data: []byte(controlText)},
		{Name: "./conffiles", Mode: 0o644, Data: []byte("/etc/runbox/runboxd.env\n")},
		{Name: "./md5sums", Mode: 0o644, Data: md5Buf.Bytes()},
		{Name: "./postinst", Mode: 0o755, Data: a.PostInst},
		{Name: "./prerm", Mode: 0o755, Data: a.PreRm},
	})
	if err != nil {
		return err
	}

	var dataItems []tarItem
	for _, e := range entries {
		name := "." + e.Path
		if e.IsDir {
			name += "/"
		}
		dataItems = append(dataItems, tarItem{
			Name:  name,
			Mode:  int64(e.Mode & 0o7777),
			IsDir: e.IsDir,
			Data:  e.Data,
		})
	}
	dataTarGz, err := buildTarGz(mtime, dataItems)
	if err != nil {
		return err
	}

	var ar bytes.Buffer
	ar.WriteString("!<arch>\n")
	writeArMember(&ar, "debian-binary", a.BuildUnixTime, []byte("2.0\n"))
	writeArMember(&ar, "control.tar.gz", a.BuildUnixTime, controlTarGz)
	writeArMember(&ar, "data.tar.gz", a.BuildUnixTime, dataTarGz)
	return os.WriteFile(outPath, ar.Bytes(), 0o644)
}

type tarItem struct {
	Name  string
	Mode  int64
	IsDir bool
	Data  []byte
}

func buildTarGz(mtime time.Time, items []tarItem) ([]byte, error) {
	var raw bytes.Buffer
	gz, err := gzip.NewWriterLevel(&raw, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	for _, it := range items {
		typeFlag := byte(tar.TypeReg)
		size := int64(len(it.Data))
		if it.IsDir {
			typeFlag = tar.TypeDir
			size = 0
		}
		hdr := &tar.Header{
			Name:     it.Name,
			Mode:     it.Mode,
			Uid:      0,
			Gid:      0,
			Uname:    "root",
			Gname:    "root",
			Size:     size,
			ModTime:  mtime,
			Typeflag: typeFlag,
			Format:   tar.FormatGNU,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if !it.IsDir && len(it.Data) > 0 {
			if _, err := tw.Write(it.Data); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return raw.Bytes(), nil
}

func writeArMember(buf *bytes.Buffer, name string, mtime int64, data []byte) {
	header := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", name, mtime, 0, 0, 0o100644, len(data))
	buf.WriteString(header)
	buf.Write(data)
	if len(data)%2 == 1 {
		buf.WriteByte('\n')
	}
}

// WriteRPM writes an RPM v3 binary package with SVR4 newc cpio.gz payload to outPath.
func WriteRPM(outPath string, a PackageAssets) error {
	if a.BuildUnixTime == 0 {
		a.BuildUnixTime = time.Now().UTC().Unix()
	}
	entries := layoutEntries(a)
	uncompressedCpio := buildNewcCPIO(entries, uint32(a.BuildUnixTime))

	var gzBuf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&gzBuf, gzip.BestCompression)
	if err != nil {
		return err
	}
	if _, err := gz.Write(uncompressedCpio); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	compressedPayload := gzBuf.Bytes()

	mainHdr := buildRPMMainHeader(a, entries)
	sigHdr := buildRPMSignatureHeader(mainHdr, compressedPayload, uint32(len(uncompressedCpio)))

	var rpm bytes.Buffer
	// 1. 96-byte RPM Lead
	lead := make([]byte, 96)
	lead[0], lead[1], lead[2], lead[3] = 0xed, 0xab, 0xee, 0xdb
	lead[4], lead[5] = 3, 0
	binary.BigEndian.PutUint16(lead[6:8], 0) // binary package
	binary.BigEndian.PutUint16(lead[8:10], rpmArchNum(a.GoArch))
	pkgTitle := fmt.Sprintf("runbox-%s-1", a.Version)
	if len(pkgTitle) > 65 {
		pkgTitle = pkgTitle[:65]
	}
	copy(lead[10:76], pkgTitle)
	binary.BigEndian.PutUint16(lead[76:78], 1) // Linux
	binary.BigEndian.PutUint16(lead[78:80], 5) // Header-style signature
	rpm.Write(lead)

	// 2. Signature header padded to 8-byte boundary
	rpm.Write(sigHdr)
	if pad := (8 - (len(sigHdr) % 8)) % 8; pad > 0 {
		rpm.Write(make([]byte, pad))
	}

	// 3. Main header + gzipped CPIO payload
	rpm.Write(mainHdr)
	rpm.Write(compressedPayload)
	return os.WriteFile(outPath, rpm.Bytes(), 0o644)
}

func buildNewcCPIO(entries []pkgEntry, mtime uint32) []byte {
	var buf bytes.Buffer
	writeEntry := func(ino uint32, mode uint32, name string, body []byte) {
		nlink := uint32(1)
		if mode&0o170000 == 0o040000 {
			nlink = 2
		}
		nameBytes := append([]byte(name), 0)
		hdr := fmt.Sprintf("070701%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x%08x",
			ino, mode, 0, 0, nlink, mtime, uint32(len(body)), 0, 1, 0, 0, uint32(len(nameBytes)), 0)
		buf.WriteString(hdr)
		buf.Write(nameBytes)
		if pad := (4 - (buf.Len() % 4)) % 4; pad > 0 {
			buf.Write(make([]byte, pad))
		}
		if len(body) > 0 {
			buf.Write(body)
			if pad := (4 - (buf.Len() % 4)) % 4; pad > 0 {
				buf.Write(make([]byte, pad))
			}
		}
	}
	for i, e := range entries {
		var body []byte
		if !e.IsDir {
			body = e.Data
		}
		writeEntry(uint32(i+1), e.Mode, "."+e.Path, body)
	}
	writeEntry(0, 0, "TRAILER!!!", nil)
	return buf.Bytes()
}

const (
	rpmTypeInt16       = 3
	rpmTypeInt32       = 4
	rpmTypeString      = 6
	rpmTypeBin         = 7
	rpmTypeStringArray = 8
	rpmTypeI18NString  = 9
)

type rpmTag struct {
	Tag    uint32
	Type   uint32
	Count  uint32
	Align  int
	Encode func(store *bytes.Buffer)
}

func serializeRPMHeader(regionTag uint32, tags []rpmTag) []byte {
	sort.Slice(tags, func(i, j int) bool { return tags[i].Tag < tags[j].Tag })
	type idxRec struct {
		Tag, Type, Offset, Count uint32
	}
	var store bytes.Buffer
	recs := make([]idxRec, 0, len(tags)+1)
	for _, t := range tags {
		if t.Align > 1 {
			if pad := (t.Align - (store.Len() % t.Align)) % t.Align; pad > 0 {
				store.Write(make([]byte, pad))
			}
		}
		off := uint32(store.Len())
		t.Encode(&store)
		recs = append(recs, idxRec{Tag: t.Tag, Type: t.Type, Offset: off, Count: t.Count})
	}

	totalEntries := len(recs) + 1
	regionOffset := uint32(store.Len())
	var trailer [16]byte
	binary.BigEndian.PutUint32(trailer[0:4], regionTag)
	binary.BigEndian.PutUint32(trailer[4:8], rpmTypeBin)
	negLen := int32(-totalEntries * 16)
	binary.BigEndian.PutUint32(trailer[8:12], uint32(negLen))
	binary.BigEndian.PutUint32(trailer[12:16], 16)
	store.Write(trailer[:])

	allRecs := make([]idxRec, 0, totalEntries)
	allRecs = append(allRecs, idxRec{Tag: regionTag, Type: rpmTypeBin, Offset: regionOffset, Count: 16})
	allRecs = append(allRecs, recs...)

	var out bytes.Buffer
	out.Write([]byte{0x8e, 0xad, 0xe8, 0x01, 0x00, 0x00, 0x00, 0x00})
	_ = binary.Write(&out, binary.BigEndian, uint32(len(allRecs)))
	_ = binary.Write(&out, binary.BigEndian, uint32(store.Len()))
	for _, r := range allRecs {
		_ = binary.Write(&out, binary.BigEndian, r.Tag)
		_ = binary.Write(&out, binary.BigEndian, r.Type)
		_ = binary.Write(&out, binary.BigEndian, r.Offset)
		_ = binary.Write(&out, binary.BigEndian, r.Count)
	}
	out.Write(store.Bytes())
	return out.Bytes()
}

func tagString(tag uint32, val string) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeString, Count: 1, Align: 1,
		Encode: func(b *bytes.Buffer) { b.WriteString(val); b.WriteByte(0) },
	}
}

func tagI18N(tag uint32, val string) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeI18NString, Count: 1, Align: 1,
		Encode: func(b *bytes.Buffer) { b.WriteString(val); b.WriteByte(0) },
	}
}

func tagStringArray(tag uint32, vals []string) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeStringArray, Count: uint32(len(vals)), Align: 1,
		Encode: func(b *bytes.Buffer) {
			for _, v := range vals {
				b.WriteString(v)
				b.WriteByte(0)
			}
		},
	}
}

func tagInt32(tag uint32, vals ...uint32) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeInt32, Count: uint32(len(vals)), Align: 4,
		Encode: func(b *bytes.Buffer) {
			for _, v := range vals {
				_ = binary.Write(b, binary.BigEndian, v)
			}
		},
	}
}

func tagInt16(tag uint32, vals ...uint16) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeInt16, Count: uint32(len(vals)), Align: 2,
		Encode: func(b *bytes.Buffer) {
			for _, v := range vals {
				_ = binary.Write(b, binary.BigEndian, v)
			}
		},
	}
}

func tagBin(tag uint32, raw []byte) rpmTag {
	return rpmTag{
		Tag: tag, Type: rpmTypeBin, Count: uint32(len(raw)), Align: 1,
		Encode: func(b *bytes.Buffer) { b.Write(raw) },
	}
}

func buildRPMSignatureHeader(mainHdr, compressedPayload []byte, uncompressedSize uint32) []byte {
	s1 := sha1.Sum(mainHdr)
	s256 := sha256.Sum256(mainHdr)
	md5Hasher := md5.New()
	md5Hasher.Write(mainHdr)
	md5Hasher.Write(compressedPayload)
	md5Sum := md5Hasher.Sum(nil)
	totalSize := uint32(len(mainHdr) + len(compressedPayload))

	return serializeRPMHeader(62, []rpmTag{
		tagString(269, hex.EncodeToString(s1[:])),
		tagString(273, hex.EncodeToString(s256[:])),
		tagInt32(1000, totalSize),
		tagBin(1004, md5Sum),
		tagInt32(1007, uncompressedSize),
	})
}

func buildRPMMainHeader(a PackageAssets, entries []pkgEntry) []byte {
	var (
		totalSize   uint32
		fileSizes   []uint32
		fileModes   []uint16
		fileRdevs   []uint16
		fileMtimes  []uint32
		fileDigests []string
		fileLinks   []string
		fileFlags   []uint32
		fileUsers   []string
		fileGroups  []string
		fileDevices []uint32
		fileInodes  []uint32
		fileLangs   []string
		dirNames    []string
		dirIndexMap = make(map[string]uint32)
		dirIndexes  []uint32
		baseNames   []string
	)

	for i, e := range entries {
		dir := path.Dir(e.Path)
		if !strings.HasSuffix(dir, "/") {
			dir += "/"
		}
		base := path.Base(e.Path)
		idx, ok := dirIndexMap[dir]
		if !ok {
			idx = uint32(len(dirNames))
			dirIndexMap[dir] = idx
			dirNames = append(dirNames, dir)
		}
		dirIndexes = append(dirIndexes, idx)
		baseNames = append(baseNames, base)

		var sz uint32
		var digest string
		if !e.IsDir {
			sz = uint32(len(e.Data))
			totalSize += sz
			sum := sha256.Sum256(e.Data)
			digest = hex.EncodeToString(sum[:])
		}
		var flags uint32
		if e.IsConfig {
			flags = 1 | 16 // RPMFILE_CONFIG | RPMFILE_NOREPLACE
		}
		fileSizes = append(fileSizes, sz)
		fileModes = append(fileModes, uint16(e.Mode))
		fileRdevs = append(fileRdevs, 0)
		fileMtimes = append(fileMtimes, uint32(a.BuildUnixTime))
		fileDigests = append(fileDigests, digest)
		fileLinks = append(fileLinks, "")
		fileFlags = append(fileFlags, flags)
		fileUsers = append(fileUsers, "root")
		fileGroups = append(fileGroups, "root")
		fileDevices = append(fileDevices, 1)
		fileInodes = append(fileInodes, uint32(i+1))
		fileLangs = append(fileLangs, "")
	}

	const rpmsenseRpmlib = 0x02000000 | 0x08 | 0x04 // RPMSENSE_RPMLIB | EQUAL | LESS
	return serializeRPMHeader(63, []rpmTag{
		tagStringArray(100, []string{"C"}),
		tagString(1000, "runbox"),
		tagString(1001, a.Version),
		tagString(1002, "1"),
		tagI18N(1004, "Runbox host container pool daemon and operations CLI"),
		tagI18N(1005, "Host daemon (runboxd) and CLI (runbox) managing 3-tier Linux sandbox containers and fast file channels."),
		tagInt32(1006, uint32(a.BuildUnixTime)),
		tagString(1007, "runbox-builder"),
		tagInt32(1009, totalSize),
		tagString(1014, "MIT"),
		tagI18N(1016, "System Environment/Daemons"),
		tagString(1021, "linux"),
		tagString(1022, rpmArch(a.GoArch)),
		tagString(1023, string(a.PostInst)),
		tagString(1025, string(a.PreRm)),
		tagInt32(1028, fileSizes...),
		tagInt16(1030, fileModes...),
		tagInt16(1033, fileRdevs...),
		tagInt32(1034, fileMtimes...),
		tagStringArray(1035, fileDigests),
		tagStringArray(1036, fileLinks),
		tagInt32(1037, fileFlags...),
		tagStringArray(1039, fileUsers),
		tagStringArray(1040, fileGroups),
		tagStringArray(1047, []string{"runbox"}),
		tagInt32(1048, rpmsenseRpmlib, rpmsenseRpmlib, rpmsenseRpmlib),
		tagStringArray(1049, []string{
			"rpmlib(CompressedFileNames)",
			"rpmlib(FileDigests)",
			"rpmlib(PayloadFilesHavePrefix)",
		}),
		tagStringArray(1050, []string{"3.0.4-1", "4.6.0-1", "4.0-1"}),
		tagString(1085, "/bin/sh"),
		tagString(1087, "/bin/sh"),
		tagInt32(1095, fileDevices...),
		tagInt32(1096, fileInodes...),
		tagStringArray(1097, fileLangs),
		tagInt32(1112, 0x08),
		tagStringArray(1113, []string{a.Version + "-1"}),
		tagInt32(1116, dirIndexes...),
		tagStringArray(1117, baseNames),
		tagStringArray(1118, dirNames),
		tagString(1124, "cpio"),
		tagString(1125, "gzip"),
		tagString(1126, "9"),
		tagInt32(5011, 8), // SHA256
	})
}
