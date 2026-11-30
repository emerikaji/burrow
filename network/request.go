package network

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/emerikaji/burrow/pkt"
)

// ─── GET References From A Git Repository ────────────────────────────────────

func DiscoverRefs(url string) (refs map[string]string, capabilities map[string]string, err error) {
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/info/refs?service=git-upload-pack", url), nil)
	if err != nil {
		return
	}

	req.Header.Set("User-Agent", "git/burrow-v0.1.0")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("unexpected status %v", resp.Status)
		return
	}

	packets, err := pkt.Parse(resp.Body)
	if err != nil {
		return
	}

	if len(packets) < 3 {
		err = errors.New("missing packets")
		return
	}

	if string(packets[0].Data()) != "# service=git-upload-pack\n" {
		err = errors.New("header mismatch")
		return
	}

	if !packets[1].Flush() {
		err = errors.New("missing flush after header")
		return
	}

	refs = make(map[string]string)

	for _, packet := range packets[2:] {
		if packet.Flush() {
			break
		}

		line := string(packet.Data())
		line, found := strings.CutSuffix(line, "\n")
		if !found {
			err = errors.New("unterminated line")
			return
		}

		if idx := strings.IndexByte(line, '\x00'); capabilities == nil && idx != -1 {
			capabilities = make(map[string]string)

			for capability := range strings.SplitSeq(line[idx+1:], " ") {
				if capability == "" {
					continue
				}
				capabilityName, capabilityVal, found := strings.Cut(capability, "=")
				if !found {
					capabilityVal = "true"
				}
				capabilities[capabilityName] = capabilityVal
			}

			line = line[:idx]
		}

		hash, name, found := strings.Cut(line, " ")
		if !found {
			continue
		}
		refs[name] = hash
	}

	return
}

// ─── POST Hashes To Get Packfile From Git Repository ─────────────────────────

func FetchPacks(url string, wantHashes []string) (packfile io.ReadCloser, err error) {
	var packets pkt.PacketStream
	for _, wantHash := range wantHashes {
		packets.WriteString(fmt.Sprintf("want %s\n", wantHash))
	}
	packets.Flush()
	packets.WriteString("done\n")

	r, err := packets.Serialize()
	if err != nil {
		return
	}

	req, err := http.NewRequest("POST", fmt.Sprintf("%s/git-upload-pack", url), r)
	if err != nil {
		return
	}

	req.Header.Set("User-Agent", "git/burrow-v0.1.0")
	req.Header.Set("Content-Type", "application/x-git-upload-pack-request")
	req.Header.Set("Accept", "application/x-git-upload-pack-result")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return
	}

	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("unexpected status %v", resp.Status)
		return
	}

	var headers pkt.PacketStream
	if err = headers.ParseOne(resp.Body); err != nil {
		return
	}
	if string(headers[0].Data()) != "NAK\n" {
		err = errors.New("header mismatch")
		return
	}

	if err = headers.ParseOne(resp.Body); err != nil {
		return
	}
	if !headers[1].Flush() {
		err = errors.New("missing flush after header")
	}

	packfile = resp.Body

	return
}

// ─────────────────────────────────────────────────────────────────────────────
