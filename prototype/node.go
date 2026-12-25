// One validator: member of a local group, of the global group, or non-voting.
package main

import (
	"bufio"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"strconv"
	"syscall"
	"time"
)

type Conf struct {
	N, G, K, KG           int
	Mode                  string // strict | certified | audited
	BW, Delay, Jit        float64
	Fan, Txs, TxB         int
	Pipe, GPipe, Win      int
	Trig, AckT            float64
	LTime, Timeout, Retry float64
	Dur                   float64
	Port                  int
	Seed                  int64
	Dir                   string
	T0                    int64
	Byz                   map[string]string // validator -> silent | equiv | collude | badtx | crash
	EqH                   int               // height at which the faulty leader acts
	FailAt                float64
	Attack                string
}
type ordT struct {
	o  []byte
	nd uint8
}
type Item struct {
	hd   Hdr
	v    int
	cert []Sig
	body []byte
}
type gtip struct {
	h int
	d Dig
}
type job struct {
	at time.Time
	fn func()
}
type leftT struct {
	h, vc  int
	since  time.Time
	spread bool
}
type Node struct {
	c       *Conf
	id      int
	k       Keys
	cl      []ed25519.PrivateKey
	t0      time.Time
	net     *Net
	rg      *rand.Rand
	jobs    chan func()
	log     *bufio.Writer
	byz     string
	grp     [][]int
	learn   [][]int
	lf, lq  int
	loc     *Core // own local group
	glo     *Core // own global group
	gmem    *Core // membership of the global group, for checking certificates
	lmem    []*Core
	ords    map[Dig]ordT
	sideOf  map[Dig]int // attack only: half of the honest members that receives a block
	fetches int
	// local side
	fin     int
	finD    Dig
	finAt   time.Time
	rebased int
	gotL    map[Dig]bool
	// global side
	items   map[Dig]*Item
	bad     map[Dig]bool
	byH     map[[2]int][]Dig
	acks    map[Dig]map[int][64]byte
	apend   []byte
	tips    map[Dig][]gtip
	built   []gtip // state after the large block that is being proposed
	ackOK   map[Dig]bool
	lastG   time.Time
	lastFin []*Msg
	gfin    []gtip
	wait    map[Dig]bool
	left    []leftT // per group: next mini-block that is held but not listed yet
	timerG  bool
	twin    int
	badSeen int
}

func (n *Node) sec(s float64) time.Duration { return time.Duration(s * 1e9) }
func (n *Node) now() float64                { return time.Since(n.t0).Seconds() }
func (n *Node) after(s float64, fn func())  { time.AfterFunc(n.sec(s), func() { n.jobs <- fn }) }
func (n *Node) logf(f string, a ...any)     { fmt.Fprintf(n.log, f+"\n", a...) }

func (n *Node) finOf(c *Core) int {
	if c.g == n.c.G {
		return c.dh
	}
	return n.fin
}
func (n *Node) finDig(c *Core) Dig {
	if c.g == n.c.G {
		return c.dec[c.dh]
	}
	return n.finD
}

