package network

import (
	"bytes"
	"compress/zlib"
	"crypto/sha1"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscoverRefs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/info/refs" {
			t.Errorf("expected path /info/refs, got %s", r.URL.Path)
		}

		if r.URL.Query().Get("service") != "git-upload-pack" {
			t.Errorf("expected service=git-upload-pack, got %s", r.URL.Query().Get("service"))
		}

		if ua := r.Header.Get("User-Agent"); ua == "" {
			t.Errorf("expected User-Agent header to be set")
		}

		w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
		w.WriteHeader(http.StatusOK)

		// Stream structure:
		// - Service header packet
		// - Flush packet (0000)
		// - Ref entry for main branch (with capabilities null byte)
		// - Ref entry for a tag
		// - Trailing flush packet (0000)
		mockPktStream :=
			"001e# service=git-upload-pack\n" +
				"0000" +
				"00600123456789abcdef0123456789abcdef01234567 refs/heads/main\x00symref=refs/heads/master thin-pack\n" +
				"003cfedcba9876543210fedcba9876543210fedcba98 refs/tags/v1.0\n" +
				"0000"

		w.Write([]byte(mockPktStream))
	}))
	defer ts.Close()

	refs, caps, err := DiscoverRefs(ts.URL)
	if err != nil {
		t.Fatalf("DiscoverRefs failed: %v", err)
	}

	expectedMainHash := "0123456789abcdef0123456789abcdef01234567"
	if refs["refs/heads/main"] != expectedMainHash {
		t.Errorf("expected main ref %s, got %s", expectedMainHash, refs["refs/heads/main"])
	}

	expectedTagHash := "fedcba9876543210fedcba9876543210fedcba98"
	if refs["refs/tags/v1.0"] != expectedTagHash {
		t.Errorf("expected tag ref %s, got %s", expectedTagHash, refs["refs/tags/v1.0"])
	}

	expectedRef := "refs/heads/master"
	if caps["symref"] != expectedRef {
		t.Errorf("expected symref %s, got %s", expectedRef, caps["symref"])
	}
}

func TestFetchPacks(t *testing.T) {
	var packBuf bytes.Buffer
	packBuf.WriteString("PACK")
	binary.Write(&packBuf, binary.BigEndian, uint32(2))
	binary.Write(&packBuf, binary.BigEndian, uint32(1))
	// Object type: OBJ_BLOB (3 -> binary 011)
	// Content size: 3 bytes ("hi\n")
	// Encoding byte: [MSB continuation (0)] [Type (3 bits: 011)] [Size lower 4 bits (3: 0011)]
	// Binary: 00110011 -> Hex: 0x33
	packBuf.WriteByte(0x33)
	var zlibBuf bytes.Buffer
	zw := zlib.NewWriter(&zlibBuf)
	if _, err := zw.Write([]byte("hi\n")); err != nil {
		t.Fatalf("failed to write zlib data: %v", err)
	}
	zw.Close()
	packBuf.Write(zlibBuf.Bytes())
	hash := sha1.Sum(packBuf.Bytes())
	packBuf.Write(hash[:])

	var body bytes.Buffer
	body.WriteString("0008NAK\n")
	body.WriteString("0000")
	body.Write(packBuf.Bytes())

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST request, got %s", r.Method)
		}
		if !strings.HasSuffix(r.URL.Path, "/git-upload-pack") {
			t.Errorf("expected path ending in /git-upload-pack, got %s", r.URL.Path)
		}

		if ct := r.Header.Get("Content-Type"); ct != "application/x-git-upload-pack-request" {
			t.Errorf("expected Content-Type application/x-git-upload-pack-request, got %s", ct)
		}
		if accept := r.Header.Get("Accept"); accept != "application/x-git-upload-pack-result" {
			t.Errorf("expected Accept application/x-git-upload-pack-result, got %s", accept)
		}

		bodyBytes, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("failed to read request body: %v", err)
		}

		bodyStr := string(bodyBytes)
		if !strings.Contains(bodyStr, "want ") || !strings.Contains(bodyStr, "done") {
			t.Errorf("request body missing 'want' or 'done' commands: %q", bodyStr)
		}

		w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
		w.Write(body.Bytes())
	}))
	defer ts.Close()

	mockHash := "33da22bbf68d02165470bbf02cedfe5d06db0480"

	reader, err := FetchPacks(ts.URL, []string{mockHash})
	if err != nil {
		t.Fatalf("FetchPack failed: %v", err)
	}
	defer reader.Close()

	contents, err := io.ReadAll(reader)
	t.Log(string(contents), err)
}
