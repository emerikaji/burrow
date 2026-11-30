package object

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type Type string

const (
	OBJ_COMMIT Type = "commit"
	OBJ_TREE        = "tree"
	OBJ_BLOB        = "blob"
	OBJ_TAG         = "tag"
)

var TypeTable = map[byte]Type{
	1: OBJ_COMMIT,
	2: OBJ_TREE,
	3: OBJ_BLOB,
	4: OBJ_TAG,
}

// ─── Prepare Hash And Payload For Object ─────────────────────────────────────

func Hash(object Type, content []byte) (hash [20]byte, payload []byte) {
	payload = append([]byte(fmt.Sprintf("%s %d\x00", object, len(content))), content...)

	hash = sha1.Sum(payload)

	return
}

// ─── Write Object ────────────────────────────────────────────────────────────

func Write(path string, hash [20]byte, payload []byte) (err error) {
	hashString := hex.EncodeToString(hash[:])

	objectPath := filepath.Join(path, ".git", "objects", hashString[0:2])
	object := filepath.Join(objectPath, hashString[2:])

	if _, err = os.Stat(object); err == nil {
		return
	}

	if err = os.MkdirAll(objectPath, 0755); err != nil {
		return
	}

	tmpObject, err := os.CreateTemp(objectPath, "tmp*")
	if err != nil {
		return
	}
	tmp := tmpObject.Name()

	defer func() {
		tmpObject.Close()
		if err != nil {
			os.Remove(tmp)
		}
	}()

	objectWriter := zlib.NewWriter(tmpObject)
	_, writerErr := objectWriter.Write(payload)
	closeErr := objectWriter.Close()

	err = tmpObject.Close()

	if writerErr != nil {
		return writerErr
	}

	if closeErr != nil {
		return closeErr
	}

	if err = os.Chmod(tmp, 0444); err != nil {
		return err
	}

	return os.Rename(tmp, object)
}

// ─── Get Full Contents From Written Object ───────────────────────────────────

func ReadAndUnpack(path string, hash [20]byte) (content []byte, err error) {
	hashString := hex.EncodeToString(hash[:])

	objectPath := filepath.Join(path, ".git", "objects", hashString[0:2])
	object := filepath.Join(objectPath, hashString[2:])

	compressedPayload, err := os.ReadFile(object)
	if err != nil {
		return
	}

	objectReader, err := zlib.NewReader(bytes.NewReader(compressedPayload))
	if err != nil {
		return
	}

	payload, readErr := io.ReadAll(objectReader)

	err = objectReader.Close()

	if readErr != nil {
		return
	}

	if err != nil {
		return
	}

	content = payload[bytes.IndexByte(payload, '\x00')+1:]

	return
}

// ─────────────────────────────────────────────────────────────────────────────
