package space

import (
	"bytes"
	"path"
	"strings"
)

// archiveExt are the names of archives and compressed files: the scan cannot look inside one.
var archiveExt = []string{
	".zip", ".tar", ".gz", ".tgz", ".bz2", ".tbz", ".tbz2", ".xz", ".txz", ".zst", ".tzst", ".7z", ".rar", ".lz", ".lzma",
	".z", ".cab", ".jar",
}

// archiveMagic are how archives and compressed files begin, whatever their name.
var archiveMagic = []struct {
	kind string
	at   int
	head []byte
}{
	{"zip", 0, []byte("PK\x03\x04")},
	{"zip", 0, []byte("PK\x05\x06")},
	{"zip", 0, []byte("PK\x07\x08")},
	{"gzip", 0, []byte{0x1f, 0x8b}},
	{"bzip2", 0, []byte("BZh")},
	{"xz", 0, []byte{0xfd, '7', 'z', 'X', 'Z', 0x00}},
	{"zstd", 0, []byte{0x28, 0xb5, 0x2f, 0xfd}},
	{"7z", 0, []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}},
	{"rar", 0, []byte("Rar!\x1a\x07")},
	{"cab", 0, []byte("MSCF")},
	{"tar", 257, []byte("ustar")},
}

// Archive says whether a file named name whose content begins with head is an archive or a compressed file, and
// which: by its name, or by its first bytes whatever its name. A zip container (docx, xlsx, jar) is one too. The scan
// cannot look inside, so the space takes none: unpack it and publish the files.
func Archive(name string, head []byte) (string, bool) {
	ext := strings.ToLower(path.Ext(name))

	for _, e := range archiveExt {
		if ext == e {
			return strings.TrimPrefix(e, "."), true
		}
	}

	for _, m := range archiveMagic {
		if len(head) >= m.at+len(m.head) && bytes.Equal(head[m.at:m.at+len(m.head)], m.head) {
			return m.kind, true
		}
	}

	return "", false
}
