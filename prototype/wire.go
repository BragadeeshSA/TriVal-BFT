// Messages, blocks and signatures of the two-layer prototype.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

type Dig [32]byte

const (
	tProp   = iota // block of a local group or large block of the global group
	tVote          // first or second vote round
	tVC            // state sent to the next leader
	tNV            // start of a new view
	tLearn         // certified mini-block for non-voting validators
	tItem          // header (or whole mini-block) with local certificate, for the global group
	tAck           // batch of acknowledgements for the global leader
	tReq           // request for a missing item
	tBody          // answer to a request inside a group
	tFinal         // proof that mini-blocks of a group are final
	tAskFin        // request for the latest proof
)

// Hdr identifies a block. BodyH covers the transactions, or the list of references of a large block.
type Hdr struct {
	G, N  uint16
	H     uint32
	P     Dig
	BodyH Dig
	TS    int64 // ns since the start of the run, when the proposal was made
}

func (h *Hdr) enc(b []byte) []byte {
	b = binary.LittleEndian.AppendUint16(b, h.G)
	b = binary.LittleEndian.AppendUint16(b, h.N)
	b = binary.LittleEndian.AppendUint32(b, h.H)
	b = append(b, h.P[:]...)
	b = append(b, h.BodyH[:]...)
	return binary.LittleEndian.AppendUint64(b, uint64(h.TS))
}
func (h *Hdr) dig() Dig { return sha256.Sum256(h.enc(make([]byte, 0, 80))) }

type Sig struct {
	I uint16
	S [64]byte
}

type Msg struct {
	T     uint8
	Ph    uint8 // vote round, or flag
	G     uint16
	V     uint32 // view
	H     uint32
	D     Dig
	Sg    [64]byte // signature of the sender
	Hd    Hdr
	Order []byte
	Cert  []Sig
	Hds   []Hdr
	Sub   [][]byte
	Body  []byte
	Ext   []byte // acknowledgements inside a large block (not covered by the digest)
	pad   int

	from int
	size int
}

func (m *Msg) enc() []byte {
	b := make([]byte, 0, 256+len(m.Body)+len(m.Ext)+66*len(m.Cert))
	b = append(b, m.T, m.Ph)
	b = binary.LittleEndian.AppendUint16(b, m.G)
	b = binary.LittleEndian.AppendUint32(b, m.V)
	b = binary.LittleEndian.AppendUint32(b, m.H)
	b = append(b, m.D[:]...)
	b = append(b, m.Sg[:]...)
	if m.T == tProp || m.T == tLearn || m.T == tItem || m.T == tBody || m.T == tFinal {
		b = m.Hd.enc(b)
	}
	lp := func(x []byte) { b = binary.LittleEndian.AppendUint32(b, uint32(len(x))); b = append(b, x...) }
	lp(m.Order)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(m.Cert)))
	for i := range m.Cert {
		b = binary.LittleEndian.AppendUint16(b, m.Cert[i].I)
		b = append(b, m.Cert[i].S[:]...)
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(m.Hds)))
	for i := range m.Hds {
		b = m.Hds[i].enc(b)
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(m.Sub)))
	for _, x := range m.Sub {
		lp(x)
	}
	lp(m.Body)
	lp(m.Ext)
	if len(b)-len(m.Body)-len(m.Ext) < m.pad { // same sizes as in the simulator, which allows for longer combined signatures
		b = append(b, make([]byte, m.pad-(len(b)-len(m.Body)-len(m.Ext)))...)
	}
	return b
}

var errShort = errors.New("short message")

type rd struct {
	b   []byte
	bad bool
}

func (r *rd) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad = true
		return make([]byte, max(0, min(n, 1<<16)))
	}
	x := r.b[:n]
	r.b = r.b[n:]
	return x
}
func (r *rd) u16() uint16 { return binary.LittleEndian.Uint16(r.take(2)) }
func (r *rd) u32() uint32 { return binary.LittleEndian.Uint32(r.take(4)) }
func (r *rd) hdr() (h Hdr) {
	h.G, h.N, h.H = r.u16(), r.u16(), r.u32()
	copy(h.P[:], r.take(32))
	copy(h.BodyH[:], r.take(32))
	h.TS = int64(binary.LittleEndian.Uint64(r.take(8)))
	return
}
func dec(b []byte) (*Msg, error) {
	r := &rd{b: b}
	m := &Msg{size: len(b)}
	x := r.take(2)
	m.T, m.Ph = x[0], x[1]
	m.G, m.V, m.H = r.u16(), r.u32(), r.u32()
	copy(m.D[:], r.take(32))
	copy(m.Sg[:], r.take(64))
	if m.T == tProp || m.T == tLearn || m.T == tItem || m.T == tBody || m.T == tFinal {
		m.Hd = r.hdr()
	}
	lp := func() []byte { return r.take(int(r.u32())) }
	m.Order = lp()
	for n := int(r.u16()); n > 0 && !r.bad; n-- {
		var s Sig
		s.I = r.u16()
		copy(s.S[:], r.take(64))
		m.Cert = append(m.Cert, s)
	}
	for n := int(r.u16()); n > 0 && !r.bad; n-- {
		m.Hds = append(m.Hds, r.hdr())
	}
	for n := int(r.u16()); n > 0 && !r.bad; n-- {
		m.Sub = append(m.Sub, lp())
	}
	m.Body = lp()
	m.Ext = lp()
	if r.bad {
		return nil, errShort
	}
	return m, nil
}