func newNode(c *Conf, id int) *Node {
	n := &Node{c: c, id: id, t0: time.Unix(0, c.T0), rg: rand.New(rand.NewSource(c.Seed*1000 + int64(id))), jobs: make(chan func(), 4096), ords: map[Dig]ordT{}, sideOf: map[Dig]int{},
		gotL: map[Dig]bool{}, items: map[Dig]*Item{}, bad: map[Dig]bool{}, byH: map[[2]int][]Dig{}, acks: map[Dig]map[int][64]byte{}, tips: map[Dig][]gtip{}, ackOK: map[Dig]bool{}, wait: map[Dig]bool{}}
	n.lastG, n.finAt = n.t0, n.t0
	f, err := os.Create(fmt.Sprintf("%s/%d.log", c.Dir, id))
	if err != nil {
		panic(err)
	}
	n.log = bufio.NewWriter(f)
	n.byz = c.Byz[strconv.Itoa(id)]
	n.k.priv = keyOf('n', c.Seed, id)
	for i := 0; i < c.N; i++ {
		n.k.pub = append(n.k.pub, keyOf('n', c.Seed, i).Public().(ed25519.PublicKey))
	}
	for i := 0; i < 64; i++ {
		n.cl = append(n.cl, keyOf('c', c.Seed, i))
	}
	p := rand.New(rand.NewSource(c.Seed)).Perm(c.N) // the random draw of the groups
	for g := 0; g < c.G; g++ {
		n.grp = append(n.grp, p[g*c.K:(g+1)*c.K])
	}
	n.grp = append(n.grp, p[c.G*c.K:c.G*c.K+c.KG])
	n.learn = make([][]int, c.G)
	for i, v := range p[c.G*c.K+c.KG:] {
		n.learn[i%c.G] = append(n.learn[i%c.G], v)
	}
	n.lf, n.lq = (c.K-1)/2, (c.K-1)/2+1
	if c.Mode == "strict" {
		n.lf = (c.K - 1) / 3
		n.lq = c.K - n.lf
	}
	h := (c.KG - 1) / 3
	for g := 0; g < c.G; g++ {
		x := newCore(n, g, n.grp[g], n.lf, n.lq, c.Pipe)
		n.lmem = append(n.lmem, x)
		if x.me >= 0 {
			n.loc = x
			x.check = func(b *Blk, d Dig) int8 {
				if bodyOK(b.body, x.g, int(b.hd.N), c.TxB) {
					return 1
				}
				n.badSeen++
				return -1
			}
			x.onDecide = n.localDecide
			x.mayWait = func() bool { return x.dh-n.fin >= c.Win-1 }
			x.fill = n.fillLocal
			x.onNewView = func() {}
		}
	}
	n.gmem = newCore(n, c.G, n.grp[c.G], h, 2*h+1, c.GPipe)
	n.gfin = make([]gtip, c.G)
	n.lastFin = make([]*Msg, c.G)
	n.left = make([]leftT, c.G)
	n.tips[Dig{}] = make([]gtip, c.G)
	if x := n.gmem; x.me >= 0 {
		n.glo = x
		x.check, x.onDecide, x.fill = n.checkLarge, n.globalDecide, n.fillLarge
		x.mayWait = func() bool {
			if x.dh < x.accTop {
				return false
			}
			for g := range n.gfin {
				for _, d := range n.byH[[2]int{g, n.gfin[g].h + 1}] {
					if n.items[d].hd.P == n.gfin[g].d {
						return false
					}
				}
			}
			return true
		}
		x.onNewView = n.reAck
		x.onBuilt = func(d Dig) { n.tips[d] = n.built }
	}
	n.net = newNet(c, id)
	return n
}

// ---- local group ----
func (n *Node) fillLocal(h int, p Dig) *Blk {
	if h-1-n.fin >= n.c.Win {
		return nil
	}
	body := makeBody(n.loc.g, h, n.c.Txs, n.c.TxB, n.cl, n.byz == "badtx" && h == n.c.EqH)
	return &Blk{hd: Hdr{N: uint16(n.c.Txs), BodyH: sha256.Sum256(body)}, body: body}
}

