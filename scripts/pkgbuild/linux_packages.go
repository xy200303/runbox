package main

import (
	"sort"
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
