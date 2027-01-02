package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"
)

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
