// TriVal-BFT simulator: discrete-event simulator for flat and hierarchical BFT consensus.
// Each node has a FIFO uplink, a FIFO downlink and a CPU; links add a base
// propagation delay plus exponential jitter. One JSON config in, one JSON result out.
package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
)

type Cfg struct {
	Proto    string  // pbft-direct | pbft-tree | hotstuff | edr | hier
	N        int     // total nodes
	K        int     // committee size (edr); group committee size (hier)
	G        int     // number of groups (hier)
	KG       int     // global committee size (hier)
	Audit    bool    // hier: global committee receives and re-verifies bodies
	Trig     float64 // hier: fraction of groups that triggers a large block
	DeadGrp  int     // hier: silent groups
	Win      int     // hier: unfinalised mini-blocks allowed per group
	Silent   float64 // fraction of silent (crashed) committee members
	BadLead  int     // first BadLead slots start with a silent leader
	Blocks   int
	Txs      int     // transactions per (mini-)block
	TxB      float64 // bytes per transaction
	BW       float64 // bit/s
	Delay    float64 // s one way
	Jit      float64 // mean jitter as fraction of Delay
	Fan      int
	LeafOnly bool // only leaves of the committee tree serve learners
	Cores    float64
	Ver      float64 // s per ed25519 verification
	Sign     float64
	Pair     float64 // s per BLS aggregate verification
	BlsSign  float64
	Timeout  float64
	Seed     int64
	// ---- additions for the second revision of the two-layer paper
	LQ       string  // hier: local quorum rule, "third" (default) or "half"
	Avail    bool    // hier: acknowledgements, availability certificates and fetching
	Withhold float64 // hier: fraction of members that vote but never serve data
	Rate     float64 // hier: offered load over all groups, events/s (0 = saturated)
	Zipf     float64 // hier: skew of the load over groups
	MinB     int     // hier, open loop: smallest mini-block
	Horizon  float64 // hier, open loop or recovery: simulated seconds
	FailAt   float64 // hier: the DeadGrp groups fail at this time (0 = from the start)
	Reassign int     // hier: large blocks without progress before a group is reassigned
	StateB   float64 // hier: bytes of group state that a fresh committee downloads
	Hash     float64 // s per byte hashed
	Cross    float64 // hier: share of new transactions that end in another group
	CredB    float64 // hier: bytes of one credit entry
	ProofB   float64 // hier: bytes of the proof of one bundle of credits
	ATree    bool    // audited: global members pass mini-blocks on to each other
	Refuse   float64 // hier: share of credits that the destination refuses; they are refunded
	FalseRep bool    // every member that does not relay also reports one honest relay
	LFail    int     // hier: number of groups whose leader stops at LFailAt
	GLFail   bool    // hier: the global leader stops at LFailAt
	LFailAt  float64
	LTime    float64 // s without progress before a leader is replaced
	Reorder  bool    // members that stop voting or relaying move to the leaves of the relay tree
	NoRelay  float64 // fraction of members that vote but never relay
	AckT     float64 // hier: acknowledgements are sent in batches every AckT seconds, combined certificate
	Pipe     int     // blocks in flight per group or flat committee (0 = 1)
	GPipe    int     // hier: large blocks in flight (0 = 1)
	Retry    float64 // s before a missing mini-block is requested from another member
}

const (
	mBlock = iota
	mPrep
	mCommit
	mVote
	mQC
	mLearn
	mMini
	mFinal
	mVC
	mTick
	mAck
	mReq
	mFetch
	mState
	mCred
	mAckB
	mNV
)

type Ev struct {
	t    float64
	seq  int64
	to   int32
	g    int32 // group
	slot int32
	typ  uint8
	done bool // false: arrived at NIC, true: processed
	a    int32
	size float64
	v    int32 // view of the group
	from int32
	dep  float64 // time at which the last bit left the sender
}
type H []Ev

func less(a, b *Ev) bool { return a.t < b.t || (a.t == b.t && a.seq < b.seq) }
func (h *H) push(e Ev) {
	*h = append(*h, e)
	s := *h
	i := len(s) - 1
	for i > 0 {
		p := (i - 1) / 4
		if !less(&s[i], &s[p]) {
			break
		}
		s[i], s[p] = s[p], s[i]
		i = p
	}
}
func (h *H) pop() Ev {
	s := *h
	r := s[0]
	n := len(s) - 1
	s[0] = s[n]
	s = s[:n]
	*h = s
	i := 0
	for {
		m := i
		for c := 4*i + 1; c <= 4*i+4 && c < n; c++ {
			if less(&s[c], &s[m]) {
				m = c
			}
		}
		if m == i {
			break
		}
		s[i], s[m] = s[m], s[i]
		i = m
	}
	return r
}

type Slot struct {
	start    float64
	have     []bool
	prep     []int32
	com      []int32
	sp, sc   []bool // sent prepare / commit
	done     []bool
	ndone    int
	doneT    float64 // (f+1)-th commit
	votes    int
	phase    []int32
	lphase   int32
	vc       int
	refs     [][2]int32 // hier global: (group, slot)
	proposed bool
	finT     float64
	cred     int     // credits in this mini-block
	extra    float64 // proof bytes
	bat      []int   // bundles it contains
	ord, rk  []int   // relay order: rank -> member, member -> rank
	gp       []int   // audited: order in which the global members relay this mini-block
	nd       int     // members moved to the end of the order
	cmt      bool    // f+1 members have committed
	txs      int
	arr      float64   // mean arrival time of its events (open loop)
	ackers   [][]int32 // global slot: acknowledging members per reference
}
type Group struct {
	id    int
	mem   []int32
	idx   map[int32]int
	f, q  int
	lead  int // index in mem
	txs   int
	slots []*Slot
	learn []int32 // learners served by this group
	dead  bool
	fin   int // finalised mini-blocks
	wait  bool
	view  int32
	nv    int
	next  int   // proposed new leader
	inbox []int // bundles waiting to be credited
	last  []int // latest slot in which the leader saw a vote of each member
	blame []bool
	rate  float64
	taken float64
}

// Bundle: credits from one finalised mini-block to one destination group
type Bundle struct {
	n    int
	born float64
	from int
	dst  int
	back bool // refund to the source group
	got  bool
	by   int32 // member that sends it
}
type Sim struct {
	c             Cfg
	r             *rand.Rand
	now           float64
	seq           int64
	h             H
	up, down, cpu []float64
	silent        []bool
	grp           []*Group // hier: groups 0..G-1, then G = global
	msgs          int64
	bytes         float64
	learnT        []float64
	nlearn        []int
	got           [][]map[int32]bool // global member -> per group set of slots held
	inc           []map[int32]bool   // per group: included slots
	ready         []map[int32]bool   // at the global leader
	lastG         float64
	stop          bool
	totalFin      int
	lat           []float64
	finTimes      []float64
	localLat      []float64
	wh            []bool
	ackOf         []map[int32][]int32 // per group: slot -> global members that acknowledged
	inclu         []map[int32]bool
	inflight      []map[[2]int32]bool // global member: transfers that reached its link
	fw            []int               // events per finalised mini-block
	fg            []int32
	lastProg      []int
	maxFin        []int
	reass         []int
	pool          []int32
	chunks        map[[2]int32]int
	nready        []int
	recT          [][4]float64
	fetches       int
	nr            []bool
	deadAt        map[int32]float64
	bu, bd, bc    []float64 // busy seconds of uplink, downlink and processor
	bun           []Bundle
	comp          []float64 // completed transactions per finalised mini-block
	rl, rn        float64   // the same for refunds
	xl, xn        float64   // latency sum and number of completed transfers between groups
	pend          [][][2]int32
	abat          [][][2]int32
	nextRef       []int32 // hier: next mini-block of each group to be ordered
	gfin          int     // large blocks finalised in order
	next          int     // flat: next slot
}

