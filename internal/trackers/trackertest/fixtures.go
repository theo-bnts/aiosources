// Package trackertest provides local tracker fixtures for protocol and service tests.
package trackertest

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"slices"
	"testing"
)

type HTTPCounts struct{ Complete, Incomplete, Downloaded int }

type UDPCounts struct{ Seeders, Completed, Leechers int32 }

func ScrapeResponse(entries map[string]HTTPCounts) []byte {
	var b bytes.Buffer
	b.WriteString("d5:filesd")
	for hexHash, item := range entries {
		raw, err := hex.DecodeString(hexHash)
		if err != nil || len(raw) != 20 {
			panic("invalid test hash: " + hexHash)
		}
		fmt.Fprintf(&b, "20:")
		b.Write(raw)
		fmt.Fprintf(&b, "d8:completei%de10:downloadedi%de10:incompletei%dee", item.Complete, item.Downloaded, item.Incomplete)
	}
	b.WriteString("ee")
	return b.Bytes()
}

func StartUDP(t *testing.T, counts map[string]UDPCounts) string {
	t.Helper()
	return StartLossyUDP(t, counts)
}

// StartLossyUDP ignores the received datagrams whose position, starting at one,
// is listed in lost. A stray reply to another transaction precedes every answer.
func StartLossyUDP(t *testing.T, counts map[string]UDPCounts, lost ...int) string {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	const udpActionConnect, udpActionScrape = 0, 2
	const connID = uint64(0x1122334455667788)
	go func() {
		buf := make([]byte, 4096)
		for received := 1; ; received++ {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 16 || slices.Contains(lost, received) {
				continue
			}
			action := binary.BigEndian.Uint32(buf[8:12])
			txID := binary.BigEndian.Uint32(buf[12:16])
			if len(lost) > 0 {
				var stray [16]byte
				binary.BigEndian.PutUint32(stray[0:4], action)
				binary.BigEndian.PutUint32(stray[4:8], txID+1)
				_, _ = pc.WriteTo(stray[:], addr)
			}
			switch action {
			case udpActionConnect:
				var resp [16]byte
				binary.BigEndian.PutUint32(resp[0:4], udpActionConnect)
				binary.BigEndian.PutUint32(resp[4:8], txID)
				binary.BigEndian.PutUint64(resp[8:16], connID)
				_, _ = pc.WriteTo(resp[:], addr)
			case udpActionScrape:
				if binary.BigEndian.Uint64(buf[0:8]) != connID {
					continue
				}
				hashCount := (n - 16) / 20
				resp := make([]byte, 8+hashCount*12)
				binary.BigEndian.PutUint32(resp[0:4], udpActionScrape)
				binary.BigEndian.PutUint32(resp[4:8], txID)
				for i := 0; i < hashCount; i++ {
					h := hex.EncodeToString(buf[16+i*20 : 16+(i+1)*20])
					entry := counts[h]
					off := 8 + i*12
					binary.BigEndian.PutUint32(resp[off:off+4], uint32(entry.Seeders))
					binary.BigEndian.PutUint32(resp[off+4:off+8], uint32(entry.Completed))
					binary.BigEndian.PutUint32(resp[off+8:off+12], uint32(entry.Leechers))
				}
				_, _ = pc.WriteTo(resp, addr)
			}
		}
	}()
	return "udp://" + pc.LocalAddr().String() + "/announce"
}
