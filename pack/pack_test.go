package pack

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteAndHash(t *testing.T) {
	dir := t.TempDir()

	content := []byte("mock-git-packfile-or-index-content")
	reader := bytes.NewReader(content)

	expectedHashBytes := sha1.Sum(content)
	expectedHashStr := hex.EncodeToString(expectedHashBytes[:])

	hash, err := WriteAndHash(dir, "pack", reader)
	if err != nil {
		t.Fatalf("WriteAndHash failed: %v", err)
	}

	if hash != expectedHashBytes {
		t.Errorf("expected hash %x, got %x", expectedHashBytes, hash)
	}

	expectedFileName := "pack-" + expectedHashStr + ".pack"
	expectedPath := filepath.Join(dir, ".git", "objects", "pack", expectedFileName)

	if _, err = os.Stat(expectedPath); os.IsNotExist(err) {
		t.Errorf("expected file to exist at %s", expectedPath)
	}

	fileData, err := os.ReadFile(expectedPath)
	if err != nil {
		t.Fatalf("failed to read written file: %v", err)
	}
	if !bytes.Equal(fileData, content) {
		t.Errorf("expected file content %q, got %q", content, fileData)
	}
}

func TestReadPack(t *testing.T) {
	dir := t.TempDir()

	var packBuf bytes.Buffer
	packBuf.WriteString("PACK")
	binary.Write(&packBuf, binary.BigEndian, uint32(2))
	binary.Write(&packBuf, binary.BigEndian, uint32(2))

	// ─── Object 1 ────────────────────────────────────────────────────────

	offset1 := uint32(packBuf.Len()) // Should be 12
	// Header for size 9, OBJ_BLOB: type=3 (011), size=9 (1001) -> 00111001 = 0x39
	headerByte1 := byte(0x39)
	blob1 := "hi world\n"
	packBuf.WriteByte(headerByte1)

	var zlibBuf1 bytes.Buffer
	zw1 := zlib.NewWriter(&zlibBuf1)
	zw1.Write([]byte(blob1))
	zw1.Close()
	zlibBytes1 := zlibBuf1.Bytes()
	packBuf.Write(zlibBytes1)

	// Expected CRC32 for Object 1 (header + compressed body)
	var packedObj1 bytes.Buffer
	packedObj1.WriteByte(headerByte1)
	packedObj1.Write(zlibBytes1)
	crc1 := crc32.ChecksumIEEE(packedObj1.Bytes())
	var crcBytes1 [4]byte
	binary.BigEndian.PutUint32(crcBytes1[:], crc1)

	// Expected SHA-1 for Object 1 (uncompressed payload)
	rawObj1 := append([]byte("blob 9\x00"), []byte(blob1)...)
	expectedHash1 := sha1.Sum(rawObj1)

	// ─── Object 2 ────────────────────────────────────────────────────────

	offset2 := uint32(packBuf.Len()) // Dynamic offset right after Object 1
	// Header for size 12, OBJ_BLOB: type=3 (011), size=12 (1100) -> 00111100 = 0x3C
	headerByte2 := byte(0x3C)
	blob2 := "hello world\n"
	packBuf.WriteByte(headerByte2)

	var zlibBuf2 bytes.Buffer
	zw2 := zlib.NewWriter(&zlibBuf2)
	zw2.Write([]byte(blob2))
	zw2.Close()
	zlibBytes2 := zlibBuf2.Bytes()
	packBuf.Write(zlibBytes2)

	// Expected CRC32 for Object 2
	var packedObj2 bytes.Buffer
	packedObj2.WriteByte(headerByte2)
	packedObj2.Write(zlibBytes2)
	crc2 := crc32.ChecksumIEEE(packedObj2.Bytes())
	var crcBytes2 [4]byte
	binary.BigEndian.PutUint32(crcBytes2[:], crc2)

	// Expected SHA-1 for Object 2
	rawObj2 := append([]byte("blob 12\x00"), []byte(blob2)...)
	expectedHash2 := sha1.Sum(rawObj2)

	// ─────────────────────────────────────────────
	// Packfile Trailer & File Writing
	// ─────────────────────────────────────────────
	packBuf.Write(make([]byte, 20)) // 20-byte checksum trailer
	packHashBytes := sha1.Sum(packBuf.Bytes())

	packDir := filepath.Join(dir, ".git", "objects", "pack")
	os.MkdirAll(packDir, 0755)
	fileName := "pack-" + hex.EncodeToString(packHashBytes[:]) + ".pack"
	os.WriteFile(filepath.Join(packDir, fileName), packBuf.Bytes(), 0644)

	// Run ReadPack
	packInfo, err := ReadPack(dir, packHashBytes)
	if err != nil {
		t.Fatalf("ReadPack failed: %v", err)
	}

	if packInfo.objectCount != 2 {
		t.Errorf("expected object count 2, got %d", packInfo.objectCount)
	}

	// ─────────────────────────────────────────────
	// Assertions for Object 1
	// ─────────────────────────────────────────────
	if len(packInfo.objectInfo) > 0 && packInfo.objectInfo[0].hash != expectedHash1 {
		t.Errorf("obj 0 hash mismatch: expected %x, got %x", expectedHash1, packInfo.objectInfo[0].hash)
	}
	if len(packInfo.objectInfo) > 0 && packInfo.objectInfo[0].checksum != crcBytes1 {
		t.Errorf("obj 0 crc mismatch: expected %x, got %x", crcBytes1, packInfo.objectInfo[0].checksum)
	}
	if len(packInfo.objectInfo) > 0 && packInfo.objectInfo[0].offset != offset1 {
		t.Errorf("obj 0 offset mismatch: expected %d, got %d", offset1, packInfo.objectInfo[0].offset)
	}

	// ─────────────────────────────────────────────
	// Assertions for Object 2
	// ─────────────────────────────────────────────
	if len(packInfo.objectInfo) > 1 && packInfo.objectInfo[1].hash != expectedHash2 {
		t.Errorf("obj 0 hash mismatch: expected %x, got %x", expectedHash1, packInfo.objectInfo[1].hash)
	}
	if len(packInfo.objectInfo) > 1 && packInfo.objectInfo[1].checksum != crcBytes2 {
		t.Errorf("obj 0 crc mismatch: expected %x, got %x", crcBytes1, packInfo.objectInfo[1].checksum)
	}
	if len(packInfo.objectInfo) > 1 && packInfo.objectInfo[1].offset != offset2 {
		t.Errorf("obj 0 offset mismatch: expected %d, got %d", offset1, packInfo.objectInfo[1].offset)
	}
}