func (s *Sim) delay() float64 { return s.c.Delay * (1 + s.c.Jit*s.r.ExpFloat64()) }
func (s *Sim) push(e Ev)      { s.seq++; e.seq = s.seq; s.h.push(e) }
func (s *Sim) send(from, to int32, size float64, e Ev) {
	if s.silent[from] {
		return
	}
	t := math.Max(s.now, s.up[from]) + size*8/s.c.BW
	s.up[from] = t
	s.bu[from] += size * 8 / s.c.BW
	s.msgs++
	s.bytes += size
	if s.silent[to] {
		return
	}
	e.t = t + s.delay()
	e.to = to
	e.size = size
	e.from, e.dep = from, t
	s.push(e)
}
func (s *Sim) work(n int32, w float64) {
	s.cpu[n] = math.Max(s.now, s.cpu[n]) + w/s.c.Cores
	s.bc[n] += w / s.c.Cores
}
func (s *Sim) blockB() float64 { return float64(s.c.Txs)*s.c.TxB + 300 }
func (s *Sim) sB(S *Slot) float64 {
	return float64(S.txs-S.cred)*s.c.TxB + float64(S.cred)*s.c.CredB + S.extra + 300
}

const voteB = 200.0

func mkQ(n int) (int, int) { f := (n - 1) / 3; return f, (n+f)/2 + 1 }

func (g *Group) slot(i int) *Slot {
	for len(g.slots) <= i {
		n := len(g.mem)
		g.slots = append(g.slots, &Slot{txs: g.txs, have: make([]bool, n), prep: make([]int32, n), com: make([]int32, n),
			sp: make([]bool, n), sc: make([]bool, n), done: make([]bool, n), phase: make([]int32, n)})
	}
	return g.slots[i]
}

// children of rank i in a Fan-ary tree rooted at the leader (rank = offset from leader)
func (s *Sim) forward(g *Group, rank int, sl int, size float64, extra float64) {
	n := len(g.mem)
	src := g.mem[(g.lead+rank)%n]
	s.fwdTo(g, src, rank, sl, size)
}
func (s *Sim) fwdTo(g *Group, src int32, rank, sl int, size float64) {
	n := len(g.mem)
	for c := rank*s.c.Fan + 1; c <= rank*s.c.Fan+s.c.Fan && c < n; c++ {
		to := g.mem[g.at(sl, c)]
		if s.silent[to] { // orphans are re-served by the live ancestor after a pull timeout
			s.push(Ev{t: s.now + 4*s.c.Delay, to: src, g: int32(g.id), slot: int32(sl), typ: mTick, done: true, a: int32(c + 10), size: size, v: g.view})
			continue
		}
		s.send(src, to, size, Ev{g: int32(g.id), slot: int32(sl), typ: mBlock, a: int32(c), v: g.view})
	}
}
func (g *Group) at(sl, rank int) int {
	if o := g.slots[sl].ord; o != nil {
		return o[rank]
	}
	return (g.lead + rank) % len(g.mem)
}

// order puts members that stopped voting, or were reported for not relaying, at the leaves
func (s *Sim) order(g *Group, sl int) {
	n := len(g.mem)
	S := g.slot(sl)
	S.ord, S.rk = make([]int, 0, n), make([]int, n)
	late := []int{}
	w := s.pipe()
	if s.isGlobal(g) {
		w = int(math.Max(1, float64(s.c.GPipe)))
	}
	for k := 0; k < n; k++ {
		i := (g.lead + k) % n
		if k > 0 && (g.blame[i] || sl > w+3 && g.last[i] < sl-w-3) {
			late = append(late, i)
		} else {
			S.ord = append(S.ord, i)
		}
	}
	S.nd = len(late)
	S.ord = append(S.ord, late...)
	for k, i := range S.ord {
		S.rk[i] = k
	}
}
func (s *Sim) isGlobal(g *Group) bool { return s.c.Proto == "hier" && g.id == s.c.G }

func (s *Sim) propose(g *Group, sl int, size float64) {
	S := g.slot(sl)
	if S.proposed {
		return
	}
	S.proposed = true
	if s.c.Reorder {
		s.order(g, sl)
	}
	L := g.mem[g.lead]
	s.work(L, s.c.Sign)
	if s.c.Proto == "pbft-direct" {
		n := len(g.mem)
		for c := 1; c < n; c++ {
			s.send(L, g.mem[(g.lead+c)%n], size, Ev{g: int32(g.id), slot: int32(sl), typ: mBlock, a: -1})
		}
	} else {
		s.fwdTo(g, L, 0, sl, size)
	}
	s.accept(g, g.lead, sl)
}

func (s *Sim) bcast(g *Group, i, sl int, typ uint8) {
	me := g.mem[i]
	for j, to := range g.mem {
		if j != i {
			s.send(me, to, voteB, Ev{g: int32(g.id), slot: int32(sl), typ: typ, a: int32(i), v: g.view})
		}
	}
}

// member i has a valid proposal for slot sl
func (s *Sim) accept(g *Group, i, sl int) {
	S := g.slot(sl)
	if S.have[i] {
		return
	}
	if s.isGlobal(g) && !s.holds(i, S) {
		// wait until referenced mini-blocks are present; re-checked on each mMini
		if S.phase[i] == 0 && s.c.Avail {
			s.push(Ev{t: s.now + 2*s.c.Delay, to: g.mem[i], g: int32(g.id), slot: int32(sl), typ: mFetch, done: true, a: 0})
		}
		S.phase[i] = 1
		return
	}
	S.have[i] = true
	if s.c.Proto == "hotstuff" {
		s.hsVote(g, i, sl, 1)
		return
	}
	s.work(g.mem[i], s.c.Sign)
	S.sp[i] = true
	S.prep[i]++
	s.bcast(g, i, sl, mPrep)
	s.check(g, i, sl)
}
func (s *Sim) check(g *Group, i, sl int) {
	S := g.slot(sl)
	if S.have[i] && !S.sc[i] && int(S.prep[i]) >= g.q {
		S.sc[i] = true
		S.com[i]++
		s.work(g.mem[i], s.c.Sign)
		s.bcast(g, i, sl, mCommit)
	}
	if S.sc[i] && !S.done[i] && int(S.com[i]) >= g.q {
		s.commit(g, i, sl)
	}
}
func (s *Sim) hsVote(g *Group, i, sl int, ph int32) {
	S := g.slot(sl)
	S.phase[i] = ph
	L := g.mem[g.lead]
	s.work(g.mem[i], s.c.BlsSign)
	if i == g.lead {
		s.hsCount(g, sl, ph)
		return
	}
	s.send(g.mem[i], L, voteB, Ev{g: int32(g.id), slot: int32(sl), typ: mVote, a: ph})
}
func (s *Sim) hsCount(g *Group, sl int, ph int32) {
	S := g.slot(sl)
	if ph != S.lphase+1 {
		return
	}
	S.votes++
	if S.votes < g.q {
		return
	}
	S.votes = 0
	S.lphase = ph
	L := g.mem[g.lead]
	s.work(L, s.c.Pair) // combine shares and check the certificate once
	t := s.now
	s.now = s.cpu[L]
	for j, to := range g.mem {
		if j != g.lead {
			s.send(L, to, voteB, Ev{g: int32(g.id), slot: int32(sl), typ: mQC, a: ph})
		}
	}
	s.now = t
	if ph == 3 {
		s.commit(g, g.lead, sl)
	} else {
		s.hsVote(g, g.lead, sl, ph+1)
	}
}

func (s *Sim) commit(g *Group, i, sl int) {
	S := g.slot(sl)
	if S.done[i] {
		return
	}
	S.done[i] = true
	S.ndone++
	if S.ndone == g.f+1 {
		S.doneT = s.now
	}
	me := g.mem[i]
	if s.c.Proto == "hier" {
		if s.isGlobal(g) {
			s.globalCommit(g, i, sl)
			return
		}
		s.groupCommit(g, i, sl)
	}
	if len(g.learn) > 0 { // committee leaves serve the learners first
		pos := len(g.mem) - 1 - ((i - g.lead + len(g.mem)) % len(g.mem))
		if S.rk != nil {
			pos = len(g.mem) - 1 - S.nd - S.rk[i]
		}
		if pos >= 0 {
			s.toLearners(g, me, pos, sl)
		}
	}
	if s.c.Rate > 0 && s.c.Proto != "hier" {
		if i == g.lead {
			s.nextFlat(g)
		}
	} else if i == g.lead && s.c.Proto != "hier" && s.next < s.c.Blocks {
		s.next++
		s.startSlot(g, s.next-1)
	}
}

