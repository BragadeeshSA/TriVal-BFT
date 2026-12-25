// Consensus of one group: a leader proposes a chain of blocks, several in flight; members vote in two rounds.
// The same code serves the local groups and the global group. They differ in the quorum and in the check of a block.
package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"strconv"
	"time"
)

type vk struct {
	ph uint8
	v  int
	h  int
	d  Dig
}
type Blk struct {
	hd   Hdr
	body []byte
	ext  []byte
	ok   int8 // 0 unchecked, 1 valid, -1 invalid
}
type Tip struct {
	v, h int
	d    Dig
	cert []Sig
}
type Core struct {
	n         *Node
	g         int
	mem       []int
	idx       map[int]int
	me        int
	f, q      int
	pipe      int
	view      int
	inVC      bool // waiting for a new view
	want      int  // view asked for
	blk       map[Dig]*Blk
	hdr       map[Dig]Hdr
	pend      map[int]*Msg // proposals of this view that wait for their predecessor
	acc       map[int]Dig  // accepted chain of this view
	accTop    int
	must      map[int]Dig // blocks that the new view has to repeat
	dec       map[int]Dig
	dh        int // last decided height
	votes     map[vk]map[int][64]byte
	first     map[[4]int]Dig // first vote of a member per round, view and height: shows double voting
	prepd     map[int]bool
	quo       map[int]vk // height -> commit quorum
	tip       Tip
	lastVote  []int
	lastSeen  []time.Time
	prog      time.Time
	tries     int
	vcs       map[int]map[int]*Msg
	future    []*Msg
	check     func(b *Blk, d Dig) int8 // 1 valid, -1 invalid, 0 wait
	onDecide  func(h int, d Dig, cert []Sig)
	mayWait   func() bool                  // no progress is expected at the moment
	fill      func(h int, parent Dig) *Blk // next block of the leader, nil if there is none
	onNewView func()
	onBuilt   func(d Dig)
	asked     map[Dig]time.Time
	repeat    []Dig // blocks that the new leader still has to repeat
	vcDone    int
	replaced  map[int]bool // former leaders: they move to the leaves of the relay tree
	equivSeen int
}

func newCore(n *Node, g int, mem []int, f, q, pipe int) *Core {
	c := &Core{n: n, g: g, mem: mem, f: f, q: q, pipe: pipe, idx: map[int]int{}, me: -1, blk: map[Dig]*Blk{}, hdr: map[Dig]Hdr{}, dec: map[int]Dig{0: {}},
		votes: map[vk]map[int][64]byte{}, first: map[[4]int]Dig{}, quo: map[int]vk{}, lastVote: make([]int, len(mem)), lastSeen: make([]time.Time, len(mem)),
		vcs: map[int]map[int]*Msg{}, replaced: map[int]bool{}, asked: map[Dig]time.Time{}, prog: n.t0}
	for i, m := range mem {
		c.idx[m] = i
		if m == n.id {
			c.me = i
		}
	}
	c.reset()
	return c
}
func (c *Core) reset() {
	c.pend, c.acc, c.must, c.prepd, c.accTop, c.repeat = map[int]*Msg{}, map[int]Dig{}, map[int]Dig{}, map[int]bool{}, c.dh, nil
}
func (c *Core) lead() int    { return c.view % len(c.mem) }
func (c *Core) isLead() bool { return !c.inVC && c.lead() == c.me }
func (c *Core) all(m *Msg)   { b := m.enc(); c.allB(b) }
func (c *Core) allB(b []byte) {
	for i, to := range c.mem {
		if i != c.me {
			c.n.net.send(to, b)
		}
	}
}
func (c *Core) chain(h int) (Dig, bool) {
	if h <= c.dh {
		d, ok := c.dec[h]
		return d, ok
	}
	d, ok := c.acc[h]
	return d, ok
}

