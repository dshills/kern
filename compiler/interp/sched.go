package interp

import (
	"sort"
	"strings"
	"sync"
)

type schedState uint8

const (
	schedRunnable schedState = iota
	schedRunning
	schedBlocked
	schedBlockedTimed
	schedDone
)

const noSchedThread = ^uint64(0)

type schedThread struct {
	tid      uint64
	state    schedState
	waitKey  any
	timedOut bool
	wake     chan struct{}
}

// detSched is a deterministic cooperative scheduler for concurrency testing
// in the interpreter: at most one Kern thread runs at a time, switching at
// synchronization points (atomics, mutexes, condvars, park/unpark, spawn,
// join, yield) according to a seeded splitmix64 PRNG. When every remaining
// live thread is blocked on a non-timed synchronization primitive, it detects
// the deadlock immediately and raises an explicit trap.
type detSched struct {
	mu         sync.Mutex
	rng        uint64
	threads    map[uint64]*schedThread
	running    uint64
	deadlocked bool
	closed     bool
	fatalCh    chan struct{}
	doneCh     chan struct{}
	onDeadlock func()
}

func newDetSched(seed uint64, fatalCh chan struct{}, onDeadlock func()) *detSched {
	if seed == 0 {
		seed = 1
	}
	s := &detSched{
		rng:        seed,
		threads:    map[uint64]*schedThread{},
		running:    0,
		fatalCh:    fatalCh,
		doneCh:     make(chan struct{}),
		onDeadlock: onDeadlock,
	}
	s.threads[0] = &schedThread{tid: 0, state: schedRunning, wake: make(chan struct{}, 1)}
	return s
}

func (s *detSched) nextRandLocked() uint64 {
	s.rng += 0x9e3779b97f4a7c15
	z := s.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (s *detSched) isDeadlocked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deadlocked
}

// register adds a newly spawned child thread as runnable before its goroutine
// begins executing Kern instructions.
func (s *detSched) register(tid uint64) {
	s.mu.Lock()
	s.threads[tid] = &schedThread{tid: tid, state: schedRunnable, wake: make(chan struct{}, 1)}
	s.mu.Unlock()
}

// enter blocks a newly spawned goroutine until the scheduler dispatches it.
func (s *detSched) enter(tid uint64) {
	s.mu.Lock()
	th := s.threads[tid]
	s.mu.Unlock()
	if th == nil {
		return
	}
	select {
	case <-th.wake:
	case <-s.fatalCh:
	case <-s.doneCh:
	}
}

// exit marks a spawned thread finished and dispatches the next runnable thread.
func (s *detSched) exit(tid uint64) {
	s.mu.Lock()
	if th := s.threads[tid]; th != nil {
		th.state = schedDone
		th.waitKey = nil
	}
	if s.running == tid {
		s.running = noSchedThread
		s.dispatchLocked(noSchedThread)
	}
	s.mu.Unlock()
}

// finishMain terminates the scheduler when RunEntries returns on the main
// thread, releasing any detached threads waiting on the scheduler.
func (s *detSched) finishMain() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.doneCh)
	}
	if th := s.threads[0]; th != nil {
		th.state = schedDone
	}
	s.mu.Unlock()
}

// yield offers a scheduling point for tid. If another runnable thread is
// chosen, tid parks on its wake channel until re-dispatched.
func (s *detSched) yield(tid uint64) {
	s.mu.Lock()
	if s.deadlocked || s.closed {
		s.mu.Unlock()
		return
	}
	th := s.threads[tid]
	if th == nil {
		s.mu.Unlock()
		return
	}
	th.state = schedRunnable
	picked := s.dispatchLocked(tid)
	s.mu.Unlock()
	if picked == tid || picked == noSchedThread {
		return
	}
	select {
	case <-th.wake:
	case <-s.fatalCh:
	case <-s.doneCh:
	}
}

// blockOn parks tid waiting on key unless ready() is already true.
func (s *detSched) blockOn(tid uint64, key any, ready func() bool) {
	s.mu.Lock()
	if s.deadlocked || s.closed {
		s.mu.Unlock()
		return
	}
	if ready != nil && ready() {
		s.mu.Unlock()
		return
	}
	th := s.threads[tid]
	if th == nil {
		s.mu.Unlock()
		return
	}
	th.state = schedBlocked
	th.waitKey = key
	if s.running == tid {
		s.running = noSchedThread
	}
	s.dispatchLocked(noSchedThread)
	s.mu.Unlock()
	select {
	case <-th.wake:
	case <-s.fatalCh:
	case <-s.doneCh:
	}
}