// equivocate: the faulty leader sends two different blocks for the same height, then stops
func (n *Node) equivocate(c *Core, a *Blk) {
	b := &Blk{hd: a.hd}
	b.body = makeBody(c.g, 1<<20+int(a.hd.H), n.c.Txs, n.c.TxB, n.cl, false)
	b.hd.BodyH = sha256.Sum256(b.body)
	n.sideOf[a.hd.dig()], n.sideOf[b.hd.dig()] = 0, 1
	hon := 0
	for i, to := range c.mem {
		if i == c.me {
			continue
		}
		x := []*Blk{a, b}
		if n.c.Byz[strconv.Itoa(to)] != "collude" {
			x = x[hon%2 : hon%2+1]
			hon++
		}
		for _, y := range x {
			var o []byte
			for j := range c.mem {
				if j != i {
					o = append(o, byte(j))
				}
			}
			m := &Msg{T: tProp, Ph: uint8(n.sideOf[y.hd.dig()]), G: uint16(c.g), V: uint32(c.view), H: y.hd.H, D: y.hd.dig(), Hd: y.hd, Order: append(o, byte(i)), Body: y.body, pad: 300}
			copy(m.Sg[:], ed25519.Sign(n.k.priv, propStmt(m)))
			n.net.send(to, m.enc())
		}
	}
	for _, y := range []*Blk{a, b} {
		c.vote(1, int(y.hd.H), y.hd.dig())
		c.vote(2, int(y.hd.H), y.hd.dig())
	}
	n.logf(`{"e":"equivocate","g":%d,"h":%d,"t":%.4f}`, c.g, a.hd.H, n.now())
	n.byz = "silent"
}

func (n *Node) item(h int, d Dig, cert []Sig) *Msg {
	if n.c.Attack == "equiv" && h == n.c.EqH {
		n.logf(`{"e":"dec","g":%d,"h":%d,"d":"%x","t":%.4f}`, n.loc.g, h, d[:6], n.now())
	}
	b := n.loc.blk[d]
	m := &Msg{T: tItem, G: uint16(n.loc.g), V: uint32(n.loc.quo[h].v), D: d, Hd: b.hd, Cert: cert, pad: 300}
	if n.c.Mode == "audited" {
		m.Body = b.body
	}
	return m
}
func (n *Node) localDecide(h int, d Dig, cert []Sig) {
	c, K := n.loc, n.c.K
	gl := n.grp[n.c.G]
	m := n.item(h, d, cert)
	o, ok := n.ords[d]
	inner := (K - 1 + n.c.Fan - 1) / n.c.Fan
	r := -1
	if ok {
		r = rank(o.o, c.me)
	}
	if n.c.Mode != "audited" {
		b := m.enc()
		for j := c.me; j < len(gl); j += K {
			n.net.send(gl[j], b)
		}
	} else if R := max(1, min(K-inner-int(o.nd), len(gl))); r >= inner && r-inner < R {
		m.Ph, m.H = uint8(R), uint32(r-inner+1)
		n.net.send(gl[(c.g*31+h*17+r-inner)%len(gl)], m.enc())
	}
	if L := n.learn[c.g]; len(L) > 0 && r >= 0 { // leaves serve the non-voting validators
		pos := K - 1 - int(o.nd) - r
		if pos >= 0 && pos < K-inner {
			n.toLearners(&Msg{T: tLearn, G: uint16(c.g), V: uint32(c.quo[h].v), D: d, Hd: c.blk[d].hd, Cert: cert, Body: c.blk[d].body}, pos)
		}
	}
	n.after(2*n.c.LTime, func() { n.chase(h, d, cert) })
}

// chase: a block that does not become final is sent to every global member
func (n *Node) chase(h int, d Dig, cert []Sig) {
	if n.fin >= h || n.loc.dec[h] != d {
		return
	}
	if time.Since(n.finAt) > n.sec(2*n.c.LTime) && h == n.fin+1 {
		m := n.item(h, d, cert)
		b := m.enc()
		for _, to := range n.grp[n.c.G] {
			n.net.send(to, b)
		}
		n.askFinal(n.loc)
	}
	n.after(2*n.c.LTime, func() { n.chase(h, d, cert) })
}
func (n *Node) toLearners(m *Msg, pos int) {
	L := n.learn[m.G]
	for x := pos * n.c.Fan; x < pos*n.c.Fan+n.c.Fan && x < len(L); x++ {
		m.H = uint32(x)
		n.net.send(L[x], m.enc())
	}
}
func (n *Node) onLearn(m *Msg) {
	if n.gotL[m.D] || m.Hd.dig() != m.D || sha256.Sum256(m.Body) != m.Hd.BodyH {
		return
	}
	n.gotL[m.D] = true
	inner := (n.c.K - 1 + n.c.Fan - 1) / n.c.Fan
	n.toLearners(m, n.c.K-inner+int(m.H))
	g := n.lmem[m.G]
	ok := g.certOK('2', int(m.G), int(m.V), int(m.Hd.H), m.D, m.Cert, n.lq) && bodyOK(m.Body, int(m.G), int(m.Hd.N), n.c.TxB)
	n.logf(`{"e":"learn","g":%d,"h":%d,"ok":%v,"t":%.4f}`, m.G, m.Hd.H, ok, n.now())
}
func (n *Node) askFinal(c *Core) {
	if c.g == n.c.G {
		return
	}
	gl := n.grp[n.c.G]
	for k := 0; k < 2; k++ {
		n.net.send(gl[n.rg.Intn(len(gl))], (&Msg{T: tAskFin, G: uint16(c.g), pad: 100}).enc())
	}
}