// lead: propose while fewer than pipe blocks are open
func (c *Core) propose() {
	for c.isLead() && len(c.repeat) > 0 {
		b := c.blk[c.repeat[0]]
		if b == nil {
			c.ask(c.repeat[0], nil)
			return
		}
		c.repeat = c.repeat[1:]
		c.sendProp(b)
	}
	for c.isLead() && c.accTop-c.dh < c.pipe {
		p, ok := c.chain(c.accTop)
		if !ok {
			return
		}
		b := c.fill(c.accTop+1, p)
		if b == nil {
			return
		}
		b.hd.G, b.hd.H, b.hd.P = uint16(c.g), uint32(c.accTop+1), p
		b.hd.TS = int64(time.Since(c.n.t0))
		if c.n.byz == "equiv" && c.accTop+1 == c.n.c.EqH && c.g < c.n.c.G {
			c.n.equivocate(c, b)
			return
		}
		b.ok = 1
		if c.onBuilt != nil {
			c.onBuilt(b.hd.dig())
		}
		c.sendProp(b)
	}
}
func (c *Core) sendProp(b *Blk) {
	d := b.hd.dig()
	c.blk[d], c.hdr[d] = b, b.hd
	h := int(b.hd.H)
	o, nd := c.order(h)
	m := &Msg{T: tProp, Ph: nd, G: uint16(c.g), V: uint32(c.view), H: b.hd.H, D: d, Hd: b.hd, Order: o, Body: b.body, Ext: b.ext, pad: 300}
	c.n.ords[d] = ordT{o, nd}
	copy(m.Sg[:], ed25519.Sign(c.n.k.priv, propStmt(m)))
	c.relay(m, m.enc(), 0)
	if h > c.dh {
		c.acc[h] = d
		c.accTop = max(c.accTop, h)
	}
	c.vote(1, h, d)
	if h <= c.dh {
		c.vote(2, h, d)
	}
	c.progress()
}
func propStmt(m *Msg) []byte {
	x := sha256.Sum256(append(append([]byte{m.Ph}, m.D[:]...), m.Order...))
	return stmt('P', int(m.G), int(m.V), int(m.H), x)
}

// order: members that stopped voting move to the leaves of the relay tree
func (c *Core) order(h int) ([]byte, uint8) {
	n := len(c.mem)
	var o, late []byte
	for k := 0; k < n; k++ {
		i := (c.lead() + k) % n
		if k > 0 && (c.replaced[i] || h > c.pipe+3 && c.lastVote[i] < h-c.pipe-3) {
			late = append(late, byte(i))
		} else {
			o = append(o, byte(i))
		}
	}
	return append(o, late...), uint8(len(late))
}
func rank(o []byte, i int) int {
	for r, x := range o {
		if int(x) == i {
			return r
		}
	}
	return -1
}

// relay passes a block to the children of rank r. If a child has been silent, its children are served as well.
func (c *Core) relay(m *Msg, b []byte, r int) {
	F := c.n.c.Fan
	for x := r*F + 1; x <= r*F+F && x < len(m.Order); x++ {
		i := int(m.Order[x])
		c.n.net.send(c.mem[i], b)
		if x*F+1 < len(m.Order) && time.Since(c.n.t0) > c.n.sec(c.n.c.LTime) && time.Since(c.lastSeen[i]) > c.n.sec(c.n.c.LTime) {
			x := x
			c.n.after(4*c.n.c.Delay, func() { c.relay(m, b, x) })
		}
	}
}

