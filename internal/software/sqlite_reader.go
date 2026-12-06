package software

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

const (
	sqliteHeaderSize    = 100
	sqliteMaxTreeDepth  = 64
	sqliteMaxPayloadLen = 1 << 20 // 1 MiB guard per record
)

var sqliteMagic = []byte("SQLite format 3\x00")

type sqliteValueKind uint8

const (
	sqliteNull sqliteValueKind = iota
	sqliteInt
	sqliteFloat
	sqliteBlob
	sqliteText
)

type sqliteValue struct {
	kind sqliteValueKind
	i    int64
	f    float64
	b    []byte
	s    string
}

type sqliteReader struct {
	r          io.ReaderAt
	size       int64
	pageSize   int
	usableSize int
	pageCount  uint32
}

type sqliteTableInfo struct {
	name     string
	rootPage uint32
	columns  map[string]int
}

func openSQLiteReader(r io.ReaderAt, size int64) (*sqliteReader, error) {
	if size < sqliteHeaderSize {
		return nil, errors.New("sqlite file is too small")
	}
	var hdr [sqliteHeaderSize]byte
	if _, err := r.ReadAt(hdr[:], 0); err != nil {
		return nil, fmt.Errorf("read sqlite header: %w", err)
	}
	if !bytes.Equal(hdr[:16], sqliteMagic) {
		return nil, errors.New("invalid sqlite file signature")
	}
	pageSize := int(binary.BigEndian.Uint16(hdr[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize > 65536 || pageSize&(pageSize-1) != 0 {
		return nil, fmt.Errorf("invalid sqlite page size: %d", pageSize)
	}
	reserved := int(hdr[20])
	usableSize := pageSize - reserved
	if usableSize < 480 {
		return nil, fmt.Errorf("invalid sqlite usable page size: %d", usableSize)
	}
	encoding := binary.BigEndian.Uint32(hdr[56:60])
	if encoding != 1 {
		return nil, fmt.Errorf("unsupported sqlite text encoding: %d", encoding)
	}
	maxPages := size / int64(pageSize)
	if maxPages <= 0 || maxPages > math.MaxUint32 {
		return nil, errors.New("invalid sqlite database size")
	}
	declared := binary.BigEndian.Uint32(hdr[28:32])
	pageCount := uint32(maxPages)
	if declared > 0 && declared < pageCount {
		pageCount = declared
	}
	return &sqliteReader{
		r:          r,
		size:       size,
		pageSize:   pageSize,
		usableSize: usableSize,
		pageCount:  pageCount,
	}, nil
}

func (db *sqliteReader) readPage(pageNum uint32, buf []byte) error {
	if pageNum == 0 || pageNum > db.pageCount {
		return fmt.Errorf("sqlite page %d out of range (1..%d)", pageNum, db.pageCount)
	}
	off := int64(pageNum-1) * int64(db.pageSize)
	if off+int64(db.pageSize) > db.size {
		return fmt.Errorf("sqlite page %d exceeds file bounds", pageNum)
	}
	_, err := db.r.ReadAt(buf[:db.pageSize], off)
	return err
}

func (db *sqliteReader) tables(ctx context.Context) (map[string]sqliteTableInfo, error) {
	out := make(map[string]sqliteTableInfo)
	err := db.scanTable(ctx, 1, func(_ int64, cols []sqliteValue) error {
		if len(cols) < 5 {
			return nil
		}
		if cols[0].kind != sqliteText || !strings.EqualFold(cols[0].s, "table") {
			return nil
		}
		if cols[1].kind != sqliteText || cols[3].kind != sqliteInt || cols[3].i <= 0 || cols[3].i > int64(db.pageCount) {
			return nil
		}
		name := strings.ToLower(strings.TrimSpace(cols[1].s))
		sqlText := ""
		if cols[4].kind == sqliteText {
			sqlText = cols[4].s
		}
		out[name] = sqliteTableInfo{
			name:     name,
			rootPage: uint32(cols[3].i),
			columns:  parseSQLiteTableColumns(sqlText),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read sqlite_master: %w", err)
	}
	return out, nil
}

func parseSQLiteTableColumns(createSQL string) map[string]int {
	open := strings.IndexByte(createSQL, '(')
	close := strings.LastIndexByte(createSQL, ')')
	if open < 0 || close <= open+1 {
		return nil
	}
	body := createSQL[open+1 : close]
	parts := splitTopLevelCSV(body)
	cols := make(map[string]int, len(parts))
	idx := 0
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		upper := strings.ToUpper(trimmed)
		if strings.HasPrefix(upper, "PRIMARY ") ||
			strings.HasPrefix(upper, "UNIQUE ") ||
			strings.HasPrefix(upper, "UNIQUE(") ||
			strings.HasPrefix(upper, "CHECK ") ||
			strings.HasPrefix(upper, "CHECK(") ||
			strings.HasPrefix(upper, "FOREIGN ") ||
			strings.HasPrefix(upper, "CONSTRAINT ") {
			continue
		}
		name := extractSQLiteIdent(trimmed)
		if name != "" {
			cols[strings.ToLower(name)] = idx
			idx++
		}
	}
	return cols
}

func splitTopLevelCSV(s string) []string {
	var out []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if (quote == '[' && c == ']') || (quote != '[' && c == quote) {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`', '[':
			quote = c
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	out = append(out, s[start:])
	return out
}

func extractSQLiteIdent(def string) string {
	if def == "" {
		return ""
	}
	switch def[0] {
	case '[':
		if end := strings.IndexByte(def[1:], ']'); end >= 0 {
			return def[1 : 1+end]
		}
	case '"', '`', '\'':
		q := def[0]
		if end := strings.IndexByte(def[1:], q); end >= 0 {
			return def[1 : 1+end]
		}
	}
	end := 0
	for end < len(def) {
		c := def[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' {
			end++
			continue
		}
		break
	}
	return def[:end]
}

func (db *sqliteReader) scanTable(ctx context.Context, rootPage uint32, fn func(rowid int64, cols []sqliteValue) error) error {
	visited := make(map[uint32]struct{}, 64)
	overflowBuf := make([]byte, db.pageSize)
	var vals []sqliteValue
	var walk func(pageNum uint32, depth int) error
	walk = func(pageNum uint32, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > sqliteMaxTreeDepth {
			return errors.New("sqlite b-tree exceeds maximum depth")
		}
		if _, seen := visited[pageNum]; seen {
			return fmt.Errorf("sqlite b-tree cycle at page %d", pageNum)
		}
		visited[pageNum] = struct{}{}

		page := make([]byte, db.pageSize)
		if err := db.readPage(pageNum, page); err != nil {
			return err
		}
		hdrOff := 0
		if pageNum == 1 {
			hdrOff = sqliteHeaderSize
		}
		if hdrOff+8 > db.usableSize {
			return errors.New("sqlite page header out of bounds")
		}
		pageType := page[hdrOff]
		cellCount := int(binary.BigEndian.Uint16(page[hdrOff+3 : hdrOff+5]))
		switch pageType {
		case 0x05: // interior table b-tree page
			if hdrOff+12 > db.usableSize {
				return errors.New("sqlite interior page header out of bounds")
			}
			rightChild := binary.BigEndian.Uint32(page[hdrOff+8 : hdrOff+12])
			ptrOff := hdrOff + 12
			if ptrOff+cellCount*2 > db.usableSize {
				return errors.New("sqlite interior cell pointer array out of bounds")
			}
			children := make([]uint32, 0, cellCount+1)
			for i := 0; i < cellCount; i++ {
				cellOff := int(binary.BigEndian.Uint16(page[ptrOff+i*2 : ptrOff+i*2+2]))
				if cellOff < ptrOff+cellCount*2 || cellOff+4 > db.usableSize {
					return errors.New("sqlite interior cell offset out of bounds")
				}
				children = append(children, binary.BigEndian.Uint32(page[cellOff:cellOff+4]))
			}
			children = append(children, rightChild)
			// Release interior page slice before descending into subtrees.
			page = nil
			for _, child := range children {
				if err := walk(child, depth+1); err != nil {
					return err
				}
			}
			return nil

		case 0x0d: // leaf table b-tree page
			ptrOff := hdrOff + 8
			if ptrOff+cellCount*2 > db.usableSize {
				return errors.New("sqlite leaf cell pointer array out of bounds")
			}
			for i := 0; i < cellCount; i++ {
				if i&255 == 0 {
					if err := ctx.Err(); err != nil {
						return err
					}
				}
				cellOff := int(binary.BigEndian.Uint16(page[ptrOff+i*2 : ptrOff+i*2+2]))
				if cellOff < ptrOff+cellCount*2 || cellOff >= db.usableSize {
					return errors.New("sqlite leaf cell offset out of bounds")
				}
				payloadLenU, n1, ok := readSQLiteVarint(page[cellOff:db.usableSize])
				if !ok || payloadLenU > sqliteMaxPayloadLen {
					return errors.New("invalid sqlite leaf payload size")
				}
				rowidU, n2, ok := readSQLiteVarint(page[cellOff+n1 : db.usableSize])
				if !ok {
					return errors.New("invalid sqlite leaf rowid")
				}
				payloadOff := cellOff + n1 + n2
				payload, err := db.readLeafPayload(page, payloadOff, int(payloadLenU), overflowBuf)
				if err != nil {
					return err
				}
				vals, err = decodeSQLiteRecord(payload, vals[:0])
				if err != nil {
					return err
				}
				if err := fn(int64(rowidU), vals); err != nil {
					return err
				}
			}
			return nil

		default:
			return fmt.Errorf("unsupported sqlite b-tree page type 0x%02x on page %d", pageType, pageNum)
		}
	}
	return walk(rootPage, 0)
}

func (db *sqliteReader) readLeafPayload(page []byte, off, payloadLen int, overflowBuf []byte) ([]byte, error) {
	u := db.usableSize
	x := u - 35
	if payloadLen <= x {
		if off+payloadLen > u {
			return nil, errors.New("sqlite inline payload exceeds page bounds")
		}
		return page[off : off+payloadLen], nil
	}
	m := ((u-12)*32)/255 - 23
	k := m + ((payloadLen - m) % (u - 4))
	local := m
	if k <= x {
		local = k
	}
	if local < 0 || off+local+4 > u {
		return nil, errors.New("sqlite overflow payload header exceeds page bounds")
	}
	out := make([]byte, payloadLen)
	copy(out, page[off:off+local])
	written := local
	next := binary.BigEndian.Uint32(page[off+local : off+local+4])
	maxHops := (payloadLen / (u - 4)) + 2
	seen := make(map[uint32]struct{}, 4)
	for written < payloadLen {
		if next == 0 || maxHops <= 0 {
			return nil, errors.New("truncated sqlite overflow chain")
		}
		if _, dup := seen[next]; dup {
			return nil, errors.New("cycle in sqlite overflow chain")
		}
		seen[next] = struct{}{}
		maxHops--
		if err := db.readPage(next, overflowBuf); err != nil {
			return nil, err
		}
		next = binary.BigEndian.Uint32(overflowBuf[:4])
		take := min(payloadLen-written, u-4)
		copy(out[written:written+take], overflowBuf[4:4+take])
		written += take
	}
	return out, nil
}

func readSQLiteVarint(b []byte) (uint64, int, bool) {
	var v uint64
	for i := 0; i < 9; i++ {
		if i >= len(b) {
			return 0, 0, false
		}
		c := b[i]
		if i == 8 {
			return (v << 8) | uint64(c), 9, true
		}
		v = (v << 7) | uint64(c&0x7f)
		if c&0x80 == 0 {
			return v, i + 1, true
		}
	}
	return 0, 0, false
}

func decodeSQLiteRecord(payload []byte, dst []sqliteValue) ([]sqliteValue, error) {
	hdrLenU, pos, ok := readSQLiteVarint(payload)
	if !ok || hdrLenU < uint64(pos) || hdrLenU > uint64(len(payload)) {
		return nil, errors.New("invalid sqlite record header")
	}
	hdrEnd := int(hdrLenU)
	dataPos := hdrEnd
	for pos < hdrEnd {
		st, n, ok := readSQLiteVarint(payload[pos:hdrEnd])
		if !ok {
			return nil, errors.New("invalid sqlite column serial type")
		}
		pos += n
		var v sqliteValue
		switch {
		case st == 0:
			v.kind = sqliteNull
		case st == 1:
			if dataPos+1 > len(payload) {
				return nil, errors.New("truncated sqlite int8")
			}
			v.kind = sqliteInt
			v.i = int64(int8(payload[dataPos]))
			dataPos++
		case st == 2:
			if dataPos+2 > len(payload) {
				return nil, errors.New("truncated sqlite int16")
			}
			v.kind = sqliteInt
			v.i = int64(int16(binary.BigEndian.Uint16(payload[dataPos : dataPos+2])))
			dataPos += 2
		case st == 3:
			if dataPos+3 > len(payload) {
				return nil, errors.New("truncated sqlite int24")
			}
			u := uint32(payload[dataPos])<<16 | uint32(payload[dataPos+1])<<8 | uint32(payload[dataPos+2])
			if u&0x800000 != 0 {
				u |= 0xff000000
			}
			v.kind = sqliteInt
			v.i = int64(int32(u))
			dataPos += 3
		case st == 4:
			if dataPos+4 > len(payload) {
				return nil, errors.New("truncated sqlite int32")
			}
			v.kind = sqliteInt
			v.i = int64(int32(binary.BigEndian.Uint32(payload[dataPos : dataPos+4])))
			dataPos += 4
		case st == 5:
			if dataPos+6 > len(payload) {
				return nil, errors.New("truncated sqlite int48")
			}
			u := uint64(payload[dataPos])<<40 |
				uint64(payload[dataPos+1])<<32 |
				uint64(payload[dataPos+2])<<24 |
				uint64(payload[dataPos+3])<<16 |
				uint64(payload[dataPos+4])<<8 |
				uint64(payload[dataPos+5])
			if u&0x800000000000 != 0 {
				u |= 0xffff000000000000
			}
			v.kind = sqliteInt
			v.i = int64(u)
			dataPos += 6
		case st == 6:
			if dataPos+8 > len(payload) {
				return nil, errors.New("truncated sqlite int64")
			}
			v.kind = sqliteInt
			v.i = int64(binary.BigEndian.Uint64(payload[dataPos : dataPos+8]))
			dataPos += 8
		case st == 7:
			if dataPos+8 > len(payload) {
				return nil, errors.New("truncated sqlite float64")
			}
			v.kind = sqliteFloat
			v.f = math.Float64frombits(binary.BigEndian.Uint64(payload[dataPos : dataPos+8]))
			dataPos += 8
		case st == 8:
			v.kind = sqliteInt
			v.i = 0
		case st == 9:
			v.kind = sqliteInt
			v.i = 1
		case st >= 12 && st%2 == 0:
			size := (st - 12) / 2
			if size > uint64(len(payload)-dataPos) {
				return nil, errors.New("truncated sqlite blob")
			}
			n := int(size)
			v.kind = sqliteBlob
			v.b = append([]byte(nil), payload[dataPos:dataPos+n]...)
			dataPos += n
		case st >= 13 && st%2 == 1:
			size := (st - 13) / 2
			if size > uint64(len(payload)-dataPos) {
				return nil, errors.New("truncated sqlite text")
			}
			n := int(size)
			v.kind = sqliteText
			v.s = string(payload[dataPos : dataPos+n])
			dataPos += n
		default:
			return nil, fmt.Errorf("unsupported sqlite serial type: %d", st)
		}
		dst = append(dst, v)
	}
	return dst, nil
}