// spread: delays of the single transactions of a mini-block. They arrive evenly over a time of 2*half around the mean arrival time.
type spread struct{ d, half, w float64 }

// tail: median, 99th percentile and maximum of the delay over all transactions
func tail(S []spread, out map[string]interface{}) {
	const k = 50 // points per block
	type pt struct{ d, w float64 }
	P, all, top := []pt{}, 0.0, 0.0
	for _, x := range S {
		for i := 0; i < k; i++ {
			P = append(P, pt{x.d + x.half*(2*(float64(i)+.5)/k-1), x.w / k})
		}
		all += x.w
		top = math.Max(top, x.d+x.half)
	}
	sort.Slice(P, func(a, b int) bool { return P[a].d < P[b].d })
	at := func(q float64) float64 {
		c := 0.0
		for _, p := range P {
			if c += p.w; c >= q*all {
				return p.d
			}
		}
		return top
	}
	out["p50"], out["p99"], out["pmax"] = at(.5), at(.99), top
}

// nextFlat: open loop for a flat protocol, same arrival rule as nextMini
func (s *Sim) nextFlat(g *Group) {
	for {
		open := 0
		for i := s.next - 1; i >= 0 && i >= s.next-s.pipe()-2; i-- {
			if !g.slots[i].done[g.lead] {
				open++
			}
		}
		if open >= s.pipe() {
			return
		}
		have := g.rate*s.now - g.taken
		if have < float64(s.c.MinB)-1e-6 {
			if !g.wait {
				g.wait = true
				s.push(Ev{t: s.now + (float64(s.c.MinB)-have)/g.rate + 1e-9, typ: mTick, done: true, a: -2, to: g.mem[g.lead], g: int32(g.id)})
			}
			return
		}
		m := int(math.Min(have, float64(s.c.Txs)))
		S := g.slot(s.next)
		S.txs = m
		S.arr = (g.taken + float64(m)/2) / g.rate
		g.taken += float64(m)
		s.next++
		s.startSlot(g, s.next-1)
	}
}

// base is the number of committee positions that serve learners
func (s *Sim) base(g *Group) int {
	n := len(g.mem)
	if s.c.LeafOnly {
		return n - (n-1+s.c.Fan-1)/s.c.Fan
	}
	return n
}
func (s *Sim) toLearners(g *Group, me int32, pos, sl int) {
	cert := 64 * float64(g.q)
	if s.c.LeafOnly && pos < len(g.mem) && pos >= s.base(g)-g.slots[sl].nd {
		return // internal committee member: no learner duty
	}
	for c := pos * s.c.Fan; c < pos*s.c.Fan+s.c.Fan && c < len(g.learn); c++ {
		s.send(me, g.learn[c], s.sB(g.slots[sl])+cert, Ev{g: int32(g.id), slot: int32(sl), typ: mLearn, a: int32(c)})
	}
}
func (s *Sim) relayLearner(g *Group, me int32, pos, sl int) {
	cert := 64 * float64(g.q)
	for c := pos * s.c.Fan; c < pos*s.c.Fan+s.c.Fan && c < len(g.learn); c++ {
		s.send(me, g.learn[c], s.sB(g.slots[sl])+cert, Ev{g: int32(g.id), slot: int32(sl), typ: mLearn, a: int32(c)})
	}
}
func (s *Sim) startSlot(g *Group, sl int) {
	S := g.slot(sl)
	S.start = s.now
	if sl < s.c.BadLead {
		// silent leader: every replica times out and asks the next leader to take over
		n := len(g.mem)
		nl := (g.lead + 1) % n
		for k := 0; k < n && s.silent[g.mem[nl]]; k++ {
			nl = (nl + 1) % n
		}
		t0 := s.now
		s.now += s.c.Timeout
		old := g.lead
		g.lead = nl
		for j := range g.mem {
			if j != old && j != nl {
				s.send(g.mem[j], g.mem[nl], voteB+64*float64(g.q), Ev{g: int32(g.id), slot: int32(sl), typ: mVC})
			}
		}
		S.vc++
		s.now = t0
		return
	}
	s.propose(g, sl, s.sB(S))
}

// ---------- hierarchical part ----------
func (s *Sim) holds(i int, S *Slot) bool {
	for _, r := range S.refs {
		if !s.got[i][r[0]][r[1]] {
			return false
		}
	}
	return true
}

// roots: number of leaves that hand a mini-block to the global layer, and the index of member i among them
func (s *Sim) roots(g *Group, sl, i int) (int, int) {
	n := len(g.mem)
	inner := (n - 1 + s.c.Fan - 1) / s.c.Fan
	S := g.slot(sl)
	rank, nd := (i-g.lead+n)%n, S.nd
	if S.rk != nil {
		rank = S.rk[i]
	}
	return max(1, min(n-inner-nd, s.c.KG)), rank - inner
}

// mini hands a mini-block to the global member at position x of the relay tree
func (s *Sim) mini(from int32, g *Group, sl, x int, size float64) {
	j := s.gpos(g.id, sl, x)
	to := s.grp[s.c.G].mem[j]
	if s.silent[to] { // its children are served by the sender after a timeout
		s.push(Ev{t: s.now + 4*s.c.Delay, to: from, g: int32(g.id), slot: int32(sl), typ: mTick, done: true, a: -8, v: int32(x), size: size})
		return
	}
	s.send(from, to, size, Ev{g: int32(g.id), slot: int32(sl), typ: mMini, a: int32(j), v: int32(x + 1)})
}
func (s *Sim) miniKids(from int32, g *Group, sl, x int, size float64) {
	R, _ := s.roots(g, sl, 0)
	for c := R + x*s.c.Fan; c < R+(x+1)*s.c.Fan && c < s.c.KG; c++ {
		s.mini(from, g, sl, c, size)
	}
}

// gpos rotates the relay duty over the global members
func (s *Sim) gpos(g, sl, x int) int {
	S := s.grp[g].slot(sl)
	if S.gp == nil {
		gl := s.grp[s.c.G]
		good, late := []int{}, []int{}
		var rk []int
		nd := 0
		if n := len(gl.slots); n > 0 && gl.slots[n-1].rk != nil {
			rk, nd = gl.slots[n-1].rk, gl.slots[n-1].nd
		}
		for i := range gl.mem {
			if gl.blame[i] || rk != nil && rk[i] >= len(gl.mem)-nd {
				late = append(late, i)
			} else {
				good = append(good, i)
			}
		}
		o := (g*31 + sl*17) % len(good)
		S.gp = append(append(append(S.gp, good[o:]...), good[:o]...), late...)
	}
	return S.gp[x]
}
func (s *Sim) groupCommit(g *Group, i, sl int) {
	gl := s.grp[s.c.G]
	S := g.slot(sl)
	if S.ndone == g.f+1 {
		s.localLat = append(s.localLat, s.now-S.start)
	}
	size := 300 + 64*float64(g.q)
	if s.c.Audit {
		size += s.sB(S)
	}
	if s.c.Avail {
		if s.c.ATree && s.c.Audit {
			if R, x := s.roots(g, sl, i); x >= 0 && x < R && !s.wh[g.mem[i]] {
				s.mini(g.mem[i], g, sl, x, size)
			}
			if i == g.lead { // the leader covers leaves that do not deliver
				R, _ := s.roots(g, sl, i)
				inner := (len(g.mem) - 1 + s.c.Fan - 1) / s.c.Fan
				for x := 0; x < R; x++ {
					m := (g.lead + inner + x) % len(g.mem)
					if S.ord != nil {
						m = S.ord[inner+x]
					}
					if s.silent[g.mem[m]] || s.wh[g.mem[m]] {
						s.push(Ev{t: s.now + 4*s.c.Delay, to: g.mem[i], g: int32(g.id), slot: int32(sl), typ: mTick, done: true, a: -9, v: int32(x), size: size})
						if s.c.Reorder && s.wh[g.mem[m]] {
							g.blame[m] = true
						}
					}
				}
			}
		} else if !s.wh[g.mem[i]] {
			for j := i; j < len(gl.mem); j += len(g.mem) {
				s.send(g.mem[i], gl.mem[j], size, Ev{g: int32(g.id), slot: int32(sl), typ: mMini, a: int32(j)})
			}
		}
		if i == g.lead {
			s.nextMini(g)
		}
		return
	}
	n := len(g.mem)
	for j, to := range gl.mem { // member i serves global members j = i mod n; a live neighbour covers a silent one
		o := j % n
		for s.silent[g.mem[o]] {
			o = (o + 1) % n
		}
		if o == i {
			s.send(g.mem[i], to, size, Ev{g: int32(g.id), slot: int32(sl), typ: mMini, a: int32(j)})
		}
	}
	if i == g.lead {
		s.nextMini(g)
	}
}

