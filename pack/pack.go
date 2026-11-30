package pack

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/emerikaji/burrow/object"
)

// ─── Obtain Hash Then Write To Disk Pack And Idx Files ───────────────────────

func WriteAndHash(path string, filetype string, r io.Reader) (hash [20]byte, err error) {
	packPath := filepath.Join(path, ".git", "objects", "pack")

	if err = os.MkdirAll(packPath, 0755); err != nil {
		return
	}

	tmp, err := os.CreateTemp(packPath, "pack-*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	h := sha1.New()
	fh := io.MultiWriter(tmp, h)

	if _, err = io.Copy(fh, r); err != nil {
		tmp.Close()
		return
	}

	if err = tmp.Close(); err != nil {
		return
	}

	hash = [20]byte(h.Sum(nil))
	hashString := hex.EncodeToString(hash[:])
	pack := filepath.Join(packPath, fmt.Sprintf("pack-%s.%s", hashString, filetype))

	err = os.Rename(tmpPath, pack)

	return
}

// ─── Read Pack File Info ─────────────────────────────────────────────────────

type Info struct {
	hash             [20]byte
	objectHashStarts [256]uint32
	objectCount      uint32
	objectInfo       []objectInfo
}

type objectInfo struct {
	hash     [20]byte
	checksum [4]byte
	offset   uint32
}

type trackingReader struct {
	r *bufio.Reader
	w *bytes.Buffer
}

func (tr trackingReader) Read(p []byte) (int, error) {
	n, err := tr.r.Read(p)
	if n > 0 {
		tr.w.Write(p[:n])
	}
	return n, err
}

func (tr trackingReader) ReadByte() (byte, error) {
	b, err := tr.r.ReadByte()
	if err == nil {
		tr.w.WriteByte(b)
	}
	return b, err
}

func parseObjectHeader(r io.Reader) (objectType object.Type, size int64, header []byte, err error) {
	buf := make([]byte, 1)
	if _, err = r.Read(buf); err != nil {
		return
	}
	b := buf[0]
	header = append(header, b)

	// 1. Extract flags and initial values from the first byte
	hasMore := (b & 0x80) != 0
	objectType = object.TypeTable[(b>>4)&0x07]
	size = int64(b & 0x0F)

	// 2. If the continuation bit is set, read subsequent bytes and accumulate size
	shift := uint(4)
	for hasMore {
		if _, err = r.Read(buf); err != nil {
			return
		}
		nextByte := buf[0]
		header = append(header, nextByte)

		hasMore = (nextByte & 0x80) != 0
		// Accumulate the lower 7 bits of the continuation byte, shifted by the current offset
		size |= int64(nextByte&0x7F) << shift
		shift += 7
	}

	return
}

func ReadPack(path string, hash [20]byte) (packInfo Info, err error) {
	hashString := hex.EncodeToString(hash[:])

	packPath := filepath.Join(path, ".git", "objects", "pack")
	pack := filepath.Join(packPath, fmt.Sprintf("pack-%s.pack", hashString))

	f, err := os.Open(pack)
	if err != nil {
		return
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 65536)
	readTotal := 0

	signature := make([]byte, 4)
	if _, err = br.Read(signature); err != nil {
		return
	}
	if string(signature) != "PACK" {
		err = errors.New("invalid signature")
		return
	}
	readTotal += 4

	var version uint32
	if err = binary.Read(br, binary.BigEndian, &version); err != nil {
		return
	}
	if version != 2 {
		err = errors.New("invalid version")
		return
	}
	readTotal += 4

	var count uint32
	if err = binary.Read(br, binary.BigEndian, &count); err != nil {
		return
	}
	readTotal += 4

	packInfo = Info{
		hash:        hash,
		objectCount: count,
		objectInfo:  make([]objectInfo, count),
	}

	h := sha1.New()
	c := crc32.NewIEEE()

	for i := range count {
		oInfo := objectInfo{
			offset: uint32(readTotal),
		}

		var objectType object.Type
		var size int64
		var header []byte
		if objectType, size, header, err = parseObjectHeader(br); err != nil {
			return
		}
		readTotal += len(header)

		tr := trackingReader{
			br,
			new(bytes.Buffer),
		}

		var zf io.ReadCloser
		if zf, err = zlib.NewReader(tr); err != nil {
			return
		}

		h.Reset() // sha1 is computed from unpacked object
		fmt.Fprintf(h, "%s %d\x00", objectType, size)
		if _, err = io.Copy(h, zf); err != nil {
			zf.Close()
			return
		}
		if err = zf.Close(); err != nil {
			return
		}

		readTotal += len(tr.w.Bytes())

		c.Reset() // crc32 is computed from packed object
		c.Write(header)
		c.Write(tr.w.Bytes())

		oInfo.hash = [20]byte(h.Sum(nil))
		oInfo.checksum = [4]byte(c.Sum(nil))
		packInfo.objectInfo[i] = oInfo
		packInfo.objectHashStarts[oInfo.hash[0]] += 1
	}

	slices.SortFunc(packInfo.objectInfo, func(a, b objectInfo) int {
		return bytes.Compare(a.hash[:], b.hash[:])
	})

	return
}

// ─── Write Idx For Pack ──────────────────────────────────────────────────────

func WriteIdx(path string, packInfo Info) (err error) {
	pack := filepath.Join(path, ".git", "objects", "pack")
	idx := fmt.Sprintf("pack-%s.idx", hex.EncodeToString(packInfo.hash[:]))

	tmp, err := os.CreateTemp(pack, fmt.Sprintf("%s.*.tmp", idx))
	if err != nil {
		return
	}
	defer tmp.Close()
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	h := sha1.New()
	fh := io.MultiWriter(tmp, h)

	if _, err = fh.Write([]byte{0xff, 't', 'O', 'c'}); err != nil {
		return
	}
	if err = binary.Write(fh, binary.BigEndian, uint32(2)); err != nil {
		return
	}

	var fanoutTable [256]uint32

	fanoutTable[0] = packInfo.objectHashStarts[0]
	for i := range 255 {
		fanoutTable[i+1] += fanoutTable[i] + packInfo.objectHashStarts[i+1]
	}

	if err = binary.Write(fh, binary.BigEndian, fanoutTable); err != nil {
		return
	}

	hashTable := make([][20]byte, packInfo.objectCount)
	checksumTable := make([][4]byte, packInfo.objectCount)
	offsetTable := make([]uint32, packInfo.objectCount)

	for i, info := range packInfo.objectInfo {
		hashTable[i] = info.hash
		checksumTable[i] = info.checksum
		offsetTable[i] = info.offset
	}

	if err = binary.Write(fh, binary.BigEndian, hashTable); err != nil {
		return
	}
	if err = binary.Write(fh, binary.BigEndian, checksumTable); err != nil {
		return
	}
	if err = binary.Write(fh, binary.BigEndian, offsetTable); err != nil {
		return
	}

	if err = binary.Write(fh, binary.BigEndian, packInfo.hash); err != nil {
		return
	}

	if _, err = tmp.Write(h.Sum(nil)); err != nil {
		return
	}

	if err = tmp.Close(); err != nil {
		return
	}

	err = os.Rename(tmpPath, filepath.Join(pack, idx))

	return
}

// ─────────────────────────────────────────────────────────────────────────────