// a proof that mini-blocks are final: header of the large block, its references and 2h+1 votes
func (n *Node) onFinal(m *Msg) {
	if n.loc == nil {
		return
	}
	rs, ok := decRefs(m.Body, nil)
	c, new := n.loc, false
	for _, r := range rs {
		new = new || int(r.G) == c.g && int(r.H) > n.fin
	}
	if !ok || !new || m.Hd.dig() != m.D || sha256.Sum256(m.Body) != m.Hd.BodyH || !n.gmem.certOK('2', n.c.G, int(m.V), int(m.Hd.H), m.D, m.Cert, n.gmem.q) {
		return
	}
	n.finAt = time.Now()
	if r := int(m.Ph); r < 255 { // the proof travels down the relay tree of the group
		if c.isLead() {
			r = 0
		}
		for x := r*n.c.Fan + 1; x <= r*n.c.Fan+n.c.Fan && x < len(c.mem) && x < 255; x++ {
			w := *m
			w.Ph = uint8(x)
			n.net.send(c.mem[(c.lead()+x)%len(c.mem)], w.enc())
		}
	}
	for _, r := range rs {
		h := int(r.H)
		if int(r.G) != c.g || h <= n.fin {
			continue
		}
		n.fin, n.finD = h, r.D
		n.logf(`{"e":"fin","g":%d,"h":%d,"d":"%x","t":%.4f}`, c.g, h, r.D[:6], n.now())
		if c.dh >= h {
			if c.dec[h] != r.D {
				n.rebased++
				n.logf(`{"e":"rebase","g":%d,"h":%d,"t":%.4f}`, c.g, h, n.now())
				c.rebase(h, r.D)
			}
			continue
		}
		clash := false
		if d, ok := c.acc[h]; ok && d != r.D {
			clash = true
		}
		c.dec[h-1], c.dec[h], c.dh = r.P, r.D, h
		c.accTop = max(c.accTop, h)
		c.prog = time.Now()
		if c.blk[r.D] == nil {
			c.ask(r.D, nil)
		}
		if clash {
			c.rebase(h, r.D)
		}
	}
	c.progress()
}