// viewChange: members without progress send their state to the next live member
func (s *Sim) viewChange(g *Group) {
	n := len(g.mem)
	g.next = (g.lead + 1) % n
	for s.silent[g.mem[g.next]] {
		g.next = (g.next + 1) % n
	}
	g.nv = 0
	w, extra := s.pipe(), 0.0
	if s.isGlobal(g) {
		w = int(math.Max(1, float64(s.c.GPipe)))
	}
	for j := range g.mem {
		if j != g.next && j != g.lead {
			if s.isGlobal(g) { // acknowledgements that are not yet ordered are sent again
				k := 0
				for x := range s.ackOf {
					k += len(s.ackOf[x]) - len(s.inclu[x])
				}
				extra = 130 * float64(k)
			}
			s.send(g.mem[j], g.mem[g.next], voteB+float64(w)*(200+64*float64(g.q))+extra, Ev{g: int32(g.id), typ: mNV})
		}
	}
}

// newView: the new leader proposes every open block again
func (s *Sim) newView(g *Group) {
	old := g.lead
	g.lead = g.next
	g.view++
	g.blame[old] = true
	redo := func(i int) {
		S := g.slots[i]
		n := len(g.mem)
		N := &Slot{txs: S.txs, start: S.start, refs: S.refs, ackers: S.ackers, cred: S.cred, extra: S.extra, bat: S.bat, arr: S.arr,
			have: make([]bool, n), prep: make([]int32, n), com: make([]int32, n), sp: make([]bool, n), sc: make([]bool, n), done: make([]bool, n), phase: make([]int32, n)}
		g.slots[i] = N
	}
	if s.isGlobal(g) {
		for i := s.gfin; i < len(g.slots); i++ {
			if g.slots[i].cmt {
				g.slots[i].done[g.lead] = true
				continue
			}
			redo(i)
			per := 200 + 96 + float64(len(g.mem))/8
			if s.c.AckT == 0 {
				per = 200 + 64*float64(g.f+1)
			}
			s.propose(g, i, 300+per*float64(len(g.slots[i].refs)))
		}
		for x := 0; x < s.c.G; x++ { // members repeat their acknowledgements of blocks that are not ordered
			for k := s.nextRef[x]; int(k) < len(s.grp[x].slots); k++ {
				has := map[int32]bool{}
				for _, i := range s.ackOf[x][k] {
					has[i] = true
				}
				for i := range g.mem {
					if s.got[i][x][k] && !has[int32(i)] && !s.silent[g.mem[i]] {
						s.ack(i, int32(x), k)
					}
				}
			}
		}
		s.push(Ev{t: s.now + s.c.Timeout, typ: mTick, done: true, a: -1, to: g.mem[g.lead]})
		s.tryGlobal()
		return
	}
	g.fin = s.maxFin[g.id]
	for i := 0; i < len(g.slots); i++ {
		S := g.slots[i]
		if i < g.fin || S.done[g.lead] || !S.proposed {
			S.done[g.lead] = true
			continue
		}
		redo(i)
		s.propose(g, i, s.sB(g.slots[i]))
	}
	for b := range s.bun { // bundles that the old leader received or missed are requested again
		if s.bun[b].dst == g.id && !s.bun[b].got {
			s.push(Ev{t: s.now + s.c.Delay, to: s.bun[b].by, g: int32(s.bun[b].from), typ: mTick, done: true, a: -3, slot: int32(b)})
		}
	}
	s.nextMini(g)
}
func (s *Sim) nextMini(g *Group) {
	for !s.stop && !s.silent[g.mem[g.lead]] {
		n, open := 0, 0
		for i := len(g.slots) - 1; i >= 0; i-- {
			if g.slots[i].proposed {
				n = i + 1
				break
			}
		}
		for i := n - 1; i >= 0 && i >= n-s.pipe()-2; i-- {
			if !g.slots[i].done[g.lead] {
				open++
			}
		}
		if open >= s.pipe() || n-g.fin >= s.c.Win {
			return
		}
		if s.c.Rate > 0 {
			have := g.rate*s.now - g.taken
			if have < float64(s.c.MinB)-1e-6 {
				if !g.wait {
					g.wait = true
					s.push(Ev{t: s.now + (float64(s.c.MinB)-have)/g.rate + 1e-9, typ: mTick, done: true, a: -2, to: g.mem[g.lead], g: int32(g.id)})
				}
				return
			}
			m := int(math.Min(have, float64(s.c.Txs)))
			S := g.slot(n)
			S.txs = m
			S.arr = (g.taken + float64(m)/2) / g.rate
			g.taken += float64(m)
		}
		if s.c.Cross > 0 {
			S := g.slot(n)
			for len(g.inbox) > 0 && S.cred+s.bun[g.inbox[0]].n <= s.c.Txs {
				b := g.inbox[0]
				g.inbox = g.inbox[1:]
				S.cred += s.bun[b].n
				S.extra += s.c.ProofB
				S.bat = append(S.bat, b)
			}
		}
		s.startSlot(g, n)
	}
}

// settle: a finalised mini-block completes its credits and creates bundles for other groups
func (s *Sim) settle(gi int, m *Slot, slot int) {
	fresh := m.txs - m.cred
	out := int(math.Round(s.c.Cross * float64(fresh)))
	okc := 0
	for _, b := range m.bat {
		B := s.bun[b]
		if B.back { // refund complete: not a completed transaction
			s.rl += float64(B.n) * (s.now - B.born + s.c.Delay)
			s.rn += float64(B.n)
			continue
		}
		no := 0
		for i := 0; i < B.n && s.c.Refuse > 0; i++ {
			if s.r.Float64() < s.c.Refuse {
				no++
			}
		}
		okc += B.n - no
		s.xl += float64(B.n-no) * (s.now - B.born + s.c.Delay)
		s.xn += float64(B.n - no)
		if no > 0 {
			s.bundle(gi, B.from, no, slot, B.born, true)
		}
	}
	s.comp = append(s.comp, float64(fresh-out+okc))
	if out == 0 {
		return
	}
	cnt := make([]int, s.c.G)
	for i := 0; i < out; i++ {
		d := s.r.Intn(s.c.G - 1)
		if d >= gi {
			d++
		}
		cnt[d]++
	}
	for d, n := range cnt {
		if n > 0 {
			s.bundle(gi, d, n, slot, m.start, false)
		}
	}
}
func (s *Sim) bundle(gi, d, n, slot int, born float64, back bool) {
	g := s.grp[gi]
	j := (slot*7 + d) % len(g.mem)
	late := 0.0
	for s.silent[g.mem[j]] || s.wh[g.mem[j]] { // the destination asks another member after a timeout
		j = (j + 1) % len(g.mem)
		late += s.c.Retry
	}
	s.bun = append(s.bun, Bundle{n: n, born: born, from: gi, dst: d, back: back, by: g.mem[j]})
	s.push(Ev{t: s.now + s.c.Delay + late, to: g.mem[j], g: int32(gi), typ: mTick, done: true, a: -3, slot: int32(len(s.bun) - 1)})
}
func (s *Sim) pipe() int { return int(math.Max(1, float64(s.c.Pipe))) }

