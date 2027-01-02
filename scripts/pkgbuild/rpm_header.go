package main

import (
	"bytes"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"path"
	"sort"
	"strings"
)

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
