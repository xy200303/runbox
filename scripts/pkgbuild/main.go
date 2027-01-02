// Command pkgbuild cross-compiles Runbox and packages Linux, macOS and Windows installers.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func main() {
	version := flag.String("version", "0.6.0", "release version (e.g. 0.6.0)")
	outDir := flag.String("out", "dist/packages", "output directory for release packages")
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

	sumsPath := filepath.Join(*outDir, "SHA256SUMS")
	if err := WriteChecksums(sumsPath, builtPackages); err != nil {
		fatalf("write SHA256SUMS: %v", err)
	}
	fmt.Printf("Built %s\n", sumsPath)
}

// WriteChecksums writes a standard SHA256SUMS manifest for all built release packages.
func WriteChecksums(sumsPath string, packagePaths []string) error {
	sorted := append([]string(nil), packagePaths...)
	sort.Strings(sorted)
	var sumLines []string
	for _, pkgPath := range sorted {
		data, err := os.ReadFile(pkgPath)
		if err != nil {
			return err
		}
		digest := sha256.Sum256(data)
		sumLines = append(sumLines, fmt.Sprintf("%s  %s", hex.EncodeToString(digest[:]), filepath.Base(pkgPath)))
	}
	return os.WriteFile(sumsPath, []byte(strings.Join(sumLines, "\n")+"\n"), 0o644)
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