// ---- global group ----
func (n *Node) onItem(m *Msg) {
	if n.glo == nil || int(m.G) >= n.c.G || n.items[m.D] != nil || n.bad[m.D] || m.Hd.dig() != m.D || int(m.Hd.G) != int(m.G) {
		return
	}
	g, h := int(m.G), int(m.Hd.H)
	gl := n.grp[n.c.G]
	if i, ok := n.glo.idx[m.from]; ok && m.Ph == 254 && n.c.Mode == "audited" { // announced by another global member: ask for the whole mini-block
		if !n.wait[m.D] {
			n.wait[m.D] = true
			n.fetch(Ref{D: m.D, Acks: []Sig{{I: uint16(i)}}})
		}
		return
	}
	if n.c.Mode == "audited" {
		if sha256.Sum256(m.Body) != m.Hd.BodyH {
			return
		}
		if m.H > 0 { // relay before checking, as in the local groups
			R, x := int(m.Ph), int(m.H)-1
			for y := R + x*n.c.Fan; y < R+(x+1)*n.c.Fan && y < len(gl); y++ {
				w := *m
				w.H = uint32(y + 1)
				n.net.send(gl[(g*31+h*17+y)%len(gl)], w.enc())
			}
		}
	}
	if !n.lmem[g].certOK('2', g, int(m.V), h, m.D, m.Cert, n.lq) {
		return
	}
	if n.c.Mode == "audited" && !bodyOK(m.Body, g, int(m.Hd.N), n.c.TxB) {
		n.bad[m.D] = true
		n.logf(`{"e":"rejected","g":%d,"h":%d,"t":%.4f}`, g, h, n.now())
		return
	}
	n.items[m.D] = &Item{m.Hd, int(m.V), m.Cert, m.Body}
	k := [2]int{g, h}
	n.byH[k] = append(n.byH[k], m.D)
	if len(n.byH[k]) == 2 {
		n.twin++
		n.logf(`{"e":"twin","g":%d,"h":%d,"t":%.4f}`, g, h, n.now())
	}
	n.ack(m.D)
	if h > 1 && n.items[m.Hd.P] == nil {
		n.after(n.c.LTime/4, func() { n.missing(m) })
	}
	n.glo.accept()
	n.glo.propose()
}

// missing: a member that holds a mini-block but not its predecessor asks a signer of the local certificate for it
func (n *Node) missing(m *Msg) {
	if n.items[m.Hd.P] != nil || n.bad[m.Hd.P] || n.gfin[m.G].h >= int(m.Hd.H)-1 {
		return
	}
	s := m.Cert[n.rg.Intn(len(m.Cert))]
	n.fetches++
	n.net.send(n.grp[m.G][s.I], (&Msg{T: tReq, G: m.G, Ph: 2, H: m.Hd.H - 1, D: m.Hd.P, pad: 100}).enc())
	n.after(n.c.LTime/4, func() { n.missing(m) })
}
func (n *Node) ack(d Dig) {
	it := n.items[d]
	var s [64]byte
	copy(s[:], ed25519.Sign(n.k.priv, stmt('A', int(it.hd.G), 0, int(it.hd.H), d)))
	if n.glo.isLead() {
		n.addAck(d, n.glo.me, s)
		return
	}
	if len(n.apend) == 0 {
		n.after(n.c.AckT, n.flush)
	}
	e := make([]byte, 0, 130)
	e = append(append(e, d[:]...), s[:]...)
	e = binary.LittleEndian.AppendUint16(e, it.hd.G)
	e = binary.LittleEndian.AppendUint32(e, it.hd.H)
	n.apend = append(n.apend, append(e, make([]byte, 130-len(e))...)...)
}
func (n *Node) flush() {
	if len(n.apend) > 0 {
		n.net.send(n.glo.mem[n.glo.lead()], (&Msg{T: tAck, Body: n.apend, pad: 164}).enc())
		n.apend = nil
	}
}
func (n *Node) need() int {
	if n.c.Mode == "audited" {
		return n.glo.q
	}
	return n.glo.f + 1
}
func (n *Node) addAck(d Dig, i int, s [64]byte) {
	if n.acks[d] == nil {
		n.acks[d] = map[int][64]byte{}
	}
	n.acks[d][i] = s
}
func (n *Node) onAck(m *Msg) {
	if n.glo == nil {
		return
	}
	i, ok := n.glo.idx[m.from]
	if !ok {
		return
	}
	for b := m.Body; len(b) >= 130; b = b[130:] {
		var d Dig
		var s [64]byte
		copy(d[:], b)
		copy(s[:], b[32:])
		if len(n.acks[d]) >= n.need() || !ed25519.Verify(n.k.pub[m.from], stmt('A', int(binary.LittleEndian.Uint16(b[96:])), 0, int(binary.LittleEndian.Uint32(b[98:])), d), s[:]) {
			continue
		}
		n.addAck(d, i, s)
		if len(n.acks[d]) == n.need() && n.items[d] == nil { // the leader asks a member that holds the item
			n.fetch(Ref{D: d, Acks: []Sig{{uint16(i), s}}})
		}
	}
	n.glo.propose()
}