// blockTimed parks tid waiting on key with timeout semantics. If no runnable
// thread remains, the scheduler deterministically wakes a timed waiter with
// woken=false instead of sleeping in wall-clock time.
func (s *detSched) blockTimed(tid uint64, key any, ready func() bool) bool {
	s.mu.Lock()
	if s.deadlocked || s.closed {
		s.mu.Unlock()
		return false
	}
	if ready != nil && ready() {
		s.mu.Unlock()
		return true
	}
	th := s.threads[tid]
	if th == nil {
		s.mu.Unlock()
		return false
	}
	th.state = schedBlockedTimed
	th.waitKey = key
	th.timedOut = false
	if s.running == tid {
		s.running = noSchedThread
	}
	s.dispatchLocked(noSchedThread)
	s.mu.Unlock()
	select {
	case <-th.wake:
	case <-s.fatalCh:
		return false
	case <-s.doneCh:
		return false
	}
	s.mu.Lock()
	woken := !th.timedOut
	s.mu.Unlock()
	return woken
}

// wake transitions every thread waiting on key back to runnable.
func (s *detSched) wake(key any) {
	s.mu.Lock()
	for _, th := range s.threads {
		if (th.state == schedBlocked || th.state == schedBlockedTimed) && th.waitKey == key {
			th.state = schedRunnable
			th.waitKey = nil
			th.timedOut = false
		}
	}
	s.mu.Unlock()
}

// dispatchLocked selects the next thread to run. If caller != noSchedThread
// and caller itself is picked, caller continues without touching its wake
// channel.
func (s *detSched) dispatchLocked(caller uint64) uint64 {
	if s.deadlocked || s.closed {
		return noSchedThread
	}
	var runnable []*schedThread
	var timed []*schedThread
	blocked := 0
	for _, th := range s.threads {
		switch th.state {
		case schedRunnable:
			runnable = append(runnable, th)
		case schedBlockedTimed:
			timed = append(timed, th)
		case schedBlocked:
			blocked++
		}
	}
	if len(runnable) > 0 {
		sort.Slice(runnable, func(i, j int) bool { return runnable[i].tid < runnable[j].tid })
		pick := runnable[s.nextRandLocked()%uint64(len(runnable))]
		pick.state = schedRunning
		s.running = pick.tid
		if pick.tid != caller {
			select {
			case pick.wake <- struct{}{}:
			default:
			}
		}
		return pick.tid
	}
	if len(timed) > 0 {
		sort.Slice(timed, func(i, j int) bool { return timed[i].tid < timed[j].tid })
		pick := timed[s.nextRandLocked()%uint64(len(timed))]
		pick.state = schedRunning
		pick.waitKey = nil
		pick.timedOut = true
		s.running = pick.tid
		select {
		case pick.wake <- struct{}{}:
		default:
		}
		return pick.tid
	}
	if blocked > 0 {
		s.deadlocked = true
		if s.onDeadlock != nil {
			go s.onDeadlock()
		}
	}
	return noSchedThread
}

// SetDetSched enables the deterministic cooperative concurrency scheduler with
// the given seed. Must be called before Run or RunEntries.
func (it *Interp) SetDetSched(seed uint64) {
	it.sh.sched = newDetSched(seed, it.sh.fatalCh, func() {
		tr := &Trap{Kind: "explicit", File: it.file}
		it.trapRecord(tr)
		it.fatalTrap(tr)
	})
}

// Deadlocked reports whether deterministic scheduling detected a deadlock.
func (it *Interp) Deadlocked() bool {
	return it.sh.sched != nil && it.sh.sched.isDeadlocked()
}

func (it *Interp) schedYield() {
	if s := it.sh.sched; s != nil {
		s.yield(it.tid)
		if code, ok := it.terminated(); ok {
			panic(exitCode(code))
		}
	}
}

func (it *Interp) schedWake(key any) {
	if s := it.sh.sched; s != nil {
		s.wake(key)
	}
}

// SetEnv sets or replaces an environment variable in this interpreter's
// process snapshot without mutating the host process environment.
func (it *Interp) SetEnv(key, val string) {
	it.sh.mu.Lock()
	defer it.sh.mu.Unlock()
	if it.sh.env == nil {
		it.sh.env = append([]string(nil), startEnv...)
	}
	prefix := key + "="
	for i, e := range it.sh.env {
		if strings.HasPrefix(e, prefix) {
			it.sh.env[i] = prefix + val
			return
		}
	}
	it.sh.env = append(it.sh.env, prefix+val)
}

func (it *Interp) envSlice() []string {
	it.sh.mu.Lock()
	env := it.sh.env
	it.sh.mu.Unlock()
	if env != nil {
		return env
	}
	return startEnv
}
