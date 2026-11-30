package pkt

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
)

type Packet interface {
	Flush() bool
	Len() int
	Data() []byte
}

type flush struct {
}

func (*flush) Flush() bool {
	return true
}

func (*flush) Len() int {
	return 0
}

func (*flush) Data() []byte {
	return nil
}

type dataPacket struct {
	data []byte
}

func (*dataPacket) Flush() bool {
	return false
}

func (d *dataPacket) Len() int {
	return len(d.data)
}

func (d *dataPacket) Data() []byte {
	return d.data
}

type PacketStream []Packet

func (p *PacketStream) Write(b []byte) {
	*p = append(*p, &dataPacket{b})
}

func (p *PacketStream) WriteString(s string) {
	*p = append(*p, &dataPacket{[]byte(s)})
}

func (p *PacketStream) Flush() {
	*p = append(*p, &flush{})
}

func (p *PacketStream) Serialize() (r io.Reader, err error) {
	var buf bytes.Buffer

	for _, packet := range *p {
		if _, ok := packet.(*flush); ok {
			buf.WriteString("0000")
			continue
		}

		buf.WriteString(fmt.Sprintf("%04x%s", len(packet.Data())+4, packet.Data()))
	}

	r = &buf

	return
}

// ─── Parse Pkt-line Data streams Into Flush Or Data Packets ──────────────────

func (p *PacketStream) ParseOne(r io.Reader) (err error) {
	pktLenBytes := make([]byte, 4)
	if err = binary.Read(r, binary.BigEndian, &pktLenBytes); err != nil {
		return
	}

	var pktLen uint64
	if pktLen, err = strconv.ParseUint(string(pktLenBytes), 16, 32); err != nil {
		return
	}

	if pktLen == 0 {
		p.Flush()
		return
	}

	data := make([]byte, pktLen-4)

	if _, err = io.ReadFull(r, data); err != nil {
		return
	}

	p.Write(data)

	return
}

func Parse(r io.Reader) (packets PacketStream, err error) {
	for err == nil {
		err = packets.ParseOne(r)
	}

	if errors.Is(err, io.EOF) {
		err = nil
	}

	return
}

// ─────────────────────────────────────────────────────────────────────────────