func (s *Sim) tryGlobal() {
	gl := s.grp[s.c.G]
	if s.silent[gl.mem[gl.lead]] {
		return
	}
	n := len(gl.slots)
	open := 0
	for i := n - 1; i >= 0 && i >= n-s.c.GPipe-2; i-- {
		if !gl.slots[i].done[gl.lead] {
			open++
		}
	}
	if open >= int(math.Max(1, float64(s.c.GPipe))) || s.stop {
		return
	}
	cnt := 0
	for g := 0; g < s.c.G; g++ {
		if s.ready[g][s.nextRef[g]] {
			cnt++
		}
	}
	need := int(math.Ceil(s.c.Trig * float64(s.c.G)))
	if cnt == 0 || (cnt < need && s.now < s.lastG+s.c.Timeout-1e-9) {
		return
	}
	S := gl.slot(n)
	S.start = s.now
	for g := 0; g < s.c.G; g++ {
		for s.ready[g][s.nextRef[g]] { // in order, without gaps
			k := s.nextRef[g]
			S.refs = append(S.refs, [2]int32{int32(g), k})
			if s.c.Avail {
				S.ackers = append(S.ackers, append([]int32{}, s.ackOf[g][k]...))
				s.inclu[g][k] = true
			}
			delete(s.ready[g], k)
			s.nextRef[g]++
		}
	}
	per := 200.0
	if s.c.Avail {
		per += 64 * float64(gl.f+1)
	}
	if s.c.AckT > 0 { // combined signature and bitmap
		per = 200 + 96 + float64(len(gl.mem))/8
		s.work(gl.mem[gl.lead], s.c.Pair*float64(len(S.refs)))
	}
	s.propose(gl, n, 300+per*float64(len(S.refs)))
}
func (s *Sim) globalCommit(gl *Group, i, sl int) {
	S := gl.slot(sl)
	if S.ndone == gl.f+1 {
		S.cmt = true
	}
	for S.ndone == gl.f+1 && s.gfin < len(gl.slots) && gl.slots[s.gfin].cmt {
		sl := s.gfin
		s.gfin++
		s.lastG = s.now
		for _, r := range gl.slots[sl].refs {
			g := s.grp[r[0]]
			s.lat = append(s.lat, s.now-g.slots[r[1]].start)
			s.finTimes = append(s.finTimes, s.now)
			s.totalFin++
			m := g.slots[r[1]]
			if s.c.Cross > 0 {
				s.settle(int(r[0]), m, int(r[1]))
			}
			s.fw = append(s.fw, m.txs)
			s.fg = append(s.fg, r[0])
			if s.c.Rate > 0 {
				s.lat[len(s.lat)-1] = s.now - m.arr
			}
			s.lastProg[r[0]] = sl
			if int(r[1])+1 > s.maxFin[r[0]] {
				s.maxFin[r[0]] = int(r[1]) + 1
			}
			for x := range s.recT {
				if int32(s.recT[x][0]) == r[0] && s.recT[x][3] == 0 {
					s.recT[x][3] = s.now
				}
			}
		}
		if s.c.Horizon == 0 && s.totalFin >= s.c.Blocks*s.c.G {
			s.stop = true
		}
		if s.c.Reassign > 0 {
			for g := 0; g < s.c.G; g++ {
				if s.reass[g] == 0 && sl-s.lastProg[g] >= s.c.Reassign {
					s.reass[g] = sl + 1 // record goes into the next large block
				} else if s.reass[g] > 0 && s.reass[g] == sl {
					s.reassign(g)
				}
			}
		}
		s.push(Ev{t: s.now + s.c.Timeout, typ: mTick, done: true, a: -1, to: gl.mem[gl.lead]})
	}
	if i < s.c.G && !s.silent[gl.mem[i]] || i == gl.lead {
		for _, r := range S.refs {
			if int(r[0]) == i || (i == gl.lead && s.silent[gl.mem[int(r[0])%len(gl.mem)]]) {
				g := s.grp[r[0]]
				s.send(gl.mem[i], g.mem[g.lead], 300+64*float64(gl.q), Ev{g: r[0], slot: r[1], typ: mFinal})
			}
		}
	}
	if i == gl.lead {
		s.tryGlobal()
	}
}

// a global member that lacks a referenced mini-block asks a member that acknowledged it
func (s *Sim) fetch(gl *Group, i, sl, try int) {
	S := gl.slot(sl)
	if S.have[i] {
		return
	}
	miss := false
	for x, r := range S.refs {
		k := [2]int32{r[0], r[1]}
		if s.got[i][r[0]][r[1]] || s.inflight[i][k] {
			miss = miss || !s.got[i][r[0]][r[1]]
			continue
		}
		miss = true
		A := S.ackers[x]
		j := A[s.r.Intn(len(A))]
		if int(j) == i {
			continue
		}
		s.fetches++
		s.send(gl.mem[i], gl.mem[j], 100, Ev{g: r[0], slot: r[1], typ: mReq, a: int32(i)})
	}
	if miss {
		s.push(Ev{t: s.now + s.c.Retry, to: gl.mem[i], g: int32(gl.id), slot: int32(sl), typ: mFetch, done: true, a: int32(try + 1)})
	}
}

const nChunk = 8

// the reassignment record is final: a fresh committee downloads the group state from global members
func (s *Sim) reassign(g int) {
	n := len(s.grp[g].mem)
	gl := s.grp[s.c.G]
	if len(s.pool) < n {
		return
	}
	mem := s.pool[:n]
	s.pool = s.pool[n:]
	ng := s.mkGroup(g, append([]int32{}, mem...))
	ng.txs = s.c.Txs
	ng.rate = s.grp[g].rate
	ng.taken = s.grp[g].taken
	ng.fin = s.maxFin[g]
	s.nextRef[g] = int32(ng.fin)
	ng.slots = append([]*Slot{}, s.grp[g].slots[:ng.fin]...)
	s.grp[g] = ng
	for i := range s.got { // unfinalised mini-blocks of the old committee are discarded
		for k := range s.got[i][g] {
			if int(k) >= ng.fin {
				delete(s.got[i][g], k)
				delete(s.inflight[i], [2]int32{int32(g), k})
			}
		}
	}
	for k := range s.ackOf[g] {
		if int(k) >= ng.fin {
			delete(s.ackOf[g], k)
			delete(s.ready[g], k)
			delete(s.inclu[g], k)
		}
	}
	s.recT = append(s.recT, [4]float64{float64(g), s.now, 0, 0})
	x := g * 31
	for i := range mem {
		for c := 0; c < nChunk; c++ {
			for s.silent[gl.mem[x%len(gl.mem)]] {
				x++
			}
			s.send(gl.mem[x%len(gl.mem)], mem[i], s.c.StateB/nChunk, Ev{g: int32(g), typ: mState, a: int32(i)})
			x++
		}
	}
}