// after a change of the leader, acknowledgements that no large block covers yet are repeated
func (n *Node) reAck() {
	n.apend = nil
	for d, it := range n.items {
		if int(it.hd.H) > n.gfin[it.hd.G].h {
			n.ack(d)
		}
	}
}

// leftOut: a global member that holds the next mini-block of a group announces it to all others if it is not listed
// after half the time limit, and asks for a new leader after the full limit. No group can be left out for good.
func (n *Node) leftOut() {
	c := n.glo
	for g := range n.left {
		l, t := &n.left[g], n.gfin[g]
		var it *Item
		for _, d := range n.byH[[2]int{g, t.h + 1}] {
			if n.items[d].hd.P == t.d {
				it = n.items[d]
			}
		}
		if it == nil || l.h != t.h+1 || l.vc != c.vcDone || c.inVC {
			*l = leftT{h: t.h + 1, vc: c.vcDone, since: time.Now()}
			continue
		}
		el := time.Since(l.since)
		if el > n.sec(n.c.LTime/2) && !l.spread {
			l.spread = true
			c.all(&Msg{T: tItem, Ph: 254, G: it.hd.G, V: uint32(it.v), D: it.hd.dig(), Hd: it.hd, Cert: it.cert, pad: 300}) // header only
		}
		if el > n.sec(n.c.LTime*1.5) {
			n.logf(`{"e":"leftout","g":%d,"h":%d,"t":%.4f}`, g, t.h+1, n.now())
			c.startVC(max(c.view, c.want) + 1)
			return
		}
	}
}
func (n *Node) next(g int, t gtip) *Item {
	if n.byz == "starve" && g == 0 && t.h >= n.c.EqH { // a faulty global leader leaves out one group
		return nil
	}
	for _, d := range n.byH[[2]int{g, t.h + 1}] {
		if n.items[d].hd.P == t.d && len(n.acks[d]) >= n.need() {
			return n.items[d]
		}
	}
	return nil
}
func (n *Node) fillLarge(h int, p Dig) *Blk {
	t := append([]gtip{}, n.tips[p]...)
	if len(t) == 0 {
		return nil
	}
	cnt := 0
	for g := range t {
		if n.next(g, t[g]) != nil {
			cnt++
		}
	}
	need := int(math.Ceil(n.c.Trig * float64(n.c.G)))
	if cnt == 0 || cnt < need && time.Since(n.lastG) < n.sec(n.c.Timeout) {
		if cnt > 0 && !n.timerG {
			n.timerG = true
			n.after(n.c.Timeout/4, func() { n.timerG = false; n.glo.propose() })
		}
		return nil
	}
	var rs []Ref
	for g := range t {
		for it := n.next(g, t[g]); it != nil; it = n.next(g, t[g]) {
			d := it.hd.dig()
			r := Ref{G: it.hd.G, N: it.hd.N, H: it.hd.H, D: d, P: it.hd.P, TS: it.hd.TS}
			for i, s := range n.acks[d] {
				if len(r.Acks) <= n.glo.f {
					r.Acks = append(r.Acks, Sig{uint16(i), s})
				}
			}
			rs = append(rs, r)
			t[g] = gtip{int(it.hd.H), d}
		}
	}
	body, ext := encRefs(rs)
	b := &Blk{hd: Hdr{N: uint16(len(rs)), BodyH: sha256.Sum256(body)}, body: body, ext: ext}
	n.built = t
	return b
}
func (n *Node) checkLarge(b *Blk, d Dig) int8 {
	t0, ok := n.tips[b.hd.P]
	if !ok {
		return 0
	}
	rs, ok := decRefs(b.body, b.ext)
	if !ok || len(rs) == 0 {
		return -1
	}
	t := append([]gtip{}, t0...)
	miss := []Ref{}
	for _, r := range rs {
		if int(r.G) >= n.c.G || int(r.H) != t[r.G].h+1 || r.P != t[r.G].d { // direct successors only
			return -1
		}
		t[r.G] = gtip{int(r.H), r.D}
		if !n.ackOK[r.D] {
			if len(r.Acks) <= n.glo.f || !n.glo.certOK('A', int(r.G), 0, int(r.H), r.D, r.Acks, n.glo.f+1) {
				return -1
			}
			n.ackOK[r.D] = true
		}
		if it := n.items[r.D]; it == nil {
			if n.bad[r.D] {
				return -1
			}
			miss = append(miss, r)
		} else if it.hd.P != r.P || it.hd.H != r.H || it.hd.TS != r.TS || it.hd.N != r.N {
			return -1
		}
	}
	if len(miss) > 0 {
		for _, r := range miss {
			if !n.wait[r.D] {
				n.wait[r.D] = true
				r := r
				n.after(2*n.c.Delay, func() { n.fetch(r) })
			}
		}
		return 0
	}
	n.tips[d] = t
	return 1
}
func (n *Node) fetch(r Ref) {
	if n.items[r.D] != nil || n.bad[r.D] {
		return
	}
	if a := r.Acks[n.rg.Intn(len(r.Acks))]; int(a.I) != n.glo.me {
		n.fetches++
		n.net.send(n.glo.mem[a.I], (&Msg{T: tReq, G: uint16(n.c.G), Ph: 1, D: r.D, pad: 100}).enc())
	}
	n.after(n.c.Retry, func() { n.fetch(r) })
}
func (n *Node) onReq(m *Msg) {
	if m.Ph == 1 {
		if it := n.items[m.D]; it != nil {
			n.net.send(m.from, (&Msg{T: tItem, G: it.hd.G, V: uint32(it.v), D: m.D, Hd: it.hd, Cert: it.cert, Body: it.body, pad: 300}).enc())
		}
		return
	}
	if m.Ph == 2 {
		if c, h := n.loc, int(m.H); c != nil && c.g == int(m.G) && h <= c.dh && c.dec[h] == m.D && c.quo[h].d == m.D && c.blk[m.D] != nil {
			n.net.send(m.from, n.item(h, m.D, c.cert(c.quo[h])).enc())
		}
		return
	}
	c := n.loc
	if int(m.G) == n.c.G {
		c = n.glo
	}
	if c == nil || c.g != int(m.G) {
		return
	}
	if b := c.blk[m.D]; b != nil {
		n.net.send(m.from, (&Msg{T: tBody, G: m.G, D: m.D, Hd: b.hd, Body: b.body, Ext: b.ext, pad: 300}).enc())
	}
}
func (n *Node) globalDecide(k int, d Dig, cert []Sig) {
	n.lastG = time.Now()
	b := n.glo.blk[d]
	rs, _ := decRefs(b.body, b.ext)
	fm := &Msg{T: tFinal, G: uint16(n.c.G), V: uint32(n.glo.quo[k].v), D: d, Hd: b.hd, Cert: cert, Body: b.body}
	type R struct {
		G, H, N int
		D       string
		TS      float64
	}
	var L []R
	mine := map[int]bool{}
	for _, r := range rs {
		n.gfin[r.G] = gtip{int(r.H), r.D}
		n.lastFin[r.G] = fm
		mine[int(r.G)] = true
		L = append(L, R{int(r.G), int(r.H), int(r.N), fmt.Sprintf("%x", r.D[:6]), float64(r.TS) / 1e9})
	}
	j, _ := json.Marshal(L)
	n.logf(`{"e":"large","k":%d,"d":"%x","t":%.4f,"refs":%s}`, k, d[:6], n.now(), j)
	if g := n.glo.me; mine[g] { // one member per group reports to its leader
		n.net.send(n.grp[g][n.c.leadHint(n, g)], fm.enc())
	}
}