func TestWriteIdx(t *testing.T) {
	dir := t.TempDir()

	rawA := []byte("blob 3\x00hi\n")
	rawB := []byte("blob 12\x00hello world\n")
	hashA := sha1.Sum(rawA)
	hashB := sha1.Sum(rawB)

	var crcA, crcB [4]byte
	binary.BigEndian.PutUint32(crcA[:], crc32.ChecksumIEEE([]byte("packed-obj-1")))
	binary.BigEndian.PutUint32(crcB[:], crc32.ChecksumIEEE([]byte("packed-obj-2")))

	entryA := objectInfo{hash: hashA, checksum: crcA, offset: 12}
	entryB := objectInfo{hash: hashB, checksum: crcB, offset: 34}

	// Place entries in sorted hash order to match ReadPack's post-sort contract.
	sortedFirst, sortedSecond := entryA, entryB
	if bytes.Compare(sortedFirst.hash[:], sortedSecond.hash[:]) > 0 {
		sortedFirst, sortedSecond = sortedSecond, sortedFirst
	}

	var hashStarts [256]uint32
	hashStarts[sortedFirst.hash[0]]++
	hashStarts[sortedSecond.hash[0]]++

	packHash := sha1.Sum([]byte("mock-packfile-content"))

	info := Info{
		hash:             packHash,
		objectHashStarts: hashStarts,
		objectCount:      2,
		objectInfo: []objectInfo{
			sortedFirst,
			sortedSecond,
		},
	}

	packDir := filepath.Join(dir, ".git", "objects", "pack")
	if err := os.MkdirAll(packDir, 0755); err != nil {
		t.Fatalf("failed to create directory: %v", err)
	}

	if err := WriteIdx(dir, info); err != nil {
		t.Fatalf("WriteIdx failed: %v", err)
	}

	idxPath := filepath.Join(
		packDir,
		"pack-"+hex.EncodeToString(packHash[:])+".idx",
	)

	data, err := os.ReadFile(idxPath)
	if err != nil {
		t.Fatalf("failed to read generated idx file: %v", err)
	}

	// 4 (magic) + 4 (version) + 256*4 (fan-out) + 2*20 (hashes) + 2*4 (crc32) + 2*4 (offsets) + 20 (pack sha1) + 20 (idx sha1)
	const expectedLen = 8 + (256 * 4) + (2 * 20) + (2 * 4) + (2 * 4) + 20 + 20
	if len(data) != expectedLen {
		t.Fatalf("expected idx length %d, got %d", expectedLen, len(data))
	}

	// 1. Magic (\xfftOc) and version (2)
	if !bytes.Equal(data[0:4], []byte{0xff, 't', 'O', 'c'}) {
		t.Errorf("invalid idx magic: got %x", data[0:4])
	}
	if ver := binary.BigEndian.Uint32(data[4:8]); ver != 2 {
		t.Errorf("expected idx version 2, got %d", ver)
	}

	// 2. Fan-out table (cumulative counts per first byte)
	fanOutStart := 8
	b0, b1 := sortedFirst.hash[0], sortedSecond.hash[0]
	for k := 0; k < 256; k++ {
		val := binary.BigEndian.Uint32(data[fanOutStart+k*4 : fanOutStart+(k+1)*4])
		var want uint32
		switch {
		case k < int(b0) && k < int(b1):
			want = 0
		case k >= int(b0) && k < int(b1):
			want = 1
		case k >= int(b1) && k < int(b0):
			want = 1
		default:
			want = 2
		}
		if val != want {
			t.Errorf("fan-out[%d]: expected %d, got %d", k, want, val)
			break
		}
	}

	// 3. Sorted SHA-1 table
	shaTableStart := fanOutStart + 256*4
	if !bytes.Equal(data[shaTableStart:shaTableStart+20], sortedFirst.hash[:]) {
		t.Errorf("sorted hash[0] mismatch: expected %x, got %x", sortedFirst.hash, data[shaTableStart:shaTableStart+20])
	}
	if !bytes.Equal(data[shaTableStart+20:shaTableStart+40], sortedSecond.hash[:]) {
		t.Errorf("sorted hash[1] mismatch: expected %x, got %x", sortedSecond.hash, data[shaTableStart+20:shaTableStart+40])
	}

	// 4. CRC32 table
	crcTableStart := shaTableStart + 2*20
	if !bytes.Equal(data[crcTableStart:crcTableStart+4], sortedFirst.checksum[:]) {
		t.Errorf("crc[0] mismatch: expected %x, got %x", sortedFirst.checksum, data[crcTableStart:crcTableStart+4])
	}
	if !bytes.Equal(data[crcTableStart+4:crcTableStart+8], sortedSecond.checksum[:]) {
		t.Errorf("crc[1] mismatch: expected %x, got %x", sortedSecond.checksum, data[crcTableStart+4:crcTableStart+8])
	}

	// 5. Offset table
	offTableStart := crcTableStart + 2*4
	if gotOff0 := binary.BigEndian.Uint32(data[offTableStart : offTableStart+4]); gotOff0 != sortedFirst.offset {
		t.Errorf("offset[0] mismatch: expected %d, got %d", sortedFirst.offset, gotOff0)
	}
	if gotOff1 := binary.BigEndian.Uint32(data[offTableStart+4 : offTableStart+8]); gotOff1 != sortedSecond.offset {
		t.Errorf("offset[1] mismatch: expected %d, got %d", sortedSecond.offset, gotOff1)
	}

	// 6. Trailing pack checksum and idx checksum
	trailerStart := offTableStart + 2*4
	if !bytes.Equal(data[trailerStart:trailerStart+20], packHash[:]) {
		t.Errorf("trailing pack hash mismatch: expected %x, got %x", packHash, data[trailerStart:trailerStart+20])
	}

	expectedIdxHash := sha1.Sum(data[:trailerStart+20])
	if !bytes.Equal(data[trailerStart+20:trailerStart+40], expectedIdxHash[:]) {
		t.Errorf("trailing idx hash mismatch: expected %x, got %x", expectedIdxHash, data[trailerStart+20:trailerStart+40])
	}
}