func (s *Sim) run() {
	failed := s.c.FailAt == 0
	for len(s.h) > 0 && !s.stop {
		e := s.h.pop()
		s.now = e.t
		if s.c.Horizon > 0 && s.now > s.c.Horizon {
			return
		}
		if !failed && s.now >= s.c.FailAt {
			failed = true
			for g := s.c.G - s.c.DeadGrp; g < s.c.G; g++ {
				for _, m := range s.grp[g].mem {
					s.silent[m] = true
				}
			}
		}
		if s.c.FailAt > 0 && s.silent[e.to] {
			continue
		}
		if s.c.LFailAt > 0 {
			if s.silent[e.to] && e.typ != mTick {
				continue
			}
			if d, ok := s.deadAt[e.from]; ok && !e.done && e.dep > d {
				continue // still in the queue of the failed node
			}
			if e.v != s.grp[e.g].view && (e.typ == mBlock || e.typ == mPrep || e.typ == mCommit || e.typ == mTick && e.a >= 10) {
				continue // from an earlier view
			}
		}
		if !e.done { // NIC + CPU admission
			var g *Group
			g = s.grp[e.g]
			i := -1
			if e.typ != mLearn {
				if e.typ == mMini || e.typ == mState || e.typ == mAck || e.typ == mAckB || e.typ == mReq {
					i = int(e.a)
				} else {
					var ok bool
					if i, ok = g.idx[e.to]; !ok {
						continue // left over from a replaced committee
					}
				}
			}
			if e.typ == mMini && s.c.Avail {
				s.inflight[i][[2]int32{e.g, e.slot}] = true
			}
			t := math.Max(s.now, s.down[e.to]) + e.size*8/s.c.BW
			s.down[e.to] = t
			s.bd[e.to] += e.size * 8 / s.c.BW
			w := 0.0
			switch e.typ {
			case mBlock:
				w = s.c.Ver
				if !s.isGlobal(g) {
					w += float64(g.slot(int(e.slot)).txs) * s.c.Ver
				} else if s.c.Avail {
					if s.c.AckT > 0 {
						w += float64(len(g.slot(int(e.slot)).refs)) * s.c.Pair
					} else {
						w += float64(len(g.slot(int(e.slot)).refs)*(g.f+1)) * s.c.Ver
					}
				}
			case mPrep, mCommit:
				S := g.slot(int(e.slot))
				if i == g.lead && int(e.slot) > g.last[e.a] {
					g.last[e.a] = int(e.slot)
				}
				if (e.typ == mPrep && S.sc[i]) || S.done[i] {
					continue // quorum already reached: dropped unverified
				}
				w = s.c.Ver
			case mVC, mVote:
				w = 2e-6
				if e.typ == mVC {
					w = s.c.Ver
				}
			case mQC:
				w = s.c.Pair
			case mLearn:
				w = float64(g.q)*s.c.Ver + float64(g.slot(int(e.slot)).txs)*s.c.Ver
			case mMini:
				w = float64(g.q) * s.c.Ver
				if s.c.Audit {
					w += float64(g.slot(int(e.slot)).txs) * s.c.Ver
				}
			case mNV:
				w = float64(s.pipe()*g.q+1) * s.c.Ver
			case mCred:
				w = float64(s.bun[e.slot].n) * s.c.Ver
			case mAckB:
				w = s.c.Ver + 2e-6*float64(len(s.abat[e.slot]))
			case mAck:
				if len(s.ackOf[e.g][e.slot]) < s.grp[s.c.G].q {
					w = s.c.Ver
				}
			case mState:
				w = e.size * s.c.Hash
			case mFinal:
				w = float64(s.grp[s.c.G].q) * s.c.Ver
			}
			s.cpu[e.to] = math.Max(t, s.cpu[e.to]) + w/s.c.Cores
			s.bc[e.to] += w / s.c.Cores
			e.t = s.cpu[e.to]
			e.done = true
			if e.typ == mBlock && e.a >= 0 { // cut-through: relay on receipt, before verification
				tt := s.now
				s.now = t
				if s.nr[e.to] { // its children notice, report it and are served by the leader
					if int(e.a)*s.c.Fan+1 < len(g.mem) {
						s.push(Ev{t: s.now + 4*s.c.Delay, to: g.mem[g.lead], g: e.g, slot: e.slot, typ: mTick, done: true, a: e.a + 10, size: e.size, v: g.view})
					}
				} else {
					s.fwdTo(g, e.to, int(e.a), int(e.slot), e.size)
				}
				s.now = tt
			}
			if e.typ == mMini && e.v > 0 {
				R, _ := s.roots(g, int(e.slot), 0)
				x := R + (int(e.v)-1)*s.c.Fan
				if (s.wh[e.to] || s.nr[e.to]) && x < s.c.KG { // a child reports it, another holder serves the children
					s.push(Ev{t: t + 4*s.c.Delay, to: e.to, g: e.g, slot: e.slot, typ: mTick, done: true, a: -10, v: e.v - 1, size: e.size})
					if gl := s.grp[s.c.G]; s.c.Reorder && !gl.blame[i] {
						s.push(Ev{t: t + 4*s.c.Delay, g: int32(s.c.G), typ: mTick, done: true, a: -7, to: e.to, slot: int32(i*len(gl.mem) + s.gpos(g.id, int(e.slot), x))})
					}
				} else {
					tt := s.now
					s.now = t
					s.miniKids(e.to, g, int(e.slot), int(e.v)-1, e.size)
					s.now = tt
				}
			}
			if e.typ == mLearn {
				tt := s.now
				s.now = t
				s.relayLearner(g, e.to, s.base(g)-g.slots[e.slot].nd+int(e.a), int(e.slot))
				s.now = tt
			}
			s.push(e)
			continue
		}
		if e.typ == mTick {
			if e.a == -8 {
				s.miniKids(e.to, s.grp[e.g], int(e.slot), int(e.v), e.size)
			} else if e.a == -9 {
				s.mini(e.to, s.grp[e.g], int(e.slot), int(e.v), e.size)
			} else if e.a == -10 {
				gl, g := s.grp[s.c.G], s.grp[e.g]
				h := g.mem[g.lead]
				for k := 0; k < 20; k++ {
					if i := s.r.Intn(len(gl.mem)); s.got[i][e.g][e.slot] && !s.silent[gl.mem[i]] && !s.wh[gl.mem[i]] && !s.nr[gl.mem[i]] {
						h = gl.mem[i]
						break
					}
				}
				s.miniKids(h, g, int(e.slot), int(e.v), e.size)
			} else if e.a == -5 {
				g := s.grp[e.g]
				s.silent[g.mem[g.lead]] = true
				s.deadAt[g.mem[g.lead]] = s.now
			} else if e.a == -6 {
				s.viewChange(s.grp[e.g])
			} else if e.a == -7 {
				g := s.grp[e.g]
				g.blame[int(e.slot)/len(g.mem)], g.blame[int(e.slot)%len(g.mem)] = true, true
			} else if e.a == -3 {
				b := s.bun[e.slot]
				s.send(e.to, s.grp[b.dst].mem[s.grp[b.dst].lead], float64(b.n)*s.c.CredB+s.c.ProofB, Ev{g: int32(b.dst), slot: e.slot, typ: mCred})
			} else if e.a == -4 {
				i := int(e.slot)
				gl := s.grp[s.c.G]
				s.send(e.to, gl.mem[gl.lead], 164+130*float64(len(s.pend[i])), Ev{g: int32(s.c.G), typ: mAckB, a: int32(i), slot: int32(len(s.abat))})
				s.abat = append(s.abat, s.pend[i])
				s.pend[i] = nil
			} else if e.a == -2 {
				s.grp[e.g].wait = false
				if s.c.Proto != "hier" {
					s.nextFlat(s.grp[e.g])
				} else {
					s.nextMini(s.grp[e.g])
				}
			} else if e.a >= 10 {
				g := s.grp[e.g]
				if s.c.Reorder { // one report moves both the reported and the reporting member
					if i := g.at(int(e.slot), int(e.a-10)); s.nr[g.mem[i]] {
						g.blame[i] = true
						g.blame[g.at(int(e.slot), int(e.a-10)*s.c.Fan+1)] = true
					}
				}
				s.fwdTo(g, e.to, int(e.a-10), int(e.slot), e.size)
			} else {
				s.tryGlobal()
			}
			continue
		}
		g := s.grp[e.g]
		sl := int(e.slot)
		if e.typ == mPrep || e.typ == mCommit || e.typ == mBlock {
			if _, ok := g.idx[e.to]; !ok {
				continue
			}
		}
		switch e.typ {
		case mFetch:
			s.fetch(g, g.idx[e.to], sl, int(e.a))
		case mReq:
			gl := s.grp[s.c.G]
			i, j := int(e.a), gl.idx[e.to]
			if s.got[j][e.g][e.slot] && !s.wh[e.to] {
				size := 300 + 64*float64(g.q)
				if s.c.Audit {
					size += s.sB(g.slots[sl])
				}
				s.send(e.to, gl.mem[i], size, Ev{g: e.g, slot: e.slot, typ: mMini, a: e.a})
			}
		case mNV:
			g.nv++
			if g.nv == g.q-1 {
				s.newView(g)
			}
		case mCred:
			if !s.bun[e.slot].got {
				s.bun[e.slot].got = true
				g.inbox = append(g.inbox, int(e.slot))
			}
		case mAckB:
			for _, x := range s.abat[e.slot] {
				s.ack(int(e.a), x[0], x[1])
			}
		case mAck:
			s.ack(int(e.a), e.g, e.slot)
		case mState:
			k := [2]int32{e.g, e.a}
			s.chunks[k]++
			if s.chunks[k] == nChunk {
				s.nready[e.g]++
				if s.nready[e.g] == g.q {
					for x := range s.recT {
						if int32(s.recT[x][0]) == e.g {
							s.recT[x][2] = s.now
						}
					}
					s.nextMini(g)
				}
			}
		case mBlock:
			s.accept(g, g.idx[e.to], sl)
		case mPrep:
			i := g.idx[e.to]
			g.slot(sl).prep[i]++
			s.check(g, i, sl)
		case mCommit:
			i := g.idx[e.to]
			g.slot(sl).com[i]++
			s.check(g, i, sl)
		case mVote:
			s.hsCount(g, sl, e.a)
		case mQC:
			i := g.idx[e.to]
			if e.a == 3 {
				s.commit(g, i, sl)
			} else {
				s.hsVote(g, i, sl, e.a+1)
			}
		case mVC:
			S := g.slot(sl)
			S.vc++
			if S.vc == g.q {
				s.propose(g, sl, s.blockB()+64*float64(g.q))
			}
		case mLearn:
			for len(s.nlearn) <= sl {
				s.nlearn = append(s.nlearn, 0)
				s.learnT = append(s.learnT, 0)
			}
			s.nlearn[sl]++
			if s.nlearn[sl] == int(math.Ceil(0.95*float64(len(g.learn)))) {
				s.learnT[sl] = s.now - g.slots[sl].start
			}
		case mMini:
			i := int(e.a)
			gl := s.grp[s.c.G]
			if s.c.Avail {
				if s.got[i][e.g][e.slot] {
					continue
				}
				s.got[i][e.g][e.slot] = true
				if i == gl.lead {
					s.ack(i, e.g, e.slot)
				} else if s.c.AckT > 0 {
					s.work(e.to, s.c.BlsSign)
					if len(s.pend[i]) == 0 {
						s.push(Ev{t: s.now + s.c.AckT, to: e.to, g: int32(s.c.G), slot: int32(i), typ: mTick, done: true, a: -4})
					}
					s.pend[i] = append(s.pend[i], [2]int32{e.g, e.slot})
				} else {
					s.send(e.to, gl.mem[gl.lead], voteB, Ev{g: e.g, slot: e.slot, typ: mAck, a: int32(i)})
				}
			}
			s.got[i][e.g][e.slot] = true
			if i == gl.lead && !s.c.Avail {
				s.ready[e.g][e.slot] = true
				s.tryGlobal()
			}
			for n := len(gl.slots) - 1; n >= 0 && n >= len(gl.slots)-2-s.c.GPipe; n-- {
				if gl.slots[n].phase[i] == 1 && !gl.slots[n].have[i] {
					s.accept(gl, i, n)
				}
			}
		case mFinal:
			if sl+1 > g.fin {
				g.fin = sl + 1
			}
			s.nextMini(g)
		}
	}
}

