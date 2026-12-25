package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func sampleAssets(t *testing.T) PackageAssets {
	t.Helper()
	linuxDir := filepath.Join("..", "..", "deploy", "linux")
	unit, err := readLF(filepath.Join(linuxDir, "runboxd.service"))
	if err != nil {
		t.Fatal(err)
	}
	envCfg, err := readLF(filepath.Join(linuxDir, "runboxd.env"))
	if err != nil {
		t.Fatal(err)
	}
	postinst, err := readLF(filepath.Join(linuxDir, "postinst.sh"))
	if err != nil {
		t.Fatal(err)
	}
	prerm, err := readLF(filepath.Join(linuxDir, "prerm.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return PackageAssets{
		Version:       "0.5.0",
		GoArch:        "amd64",
		RunboxBin:     []byte("\x7fELF-runbox-cli-stub"),
		RunboxdBin:    []byte("\x7fELF-runboxd-daemon-stub"),
		SystemdUnit:   unit,
		EnvConfig:     envCfg,
		PostInst:      postinst,
		PreRm:         prerm,
		BuildUnixTime: 1798178400,
	}
}

func TestWriteDebStructureAndPermissions(t *testing.T) {
	assets := sampleAssets(t)
	debPath := filepath.Join(t.TempDir(), "runbox_0.5.0_amd64.deb")
	if err := WriteDeb(debPath, assets); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(debPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(raw, []byte("!<arch>\n")) {
		t.Fatal("missing ar magic")
	}

	members := parseAr(t, raw[8:])
	if string(members["debian-binary"]) != "2.0\n" {
		t.Fatalf("unexpected debian-binary: %q", members["debian-binary"])
	}

	ctrlFiles, ctrlModes := readTarGz(t, members["control.tar.gz"])
	if !strings.Contains(string(ctrlFiles["./control"]), "Package: runbox\nVersion: 0.5.0\n") {
		t.Fatalf("unexpected control:\n%s", ctrlFiles["./control"])
	}
	if string(ctrlFiles["./conffiles"]) != "/etc/runbox/runboxd.env\n" {
		t.Fatalf("unexpected conffiles: %q", ctrlFiles["./conffiles"])
	}
	if ctrlModes["./postinst"] != 0o755 || bytes.Contains(ctrlFiles["./postinst"], []byte("\r")) {
		t.Fatalf("postinst mode=%o or contains CR", ctrlModes["./postinst"])
	}

	dataFiles, dataModes := readTarGz(t, members["data.tar.gz"])
	if !bytes.Equal(dataFiles["./usr/bin/runbox"], assets.RunboxBin) || dataModes["./usr/bin/runbox"] != 0o755 {
		t.Fatal("runbox binary missing or wrong mode")
	}
	if !bytes.Equal(dataFiles["./usr/bin/runboxd"], assets.RunboxdBin) || dataModes["./usr/bin/runboxd"] != 0o755 {
		t.Fatal("runboxd binary missing or wrong mode")
	}
	if dataModes["./etc/runbox/runboxd.env"] != 0o600 || bytes.Contains(dataFiles["./etc/runbox/runboxd.env"], []byte("\r")) {
		t.Fatalf("runboxd.env mode=%o or contains CR", dataModes["./etc/runbox/runboxd.env"])
	}
	if dataModes["./var/lib/runbox/state/"] != 0o700 || dataModes["./var/lib/runbox/workspaces/"] != 0o711 {
		t.Fatalf("unexpected state/workspaces dir modes: %o / %o", dataModes["./var/lib/runbox/state/"], dataModes["./var/lib/runbox/workspaces/"])
	}
}

func TestWriteRPMStructureAndCPIOPayload(t *testing.T) {
	assets := sampleAssets(t)
	rpmPath := filepath.Join(t.TempDir(), "runbox-0.5.0-1.x86_64.rpm")
	if err := WriteRPM(rpmPath, assets); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(rpmPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) < 96 || !bytes.Equal(raw[:4], []byte{0xed, 0xab, 0xee, 0xdb}) {
		t.Fatal("invalid RPM lead magic")
	}
	pos := 96
	sigLen := rpmHeaderSize(t, raw[pos:])
	pos += sigLen
	if pad := (8 - (sigLen % 8)) % 8; pad > 0 {
		pos += pad
	}
	mainLen := rpmHeaderSize(t, raw[pos:])
	pos += mainLen

	gz, err := gzip.NewReader(bytes.NewReader(raw[pos:]))
	if err != nil {
		t.Fatalf("open rpm payload gzip: %v", err)
	}
	cpioBytes, err := io.ReadAll(gz)
	if err != nil {
		t.Fatalf("read rpm payload: %v", err)
	}
	_ = gz.Close()

	if !bytes.HasPrefix(cpioBytes, []byte("070701")) {
		t.Fatal("expected SVR4 newc cpio magic 070701")
	}
	for _, want := range []string{"./usr/bin/runbox", "./usr/bin/runboxd", "./etc/runbox/runboxd.env", "./lib/systemd/system/runboxd.service", "TRAILER!!!"} {
		if !bytes.Contains(cpioBytes, []byte(want)) {
			t.Fatalf("missing %s in RPM CPIO payload", want)
		}
	}
}

func parseAr(t *testing.T, body []byte) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	for len(body) >= 60 {
		name := strings.TrimRight(string(body[0:16]), " /")
		szStr := strings.TrimSpace(string(body[48:58]))
		sz, err := strconv.Atoi(szStr)
		if err != nil {
			t.Fatalf("ar size %q: %v", szStr, err)
		}
		body = body[60:]
		if len(body) < sz {
			t.Fatalf("truncated ar member %s", name)
		}
		out[name] = body[:sz]
		body = body[sz:]
		if sz%2 == 1 && len(body) > 0 {
			body = body[1:]
		}
	}
	return out
}

func readTarGz(t *testing.T, raw []byte) (map[string][]byte, map[string]int64) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	files := make(map[string][]byte)
	modes := make(map[string]int64)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[hdr.Name] = data
		modes[hdr.Name] = hdr.Mode
	}
	return files, modes
}