func (c *Core) onProp(m *Msg) {
	v, h := int(m.V), int(m.H)
	if v > c.view || v == c.view && c.inVC && c.want == v {
		if v <= c.view+len(c.mem) {
			c.future = append(c.future, m)
		}
		return
	}
	if v < c.view || c.inVC || len(m.Order) != len(c.mem) {
		return
	}
	if m.Hd.dig() != m.D || int(m.Hd.H) != h || int(m.Hd.G) != c.g || sha256.Sum256(m.Body) != m.Hd.BodyH {
		return
	}
	if o := c.pend[h]; o != nil && o.D == m.D {
		return
	}
	if !ed25519.Verify(c.n.k.pub[c.mem[c.lead()]], propStmt(m), m.Sg[:]) {
		return
	}
	c.n.ords[m.D] = ordT{m.Order, m.Ph}
	if c.n.byz == "collude" && h == c.n.c.EqH && c.n.c.EqH > 0 && c.n.c.Attack == "equiv" { // a faulty member supports both proposals
		c.blk[m.D], c.hdr[m.D] = &Blk{hd: m.Hd, body: m.Body, ok: 1}, m.Hd
		if _, ok := c.n.sideOf[m.D]; !ok {
			c.n.sideOf[m.D] = int(m.Ph) // the faulty leader tells its helpers which half holds this block
		}
		c.vote(1, h, m.D)
		c.vote(2, h, m.D)
		c.pend[h] = m
		c.acc[h], c.accTop = m.D, max(c.accTop, h)
		c.progress()
		return
	}
	if o := c.pend[h]; o != nil { // two signed proposals for one height: the leader is faulty
		c.equivSeen++
		c.startVC(c.view + 1)
		return
	}
	if d, ok := c.must[h]; ok && d != m.D {
		c.startVC(c.view + 1)
		return
	}
	c.pend[h] = m
	if r := rank(m.Order, c.me); r > 0 && c.n.byz != "norelay" {
		c.relay(m, m.enc(), r)
	}
	if c.blk[m.D] == nil {
		c.blk[m.D] = &Blk{hd: m.Hd, body: m.Body, ext: m.Ext}
	} else if len(m.Ext) > 0 {
		c.blk[m.D].ext = m.Ext
	}
	c.hdr[m.D] = m.Hd
	if h <= c.dh { // decided before; vote again so that others can follow
		if c.dec[h] == m.D {
			c.vote(1, h, m.D)
			c.vote(2, h, m.D)
		}
		return
	}
	c.accept()
}

func (c *Core) accept() {
	for !c.inVC {
		h := max(c.accTop, c.dh) + 1
		m := c.pend[h]
		if m == nil {
			break
		}
		p, ok := c.chain(h - 1)
		if !ok || p != m.Hd.P {
			if ok { // does not extend the accepted chain
				c.startVC(c.view + 1)
			}
			break
		}
		b := c.blk[m.D]
		if b.ok == 0 {
			b.ok = c.check(b, m.D)
		}
		if b.ok == 0 {
			break // items are missing; tried again when they arrive
		}
		if b.ok < 0 && c.n.byz != "collude" {
			c.startVC(c.view + 1)
			break
		}
		c.acc[h], c.accTop = m.D, h
		c.vote(1, h, m.D)
	}
	c.progress()
}