// the global leader references a mini-block once f_G + 1 members have acknowledged it
func (s *Sim) ack(i int, g, slot int32) {
	if s.inclu[g][slot] {
		return
	}
	s.ackOf[g][slot] = append(s.ackOf[g][slot], int32(i))
	need := s.grp[s.c.G].f + 1
	if s.c.ATree { // the certificate needs f+1; the leader waits until a quorum holds the data
		need = s.grp[s.c.G].q
	}
	if len(s.ackOf[g][slot]) == need {
		s.ready[g][slot] = true
		s.tryGlobal()
	}
}

func (s *Sim) mkGroup(id int, mem []int32) *Group {
	g := &Group{id: id, mem: mem, idx: map[int32]int{}, txs: s.c.Txs, last: make([]int, len(mem)), blame: make([]bool, len(mem))}
	for i, m := range mem {
		g.idx[m] = i
	}
	g.f, g.q = mkQ(len(mem))
	if s.c.LQ == "half" && s.c.Proto == "hier" && id != s.c.G {
		g.f, g.q = (len(mem)-1)/2, len(mem)/2+1
	}
	k := int(math.Round(s.c.Silent * float64(len(mem))))
	if k > g.f {
		k = g.f
	}
	for _, i := range s.r.Perm(len(mem) - 1)[:k] {
		s.silent[mem[i+1]] = true // leader (index 0) is live unless BadLead
	}
	if s.c.NoRelay > 0 {
		k := int(math.Min(float64(g.f), math.Round(s.c.NoRelay*float64(len(mem)))))
		for _, i := range s.r.Perm(len(mem) - 1)[:k] {
			s.nr[mem[i+1]] = true
		}
	}
	if s.c.Withhold > 0 {
		k := int(math.Round(s.c.Withhold * float64(len(mem))))
		if k > g.f {
			k = g.f
		}
		for _, i := range s.r.Perm(len(mem) - 1)[:k] {
			s.wh[mem[i+1]] = true
		}
	}
	return g
}