// leadHint: the leader that certified the latest block of the group
func (c *Conf) leadHint(n *Node, g int) int {
	if it := n.items[n.gfin[g].d]; it != nil {
		return it.v % c.K
	}
	return 0
}

func (n *Node) handle(m *Msg) {
	if n.loc != nil {
		if i, ok := n.loc.idx[m.from]; ok {
			n.loc.lastSeen[i] = time.Now()
		}
	}
	if n.glo != nil {
		if i, ok := n.glo.idx[m.from]; ok {
			n.glo.lastSeen[i] = time.Now()
		}
	}
	c := n.loc
	if int(m.G) == n.c.G {
		c = n.glo
	}
	switch m.T {
	case tProp, tVote, tVC, tNV, tBody:
		if c == nil || c.g != int(m.G) {
			return
		}
		switch m.T {
		case tProp:
			c.onProp(m)
		case tVote:
			c.onVote(m)
		case tVC:
			if i, ok := c.idx[m.from]; ok {
				c.onVC(m, i)
			}
		case tNV:
			c.onNV(m)
		case tBody:
			c.onBody(m)
		}
	case tLearn:
		n.onLearn(m)
	case tItem:
		n.onItem(m)
	case tAck:
		n.onAck(m)
	case tReq:
		n.onReq(m)
	case tFinal:
		n.onFinal(m)
	case tAskFin:
		if n.glo != nil && int(m.G) < n.c.G && n.lastFin[m.G] != nil {
			w := *n.lastFin[m.G]
			w.Ph = 255 // for the asking member only
			n.net.send(m.from, w.enc())
		}
	}
}

