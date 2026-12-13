package selection

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"hash/crc32"
	"io"
	"math"
)

const (
	magic  = "cr1"
	maxRaw = 64 << 20
)

type wr struct {
	b []byte
	s map[string]uint64
}

func (x *wr) u(v uint64)  { x.b = binary.AppendUvarint(x.b, v) }
func (x *wr) i(v int64)   { x.b = binary.AppendVarint(x.b, v) }
func (x *wr) n(v int)     { x.u(uint64(v)) }
func (x *wr) f(v float64) { x.b = binary.LittleEndian.AppendUint64(x.b, math.Float64bits(v)) }
func (x *wr) o(v bool) {
	if v {
		x.b = append(x.b, 1)
	} else {
		x.b = append(x.b, 0)
	}
}

func (x *wr) t(v string) {
	if k, ok := x.s[v]; ok {
		x.u(k)
		return
	}
	if x.s == nil {
		x.s = map[string]uint64{}
	}
	x.s[v] = uint64(len(x.s) + 1)
	x.u(0)
	x.u(uint64(len(v)))
	x.b = append(x.b, v...)
}

func (x *wr) c(v Cell) {
	x.t(v.KeyID)
	x.t(v.UpstreamModel)
}

type rd struct {
	b []byte
	s []string
	e bool
}

func (x *rd) bad() {
	x.e, x.b = true, nil
}

func (x *rd) u() uint64 {
	v, n := binary.Uvarint(x.b)
	if n <= 0 {
		x.bad()
		return 0
	}
	x.b = x.b[n:]
	return v
}

func (x *rd) i() int64 {
	v, n := binary.Varint(x.b)
	if n <= 0 {
		x.bad()
		return 0
	}
	x.b = x.b[n:]
	return v
}

func (x *rd) n() int {
	v := x.u()
	if v > uint64(len(x.b)) {
		x.bad()
		return 0
	}
	return int(v)
}

func (x *rd) f() float64 {
	if len(x.b) < 8 {
		x.bad()
		return 0
	}
	v := math.Float64frombits(binary.LittleEndian.Uint64(x.b))
	x.b = x.b[8:]
	if math.IsNaN(v) || math.IsInf(v, 0) {
		x.bad()
		return 0
	}
	return v
}

func (x *rd) o() bool {
	if len(x.b) == 0 || x.b[0] > 1 {
		x.bad()
		return false
	}
	v := x.b[0] == 1
	x.b = x.b[1:]
	return v
}

func (x *rd) t() string {
	k := x.u()
	if x.e {
		return ""
	}
	if k > 0 {
		if k > uint64(len(x.s)) {
			x.bad()
			return ""
		}
		return x.s[k-1]
	}
	n := x.n()
	if x.e {
		return ""
	}
	v := string(x.b[:n])
	x.b = x.b[n:]
	x.s = append(x.s, v)
	return v
}

func (x *rd) c() Cell { return Cell{KeyID: x.t(), UpstreamModel: x.t()} }

func seal(head, raw []byte) []byte {
	var z bytes.Buffer
	if w, err := flate.NewWriter(&z, flate.BestSpeed); err == nil {
		_, err = w.Write(raw)
		if e := w.Close(); err != nil || e != nil {
			z.Reset()
		}
	}
	x := wr{b: []byte(magic)}
	x.n(len(head))
	x.b = append(x.b, head...)
	packed := z.Len() > 0 && z.Len() < len(raw)
	x.o(packed)
	if packed {
		x.b = append(x.b, z.Bytes()...)
	} else {
		x.b = append(x.b, raw...)
	}
	return binary.LittleEndian.AppendUint32(x.b, crc32.ChecksumIEEE(x.b))
}

func unseal(b []byte) (head, raw []byte, err error) {
	n := len(b) - 4
	if n < len(magic)+2 || string(b[:len(magic)]) != magic || crc32.ChecksumIEEE(b[:n]) != binary.LittleEndian.Uint32(b[n:]) {
		return nil, nil, ErrState
	}
	x := rd{b: b[len(magic):n]}
	k := x.n()
	if x.e {
		return nil, nil, ErrState
	}
	head, x.b = x.b[:k], x.b[k:]
	packed := x.o()
	if x.e {
		return nil, nil, ErrState
	}
	if !packed {
		return head, x.b, nil
	}
	z := flate.NewReader(bytes.NewReader(x.b))
	raw, err = io.ReadAll(io.LimitReader(z, maxRaw+1))
	if err != nil || len(raw) > maxRaw {
		return nil, nil, ErrState
	}
	return head, raw, z.Close()
}

func (h Header) pack(cursor string) []byte {
	var x wr
	x.t(h.OrganizationID)
	x.t(h.RequestType)
	x.t(h.Function)
	x.n(h.Format)
	x.i(h.Version)
	x.i(h.ComputedAt.UnixMilli())
	x.t(cursor)
	return x.b
}

func unpack(b []byte) (h Header, cursor string, ok bool) {
	x := rd{b: b}
	h.OrganizationID = x.t()
	h.RequestType = x.t()
	h.Function = x.t()
	h.Format = int(x.u())
	h.Version = x.i()
	h.ComputedAt = unixMilli(x.i())
	cursor = x.t()
	return h, cursor, !x.e && len(x.b) == 0
}