func (c *Core) vote(ph uint8, h int, d Dig) {
	m := &Msg{T: tVote, Ph: ph, G: uint16(c.g), V: uint32(c.view), H: uint32(h), D: d, pad: 200}
	copy(m.Sg[:], ed25519.Sign(c.n.k.priv, stmt('0'+ph, c.g, c.view, h, d)))
	c.add(vk{ph, c.view, h, d}, c.me, m.Sg)
	if x := c.n.c; x.Attack == "equiv" && h == x.EqH && c.g < x.G && (c.n.byz == "equiv" || c.n.byz == "collude") {
		b, hon := m.enc(), 0 // faulty members show each half of the honest members only the votes for the block of that half
		side, ok := c.n.sideOf[d]
		for i, to := range c.mem {
			if i == c.me {
				continue
			}
			if x.Byz[strconv.Itoa(to)] != "" {
				c.n.net.send(to, b)
				continue
			}
			if ok && hon%2 == side {
				c.n.net.send(to, b)
			}
			hon++
		}
		return
	}
	c.all(m)
}
func (c *Core) add(k vk, i int, s [64]byte) {
	if c.votes[k] == nil {
		c.votes[k] = map[int][64]byte{}
	}
	c.votes[k][i] = s
	if k.ph == 2 && len(c.votes[k]) >= c.q {
		if o, ok := c.quo[k.h]; !ok {
			c.quo[k.h] = k
		} else if o.d != k.d && len(c.votes[k]) == c.q {
			c.n.logf(`{"e":"twocert","g":%d,"h":%d,"t":%.4f}`, c.g, k.h, c.n.now())
		}
	}
}
func (c *Core) onVote(m *Msg) {
	i, ok := c.idx[m.from]
	if !ok || m.Ph != 1 && m.Ph != 2 {
		return
	}
	k := vk{m.Ph, int(m.V), int(m.H), m.D}
	if k.v < c.view-1 || k.h < c.dh-200 {
		return
	}
	c.lastVote[i] = max(c.lastVote[i], k.h)
	if len(c.votes[k]) >= c.q {
		return // the quorum is complete: not checked any more
	}
	if !ed25519.Verify(c.n.k.pub[m.from], stmt('0'+m.Ph, c.g, k.v, k.h, m.D), m.Sg[:]) {
		return
	}
	c.add(k, i, m.Sg)
	c.progress()
}
func (c *Core) cert(k vk) []Sig {
	var s []Sig
	for i, x := range c.votes[k] {
		if len(s) < c.q {
			s = append(s, Sig{uint16(i), x})
		}
	}
	return s
}
func (c *Core) certOK(kind byte, g, v, h int, d Dig, s []Sig, q int) bool {
	seen := map[uint16]bool{}
	for _, x := range s {
		if int(x.I) >= len(c.mem) || seen[x.I] || !ed25519.Verify(c.n.k.pub[c.mem[x.I]], stmt(kind, g, v, h, d), x.S[:]) {
			return false
		}
		seen[x.I] = true
	}
	return len(seen) >= q
}

func (c *Core) progress() {
	if !c.inVC {
		for h := c.dh + 1; h <= c.accTop; h++ {
			if c.prepd[h] {
				continue
			}
			k := vk{1, c.view, h, c.acc[h]}
			if len(c.votes[k]) < c.q {
				break // second votes are given in order, so the certified blocks form one chain
			}
			c.prepd[h] = true
			c.tip = Tip{c.view, h, k.d, c.cert(k)}
			c.vote(2, h, k.d)
		}
	}
	for {
		k, ok := c.quo[c.dh+1]
		if !ok {
			break
		}
		b := c.blk[k.d]
		if b == nil {
			c.askLater(k)
			break
		}
		if b.hd.P != c.dec[c.dh] {
			break // extends another branch; settled by the global group
		}
		if b.ok == 0 && c.g == c.n.c.G {
			if b.ok = c.check(b, k.d); b.ok == 0 {
				break
			}
		}
		c.dh++
		c.dec[c.dh] = k.d
		c.accTop = max(c.accTop, c.dh)
		c.prog, c.tries = time.Now(), 0
		c.onDecide(c.dh, k.d, c.cert(k))
		delete(c.pend, c.dh-200)
	}
	if c.isLead() {
		c.propose()
	}
}
func (c *Core) askLater(k vk) {
	if _, ok := c.asked[k.d]; ok {
		return
	}
	c.asked[k.d] = time.Now()
	c.n.after(c.n.c.Retry, func() { c.ask(k.d, &k) })
}

// ask requests a block from a member that voted for it, until it arrives
func (c *Core) ask(d Dig, k *vk) {
	if c.blk[d] != nil {
		return
	}
	var from []int
	if k != nil {
		for i := range c.votes[*k] {
			from = append(from, i)
		}
	} else {
		for i := range c.mem {
			from = append(from, i)
		}
	}
	if i := from[c.n.rg.Intn(len(from))]; i != c.me {
		c.n.fetches++
		c.n.net.send(c.mem[i], (&Msg{T: tReq, G: uint16(c.g), D: d, pad: 100}).enc())
	}
	c.n.after(max(1, c.n.c.Retry), func() { c.ask(d, k) }) // a whole block needs time to arrive
}
func (c *Core) onBody(m *Msg) {
	if m.Hd.dig() != m.D || sha256.Sum256(m.Body) != m.Hd.BodyH || c.blk[m.D] != nil {
		return
	}
	c.blk[m.D], c.hdr[m.D] = &Blk{hd: m.Hd, body: m.Body, ext: m.Ext}, m.Hd
	c.accept()
	c.propose()
}

