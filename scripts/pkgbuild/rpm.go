package main

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"os"
	"time"
)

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