// ---- signatures ----
type Keys struct {
	pub  []ed25519.PublicKey
	priv ed25519.PrivateKey
}

func keyOf(kind byte, seed int64, i int) ed25519.PrivateKey {
	b := binary.LittleEndian.AppendUint64([]byte{kind}, uint64(seed))
	s := sha256.Sum256(binary.LittleEndian.AppendUint64(b, uint64(i)))
	return ed25519.NewKeyFromSeed(s[:])
}

// what a signature covers: purpose, group, view, height, digest
func stmt(kind byte, g, v, h int, d Dig) []byte {
	b := make([]byte, 0, 48)
	b = append(b, 'T', 'L', kind)
	b = binary.LittleEndian.AppendUint16(b, uint16(g))
	b = binary.LittleEndian.AppendUint32(b, uint32(v))
	b = binary.LittleEndian.AppendUint32(b, uint32(h))
	return append(b, d[:]...)
}

// ---- transactions: public key, signature, then group, account, number and payload ----
func makeBody(g, h, n, txB int, cl []ed25519.PrivateKey, spoil bool) []byte {
	body := make([]byte, n*txB)
	for i := 0; i < n; i++ {
		t := body[i*txB : (i+1)*txB]
		k := cl[(h*n+i)%len(cl)]
		binary.LittleEndian.PutUint16(t[96:], uint16(g))
		binary.LittleEndian.PutUint32(t[98:], uint32(h))
		binary.LittleEndian.PutUint32(t[102:], uint32(i))
		copy(t[:32], k.Public().(ed25519.PublicKey))
		copy(t[32:96], ed25519.Sign(k, t[96:]))
	}
	if spoil { // one transaction that its owner has not signed
		body[(n/2)*txB+110] ^= 1
	}
	return body
}
func bodyOK(body []byte, g, n, txB int) bool {
	if len(body) != n*txB {
		return false
	}
	for i := 0; i < n; i++ {
		t := body[i*txB : (i+1)*txB]
		if int(binary.LittleEndian.Uint16(t[96:])) != g || !ed25519.Verify(ed25519.PublicKey(t[:32]), t[96:], t[32:96]) {
			return false
		}
	}
	return true
}

// ---- references inside a large block ----
type Ref struct {
	G, N uint16
	H    uint32
	D, P Dig
	TS   int64
	Acks []Sig
}

func encRefs(rs []Ref) (body, ext []byte) {
	for i := range rs {
		r := &rs[i]
		body = binary.LittleEndian.AppendUint16(body, r.G)
		body = binary.LittleEndian.AppendUint16(body, r.N)
		body = binary.LittleEndian.AppendUint32(body, r.H)
		body = append(append(body, r.D[:]...), r.P[:]...)
		body = binary.LittleEndian.AppendUint64(body, uint64(r.TS))
		ext = binary.LittleEndian.AppendUint16(ext, uint16(len(r.Acks)))
		for _, a := range r.Acks {
			ext = binary.LittleEndian.AppendUint16(ext, a.I)
			ext = append(ext, a.S[:]...)
		}
	}
	return
}
func decRefs(body, ext []byte) ([]Ref, bool) {
	b, e := &rd{b: body}, &rd{b: ext}
	var rs []Ref
	for len(b.b) > 0 && !b.bad && !e.bad {
		var r Ref
		r.G, r.N, r.H = b.u16(), b.u16(), b.u32()
		copy(r.D[:], b.take(32))
		copy(r.P[:], b.take(32))
		r.TS = int64(binary.LittleEndian.Uint64(b.take(8)))
		if ext != nil {
			for n := int(e.u16()); n > 0 && !e.bad; n-- {
				var s Sig
				s.I = e.u16()
				copy(s.S[:], e.take(64))
				r.Acks = append(r.Acks, s)
			}
		}
		rs = append(rs, r)
	}
	return rs, !b.bad && !e.bad
}