// ---- change of the leader ----
func (c *Core) tick() {
	if time.Since(c.prog) < c.n.sec(c.n.c.LTime*float64(int(1)<<min(c.tries, 4))) || time.Since(c.n.t0) < c.n.sec(c.n.c.LTime) {
		return
	}
	if !c.inVC && c.mayWait() {
		c.prog = time.Now()
		return
	}
	c.startVC(max(c.view, c.want) + 1)
}
func (c *Core) startVC(v int) {
	if v <= c.want {
		return
	}
	c.inVC, c.want, c.prog = true, v, time.Now()
	c.tries++
	m := &Msg{T: tVC, G: uint16(c.g), V: uint32(v), H: uint32(c.dh), pad: 200}
	if c.tip.h > 0 && (c.g == c.n.c.G || c.tip.h > c.n.finOf(c)) {
		m.Cert = c.tip.cert
		m.D = c.tip.d
		m.Order = u32s(c.tip.v, c.tip.h)
		var hs []Hdr
		for d := c.tip.d; ; {
			h, ok := c.hdr[d]
			if !ok || int(h.H) <= c.dh-2*c.pipe {
				break
			}
			hs = append([]Hdr{h}, hs...)
			d = h.P
		}
		m.Hds = hs
	}
	copy(m.Sg[:], ed25519.Sign(c.n.k.priv, vcStmt(m)))
	c.n.askFinal(c)
	c.all(m) // sent to every member, so that all see when a new leader is due
	c.onVC(m, c.me)
}
func u32s(a ...int) []byte {
	var b []byte
	for _, x := range a {
		b = append(b, byte(x), byte(x>>8), byte(x>>16), byte(x>>24))
	}
	return b
}
func un32(b []byte, i int) int {
	return int(b[4*i]) | int(b[4*i+1])<<8 | int(b[4*i+2])<<16 | int(b[4*i+3])<<24
}
func vcStmt(m *Msg) []byte {
	x := append(append([]byte{}, m.D[:]...), m.Order...)
	return stmt('V', int(m.G), int(m.V), int(m.H), sha256.Sum256(x))
}
func (c *Core) vcOK(m *Msg, i int) bool {
	if !ed25519.Verify(c.n.k.pub[c.mem[i]], vcStmt(m), m.Sg[:]) {
		return false
	}
	if len(m.Order) == 0 {
		return true
	}
	if len(m.Order) != 8 || len(m.Hds) == 0 {
		return false
	}
	v, h := un32(m.Order, 0), un32(m.Order, 1)
	if !linked(m.Hds) || m.Hds[len(m.Hds)-1].dig() != m.D || int(m.Hds[len(m.Hds)-1].H) != h {
		return false
	}
	return c.certOK('1', c.g, v, h, m.D, m.Cert, c.q)
}
func linked(hs []Hdr) bool {
	for i := 1; i < len(hs); i++ {
		if hs[i].P != hs[i-1].dig() || hs[i].H != hs[i-1].H+1 {
			return false
		}
	}
	return true
}
func (c *Core) onVC(m *Msg, i int) {
	v := int(m.V)
	if v <= c.view && !(c.inVC && v == c.want) || c.vcs[v] != nil && c.vcs[v][i] != nil {
		return
	}
	if i != c.me && !c.vcOK(m, i) {
		return
	}
	if c.vcs[v] == nil {
		c.vcs[v] = map[int]*Msg{}
	}
	c.vcs[v][i] = m
	if len(c.vcs[v]) == c.f+1 && v > c.want { // at least one honest member asks for this view
		c.startVC(v)
	}
	if len(c.vcs[v]) >= c.q && v%len(c.mem) == c.me && c.want == v && c.inVC {
		c.newView(v)
	}
}