func (n *Node) run() {
	time.Sleep(time.Until(n.t0))
	end := time.After(n.sec(n.c.Dur))
	tk := time.NewTicker(50 * time.Millisecond)
	var busy time.Duration
	if n.byz != "silent" {
		if n.loc != nil {
			n.loc.propose()
		}
	}
	dead := func() bool { return n.byz == "silent" || n.byz == "crash" && n.now() >= n.c.FailAt }
	for {
		var fn func()
		select {
		case <-end:
			var ru syscall.Rusage
			syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
			cpu := float64(ru.Utime.Nano()+ru.Stime.Nano()) / 1e9
			role := "rest"
			dh, v := 0, 0
			if n.loc != nil {
				role, dh, v = "local", n.loc.dh, n.loc.view
			} else if n.glo != nil {
				role, dh, v = "global", n.glo.dh, n.glo.view
			}
			n.logf(`{"e":"end","role":"%s","dh":%d,"fin":%d,"view":%d,"cpu":%.3f,"busy":%.3f,"sentMB":%.3f,"msgs":%d,"fetches":%d,"rebased":%d,"twin":%d,"lagms":%.1f,"byz":"%s"}`,
				role, dh, n.fin, v, cpu, busy.Seconds(), float64(n.net.sentB)/1e6, n.net.sentN, n.fetches, n.rebased, n.twin, float64(n.net.late.Microseconds())/1e3, n.byz)
			n.log.Flush()
			return
		case m := <-n.net.Out:
			fn = func() { n.handle(m) }
		case fn = <-n.jobs:
		case <-tk.C:
			fn = func() {
				if n.loc != nil {
					n.loc.tick()
				}
				if n.glo != nil {
					n.glo.tick()
					n.leftOut()
				}
			}
		}
		if dead() {
			if n.byz == "crash" {
				n.net.dead.Store(true)
			}
			continue
		}
		t := time.Now()
		fn()
		busy += time.Since(t)
	}
}

func main() {
	if os.Args[1] == "-perm" { // prints the draw of the groups
		seed, _ := strconv.Atoi(os.Args[2])
		k, _ := strconv.Atoi(os.Args[3])
		b, _ := json.Marshal(rand.New(rand.NewSource(int64(seed))).Perm(k))
		fmt.Println(string(b))
		return
	}
	b, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	var c Conf
	if err := json.Unmarshal(b, &c); err != nil {
		panic(err)
	}
	id, _ := strconv.Atoi(os.Args[2])
	newNode(&c, id).run()
}
