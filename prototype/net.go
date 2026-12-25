// Transport: real TCP connections on one machine. The link rate and the delay are imposed on every message:
// first-in-first-out sending at rate BW, a one-way delay with random jitter, first-in-first-out receiving at rate BW.
package main

import (
	"bufio"
	"container/heap"
	"encoding/binary"
	"fmt"
	"io"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type outMsg struct {
	to int
	b  []byte
}
type inMsg struct {
	at   time.Time
	from int
	b    []byte
}
type inHeap []inMsg

func (h inHeap) Len() int           { return len(h) }
func (h inHeap) Less(i, j int) bool { return h[i].at.Before(h[j].at) }
func (h inHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *inHeap) Push(x any)        { *h = append(*h, x.(inMsg)) }
func (h *inHeap) Pop() any          { o := *h; x := o[len(o)-1]; *h = o[:len(o)-1]; return x }

type Net struct {
	c     *Conf
	id    int
	mu    sync.Mutex
	cv    *sync.Cond
	q     []outMsg
	in    inHeap
	wake  chan struct{}
	Out   chan *Msg
	sentB int64
	sentN int64
	dead  atomic.Bool   // a crashed validator sends nothing more
	late  time.Duration // largest lag of the sender behind its schedule
}

func newNet(c *Conf, id int) *Net {
	n := &Net{c: c, id: id, wake: make(chan struct{}, 1), Out: make(chan *Msg, 4096)}
	n.cv = sync.NewCond(&n.mu)
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", c.Port+id))
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			k, err := l.Accept()
			if err != nil {
				return
			}
			go n.reader(k)
		}
	}()
	go n.sender()
	go n.receiver()
	return n
}

func (n *Net) send(to int, b []byte) {
	n.mu.Lock()
	n.q = append(n.q, outMsg{to, b})
	n.mu.Unlock()
	n.cv.Signal()
}
func (n *Net) secs(bytes int) time.Duration {
	return time.Duration(float64(bytes) * 8 / n.c.BW * 1e9)
}
func (n *Net) sender() {
	con := map[int]net.Conn{}
	free := time.Now()
	for {
		n.mu.Lock()
		for len(n.q) == 0 {
			n.cv.Wait()
		}
		m := n.q[0]
		n.q = n.q[1:]
		n.mu.Unlock()
		if now := time.Now(); free.Before(now) {
			free = now
		}
		free = free.Add(n.secs(len(m.b)))
		time.Sleep(time.Until(free))
		if n.dead.Load() {
			continue
		}
		if d := time.Since(free); d > n.late {
			n.late = d
		}
		k := con[m.to]
		if k == nil {
			var err error
			if k, err = net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", n.c.Port+m.to), time.Second); err != nil {
				continue // the peer has stopped
			}
			con[m.to] = k
		}
		h := make([]byte, 16, 16+len(m.b))
		binary.LittleEndian.PutUint32(h, uint32(len(m.b)))
		binary.LittleEndian.PutUint32(h[4:], uint32(n.id))
		binary.LittleEndian.PutUint64(h[8:], uint64(free.UnixNano())) // the last bit left at this time
		if _, err := k.Write(append(h, m.b...)); err != nil {
			k.Close()
			delete(con, m.to)
			continue
		}
		n.sentB += int64(len(m.b))
		n.sentN++
	}
}
func (n *Net) reader(k net.Conn) {
	r := bufio.NewReaderSize(k, 1<<16)
	var h [16]byte
	rg := rand.New(rand.NewSource(time.Now().UnixNano()))
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return
		}
		l := binary.LittleEndian.Uint32(h[:])
		if l > 1<<27 {
			return
		}
		b := make([]byte, l)
		if _, err := io.ReadFull(r, b); err != nil {
			return
		}
		d := n.c.Delay * (1 + n.c.Jit*rg.ExpFloat64())
		at := time.Unix(0, int64(binary.LittleEndian.Uint64(h[8:]))).Add(time.Duration(d * 1e9))
		n.mu.Lock()
		heap.Push(&n.in, inMsg{at, int(binary.LittleEndian.Uint32(h[4:])), b})
		n.mu.Unlock()
		select {
		case n.wake <- struct{}{}:
		default:
		}
	}
}
func (n *Net) receiver() {
	free := time.Now()
	for {
		n.mu.Lock()
		w := time.Hour
		if len(n.in) > 0 {
			w = time.Until(n.in[0].at)
		}
		if w > 0 {
			n.mu.Unlock()
			t := time.NewTimer(w)
			select {
			case <-n.wake:
			case <-t.C:
			}
			t.Stop()
			continue
		}
		m := heap.Pop(&n.in).(inMsg)
		n.mu.Unlock()
		if free.Before(m.at) {
			free = m.at
		}
		free = free.Add(n.secs(len(m.b)))
		time.Sleep(time.Until(free))
		x, err := dec(m.b)
		if err != nil {
			continue
		}
		x.from = m.from
		n.Out <- x
	}
}