func rpmHeaderSize(t *testing.T, buf []byte) int {
	t.Helper()
	if len(buf) < 16 || !bytes.Equal(buf[:4], []byte{0x8e, 0xad, 0xe8, 0x01}) {
		t.Fatal("missing RPM header magic")
	}
	n := int(binary.BigEndian.Uint32(buf[8:12]))
	dl := int(binary.BigEndian.Uint32(buf[12:16]))
	total := 16 + n*16 + dl
	if len(buf) < total {
		t.Fatalf("truncated RPM header: have %d, want %d", len(buf), total)
	}
	return total
}

func TestWriteMirrorTreeChunksAndChecksums(t *testing.T) {
	tmp := t.TempDir()
	pkgPath := filepath.Join(tmp, "runbox_0.5.1_amd64.deb")
	payload := bytes.Repeat([]byte("!<arch>\nrunbox-test-payload-"), 128)
	if err := os.WriteFile(pkgPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	mirrorDir := filepath.Join(tmp, "mirror")
	if err := WriteMirrorTree(mirrorDir, "0.6.0", filepath.Join("..", "..", "deploy", "install.sh"), []string{pkgPath}, 1024); err != nil {
		t.Fatal(err)
	}
	latest, err := os.ReadFile(filepath.Join(mirrorDir, "latest.txt"))
	if err != nil || string(latest) != "v0.6.0\n" {
		t.Fatalf("unexpected latest.txt: %q (err=%v)", latest, err)
	}
	partsRaw, err := os.ReadFile(filepath.Join(mirrorDir, "v0.6.0", "runbox_0.5.1_amd64.deb.parts"))
	if err != nil {
		t.Fatal(err)
	}
	var reassembled []byte
	for _, part := range strings.Split(strings.TrimSpace(string(partsRaw)), "\n") {
		chunk, cErr := os.ReadFile(filepath.Join(mirrorDir, "v0.6.0", part))
		if cErr != nil {
			t.Fatal(cErr)
		}
		if len(chunk) > 1024 {
			t.Fatalf("chunk %s exceeded max size: %d", part, len(chunk))
		}
		reassembled = append(reassembled, chunk...)
	}
	if !bytes.Equal(reassembled, payload) {
		t.Fatal("reassembled chunks did not match original package bytes")
	}
}