func main() {
	var c Cfg
	if err := json.NewDecoder(os.Stdin).Decode(&c); err != nil {
		panic(err)
	}
	s := &Sim{c: c, r: rand.New(rand.NewSource(c.Seed))}
	s.up, s.down, s.cpu, s.silent = make([]float64, c.N), make([]float64, c.N), make([]float64, c.N), make([]bool, c.N)
	s.wh = make([]bool, c.N)
	s.nr = make([]bool, c.N)
	s.deadAt = map[int32]float64{}
	s.bu, s.bd, s.bc = make([]float64, c.N), make([]float64, c.N), make([]float64, c.N)
	s.pend = make([][][2]int32, c.KG)
	s.chunks = map[[2]int32]int{}
	s.nextRef = make([]int32, c.G+1)
	s.lastProg, s.maxFin, s.reass, s.nready = make([]int, c.G+1), make([]int, c.G+1), make([]int, c.G+1), make([]int, c.G+1)
	for g := 0; g <= c.G; g++ {
		s.ackOf = append(s.ackOf, map[int32][]int32{})
		s.inclu = append(s.inclu, map[int32]bool{})
	}
	for i := 0; i < c.KG; i++ {
		s.inflight = append(s.inflight, map[[2]int32]bool{})
	}
	p := make([]int32, c.N)
	for i, v := range s.r.Perm(c.N) {
		p[i] = int32(v)
	}
	out := map[string]any{}
	if c.Proto != "hier" {
		k := c.N
		if c.Proto == "edr" || c.K > 0 {
			k = c.K
		}
		g := s.mkGroup(0, p[:k])
		g.learn = p[k:]
		s.grp = []*Group{g}
		if c.Rate > 0 { // open loop: latency from arrival to the first in-order commit that a client can trust
			g.rate = c.Rate
			s.nextFlat(g)
			s.run()
			hi, ev, wl := 0.0, 0.0, 0.0
			sp := []spread{}
			for _, S := range g.slots[:s.next] {
				if S.doneT == 0 {
					break
				}
				hi = math.Max(hi, S.doneT)
				if hi >= c.Horizon/4 {
					ev += float64(S.txs)
					wl += float64(S.txs) * (hi - S.arr + c.Delay)
					sp = append(sp, spread{hi - S.arr + c.Delay, float64(S.txs) / 2 / g.rate, float64(S.txs)})
				}
			}
			out["otps"], out["olat"], out["lead_up"] = ev/(c.Horizon*3/4), wl/ev, s.bu[g.mem[g.lead]]/s.now
			tail(sp, out)
			b, _ := json.Marshal(out)
			fmt.Println(string(b))
			return
		}
		for s.next = 1; s.next < c.Pipe && s.next < c.Blocks; s.next++ {
		}
		for i := 0; i < s.next; i++ {
			s.startSlot(g, i)
		}
		s.run()
		last := g.slots[c.Blocks-1]
		L := []float64{}
		for _, S := range g.slots[:c.Blocks] {
			L = append(L, S.doneT-S.start+c.Delay)
		}
		m := 0.0
		for _, x := range L {
			m += x
		}
		out["tps"] = float64(c.Blocks*c.Txs) / last.doneT
		out["lat"] = m / float64(len(L))
		if c.Pipe > 1 { // steady state: without the first quarter and without the drain at the end
			D := []float64{}
			hi := 0.0
			for _, S := range g.slots[:c.Blocks] { // in-order commit times
				hi = math.Max(hi, S.doneT)
				D = append(D, hi)
			}
			a, b := c.Blocks/4, c.Blocks-c.Pipe-1
			out["tps"] = float64((b-a)*c.Txs) / (D[b] - D[a])
			m = 0
			for x := a; x <= b; x++ {
				m += D[x] - g.slots[x].start
			}
			out["lat"] = m/float64(b-a+1) + c.Delay
		}
		if len(s.learnT) > 0 {
			q := 0.0
			for _, x := range s.learnT {
				q += x
			}
			out["learn95"] = q / float64(len(s.learnT))
		}
		out["msgsPerBlock"] = float64(s.msgs) / float64(c.Blocks)
		out["MBPerBlock"] = s.bytes / float64(c.Blocks) / 1e6
	} else {
		o := 0
		for g := 0; g < c.G; g++ {
			G := s.mkGroup(g, p[o:o+c.K])
			o += c.K
			s.grp = append(s.grp, G)
			s.ready = append(s.ready, map[int32]bool{})
		}
		gl := s.mkGroup(c.G, p[o:o+c.KG])
		o += c.KG
		s.grp = append(s.grp, gl)
		rest := p[o:]
		s.pool = rest
		z := 0.0
		for g := 0; g < c.G; g++ {
			z += math.Pow(float64(g+1), -c.Zipf)
		}
		for g := 0; g < c.G; g++ {
			s.grp[g].rate = c.Rate * math.Pow(float64(g+1), -c.Zipf) / z
		}
		for i, v := range rest {
			G := s.grp[i%c.G]
			G.learn = append(G.learn, v)
		}
		for i := 0; i < c.KG; i++ {
			mm := make([]map[int32]bool, c.G)
			for j := range mm {
				mm[j] = map[int32]bool{}
			}
			s.got = append(s.got, mm)
		}
		for g := 0; g < c.G; g++ {
			if g >= c.G-c.DeadGrp && c.FailAt == 0 {
				for _, m := range s.grp[g].mem {
					s.silent[m] = true
				}
				continue
			}
			if c.Rate > 0 {
				s.nextMini(s.grp[g])
			} else {
				s.startSlot(s.grp[g], 0)
				s.nextMini(s.grp[g])
			}
		}
		s.push(Ev{t: c.Timeout, typ: mTick, done: true, a: -1, to: gl.mem[0]})
		if c.LFailAt > 0 {
			ids := []int{}
			for g := 0; g < c.LFail; g++ {
				ids = append(ids, g)
			}
			if c.GLFail {
				ids = append(ids, c.G)
			}
			for _, g := range ids {
				s.push(Ev{t: c.LFailAt, g: int32(g), typ: mTick, done: true, a: -5, to: s.grp[g].mem[0]})
				s.push(Ev{t: c.LFailAt + c.LTime, g: int32(g), typ: mTick, done: true, a: -6, to: s.grp[g].mem[0]})
			}
		}
		if c.FalseRep {
			for _, g := range s.grp {
				hon, bad := []int{}, []int{}
				for i, m := range g.mem {
					if s.nr[m] {
						bad = append(bad, i)
					} else if i != g.lead {
						hon = append(hon, i)
					}
				}
				for k, i := range bad { // each reports one honest member that holds a relay position
					s.push(Ev{t: 1 + 0.2*float64(k), g: int32(g.id), typ: mTick, done: true, a: -7, to: g.mem[i], slot: int32(i*len(g.mem) + hon[k])})
				}
			}
		}
		s.run()
		// steady state: drop the first quarter of finalised mini-blocks
		n := len(s.finTimes)
		w := n / 4
		out["fetches"] = s.fetches
		if c.Cross > 0 {
			x := 0.0
			for _, v := range s.comp[n/2:] {
				x += v
			}
			out["ltps"] = x / (s.finTimes[n-1] - s.finTimes[n/2-1])
			out["xlat"] = s.xl / s.xn
			if s.rn > 0 {
				out["refundLat"] = s.rl / s.rn
			}
		}
		// busiest links and processors of the global layer, as shares of the elapsed time
		out["glUp"], out["glDown"], out["glCpu"] = s.bu[gl.mem[gl.lead]]/s.now, s.bd[gl.mem[gl.lead]]/s.now, s.bc[gl.mem[gl.lead]]/s.now
		out["locUp"] = s.bu[s.grp[0].mem[s.grp[0].lead]] / s.now
		if len(s.recT) > 0 {
			out["rec"] = s.recT
		}
		if c.Horizon > 0 { // open loop or recovery: per-second series and event-weighted latency
			t0 := c.Horizon / 4
			ev, wl, hot, hw := 0.0, 0.0, 0.0, 0.0
			ser := make([]float64, int(c.Horizon)+1)
			sp := []spread{}
			for i, t := range s.finTimes {
				ser[int(t)] += float64(s.fw[i])
				if t < t0 {
					continue
				}
				ev += float64(s.fw[i])
				wl += float64(s.fw[i]) * (s.lat[i] + c.Delay)
				if c.Rate > 0 {
					sp = append(sp, spread{s.lat[i] + c.Delay, float64(s.fw[i]) / 2 / s.grp[s.fg[i]].rate, float64(s.fw[i])})
				}
				if s.fg[i] == 0 {
					hot += float64(s.fw[i])
					hw += float64(s.fw[i]) * (s.lat[i] + c.Delay)
				}
			}
			out["otps"] = ev / (c.Horizon - t0)
			if c.LFailAt > 0 { // longest pause in finality around the failure
				prev := make([]float64, c.G)
				gap := make([]float64, c.G)
				for i, t := range s.finTimes {
					g := s.fg[i]
					if t > c.LFailAt && t-prev[g] > gap[g] {
						gap[g] = t - prev[g]
					}
					prev[g] = t
				}
				hit, rest := 0.0, 0.0
				for g, v := range gap {
					if g < c.LFail {
						hit = math.Max(hit, v)
					} else {
						rest = math.Max(rest, v)
					}
				}
				out["gapHit"], out["gapRest"] = hit, rest
			}
			if len(sp) > 0 {
				tail(sp, out)
			}
			out["olat"] = wl / ev
			out["hotlat"] = hw / hot
			out["series"] = ser
		}
		m := 0.0
		for _, x := range s.lat[w:] {
			m += x
		}
		out["tps"] = float64((n-w)*c.Txs) / (s.finTimes[n-1] - s.finTimes[w-1])
		out["lat"] = m/float64(n-w) + c.Delay
		q := 0.0
		for _, x := range s.localLat {
			q += x
		}
		out["localLat"] = q/float64(len(s.localLat)) + c.Delay
		out["msgsPerBlock"] = float64(s.msgs) / float64(n)
		out["MBPerBlock"] = s.bytes / float64(n) / 1e6
	}
	b, _ := json.Marshal(out)
	fmt.Println(string(b))
}