// pick selects the certified chain with the highest view, then height, that agrees with what is already final
func (c *Core) pick(ms []*Msg) (best *Msg) {
	for _, m := range ms {
		if len(m.Order) == 0 || !c.fits(m.Hds) {
			continue
		}
		if best == nil {
			best = m
			continue
		}
		a, b := un32(m.Order, 0), un32(best.Order, 0)
		if a > b || a == b && un32(m.Order, 1) > un32(best.Order, 1) {
			best = m
		}
	}
	return
}
func (c *Core) fits(hs []Hdr) bool {
	fh, fd := c.n.finOf(c), c.n.finDig(c)
	for i := range hs {
		if int(hs[i].H) == fh && hs[i].dig() != fd || int(hs[i].H) == fh+1 && hs[i].P != fd {
			return false
		}
	}
	return len(hs) > 0 && int(hs[len(hs)-1].H) > fh
}
func (c *Core) newView(v int) {
	var ms []*Msg
	low := c.dh
	nv := &Msg{T: tNV, G: uint16(c.g), V: uint32(v), pad: 200}
	for i, m := range c.vcs[v] {
		if len(ms) < c.q {
			ms = append(ms, m)
			nv.Sub = append(nv.Sub, m.enc())
			nv.Order = append(nv.Order, byte(i))
			low = min(low, int(m.H))
		}
	}
	copy(nv.Sg[:], ed25519.Sign(c.n.k.priv, stmt('N', c.g, v, 0, sha256.Sum256(nv.Order))))
	c.all(nv)
	c.enter(v, c.pick(ms))
	for h := low + 1; h <= c.dh; h++ { // members that are behind
		if c.blk[c.dec[h]] != nil {
			c.repeat = append(c.repeat, c.dec[h])
		}
	}
	for h := c.dh + 1; ; h++ {
		d, ok := c.must[h]
		if !ok {
			break
		}
		c.repeat = append(c.repeat, d)
	}
	c.onNewView()
	c.propose()
}
func (c *Core) onNV(m *Msg) {
	v := int(m.V)
	if v < c.want || v <= c.view || m.from != c.mem[v%len(c.mem)] || len(m.Order) != len(m.Sub) {
		return
	}
	if !ed25519.Verify(c.n.k.pub[m.from], stmt('N', c.g, v, 0, sha256.Sum256(m.Order)), m.Sg[:]) {
		return
	}
	seen := map[byte]bool{}
	var ms []*Msg
	for x, b := range m.Sub {
		i := m.Order[x]
		s, err := dec(b)
		if err != nil || int(i) >= len(c.mem) || seen[i] || int(s.V) != v || int(s.G) != c.g {
			return
		}
		if o := c.vcs[v][int(i)]; o == nil || o.Sg != s.Sg {
			if !c.vcOK(s, int(i)) {
				return
			}
		}
		seen[i] = true
		ms = append(ms, s)
	}
	if len(ms) < c.q {
		return
	}
	c.want = v
	c.enter(v, c.pick(ms))
	c.onNewView()
	fu := c.future
	c.future = nil
	for _, x := range fu {
		c.onProp(x)
	}
}
func (c *Core) enter(v int, best *Msg) {
	for u := c.view; u < v; u++ {
		c.replaced[u%len(c.mem)] = true
	}
	c.view, c.inVC, c.want, c.prog = v, false, v, time.Now()
	c.vcDone++
	c.reset()
	if best != nil {
		for i := range best.Hds {
			d := best.Hds[i].dig()
			c.hdr[d] = best.Hds[i]
			if int(best.Hds[i].H) > c.dh {
				c.must[int(best.Hds[i].H)] = d
			}
		}
	}
	c.n.logf(`{"e":"view","g":%d,"v":%d,"t":%.4f}`, c.g, v, c.n.now())
}

// rebase: the global group has made another successor final than the one decided here
func (c *Core) rebase(h int, d Dig) {
	for x := h; x <= c.dh; x++ {
		delete(c.dec, x)
	}
	c.dec[h], c.dh = d, h
	for x := range c.quo {
		if x > h {
			delete(c.quo, x)
		}
	}
	c.tip = Tip{}
	c.reset()
	c.startVC(max(c.view, c.want) + 1)
}
