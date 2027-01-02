package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"time"
)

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
