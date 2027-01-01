package interp

import (
	"crypto/rand"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// std/signal and std/rand (specs/runtime RI1, RI2), as the hosted
// runtime's rt_signal.c and rt_rand.c do them.
//
// Each interpreted program shares one signal state across its threads.
// Concurrent test runs must not share dispositions or pending signals.
// A caught signal is recorded as a bit; os/signal delivers
// to a channel that one goroutine turns into bits.
//
// The interpreter is a Go program, and the Go runtime has its own way
// with signals: left alone it ends the program on Interrupt, Terminate
// and Hangup, as the system does, writes a stack dump on Quit, and lets
// User1, User2 and Pipe pass, where the system would end the program.
// When the interpreted program is all the process is for (`kern run`,
// SetOwnsProcess) the interpreter gives those four the system's default
// (specs/runtime RM6). Quit, User1 and User2 it asks for, and one that
// the program neither catches nor ignores ends the process by that
// signal; Pipe cannot be asked for (see below), so it is the program's
// own raise of it that ends the process. An embedded self-raise never sends
// an OS signal to the host or other tests.
//
// An ignored signal is one the interpreter receives and drops, not one
// the system discards: a disposition of "ignored" set in the system
// would pass to every child, which std/process promises a child does not
// see. And the Go runtime keeps a Pipe signal that another process
// sends, whatever was asked: a program sees its own raise of Pipe, and a
// write to a closed pipe or socket is an error here as it is natively.

var sigNumbers = [...]syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGPIPE, syscall.SIGCHLD}

type signalState struct {
	mu      sync.Mutex
	drop    [len(sigNumbers)]chan os.Signal // independent ignore subscriptions
	live    bool
	held    uint32
	pending uint32
	ignored uint32 // the signals the program ignores
	ch      chan os.Signal
	wake    chan struct{}
	own     bool           // the program owns the process's signals
	dflt    chan os.Signal // the signals asked for so as to give them the system's default
	// pipe is the runtime's signal pipe (rt_signal.c): a byte is written
	// for every arrival recorded, so that its read end is readable while
	// one waits and a Poller can watch it (specs/std-streams R9). It is
	// made at the first catch and kept until this run ends.
	pipe    [2]int
	hasPipe bool
}

// sigNote writes the byte that says "look at the bits"; a full pipe
// already says it. The caller holds sigs.mu.
func (sigs *signalState) sigNote() {
	if sigs.hasPipe {
		_, _ = syscall.Write(sigs.pipe[1], []byte{0})
	}
}

// sigDrain empties the pipe. The caller holds sigs.mu.
func (sigs *signalState) sigDrain() {
	if !sigs.hasPipe {
		return
	}
	var buf [64]byte
	for {
		n, err := syscall.Read(sigs.pipe[0], buf[:])
		if n <= 0 || err != nil {
			return
		}
	}
}

// signalFD is the runtime's kern_signal_fd: a descriptor of the program's
// that stands for the pipe's read end, the same one every time.
func signalFD(it *Interp, _ []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	sigs.mu.Lock()
	ok, fd := sigs.hasPipe, sigs.pipe[0]
	sigs.mu.Unlock()
	if !ok {
		return i32Val(-1)
	}
	it.sh.sigSockOnce.Do(func() {
		it.sh.sigSock = it.addSock(&sock{raw: fd, hasRaw: true, signal: true})
	})
	return i32Val(int32(it.sh.sigSock))
}

// sigFatal are the signals whose default the interpreter must supply:
// the Go runtime's own default for them is not the system's.
var sigFatal = []os.Signal{syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGQUIT}

// defaultSignals makes the system's default the default of the signals
// the Go runtime would treat otherwise, for a program that owns the
// process.
func defaultSignals(sh *sharedState) {
	sigs := &sh.signals
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	if sigs.dflt == nil {
		sigs.dflt = make(chan os.Signal, 64)
		go sigs.receiveSignals(sigs.dflt, true)
	}
	sigs.own = true
	signal.Notify(sigs.dflt, sigFatal...)
}

// receiveSignals decides the disposition once per delivery. Signals with
// an interpreter-supplied default stay on sigs.dflt even during a catch.
// A second subscription could classify the same signal as fatal after
// the first subscription woke the waiter and the catch closed.
func (sigs *signalState) receiveSignals(ch <-chan os.Signal, defaults bool) {
	for s := range ch {
		sigs.mu.Lock()
		fatal := false
		for i, n := range sigNumbers {
			if s == n {
				if sigs.held&(1<<i) != 0 {
					sigs.recordSignal(i)
				} else {
					fatal = defaults && sigs.own && sigs.ignored&(1<<i) == 0
				}
				break
			}
		}
		sigs.mu.Unlock()
		if fatal {
			dieBySignal(s.(syscall.Signal))
		}
	}
}

// recordSignal wakes both pollers and direct waiters. The caller holds sigs.mu.
func (sigs *signalState) recordSignal(i int) {
	sigs.pending |= 1 << i
	sigs.sigNote()
	select {
	case sigs.wake <- struct{}{}:
	default:
	}
}

// dieBySignal ends the process as the system's default for the signal
// does: the signal gets that default back from the Go runtime and is
// sent. Should that fail, the process exits with the status a shell
// gives a program a signal ended.
func dieBySignal(sig syscall.Signal) {
	signal.Reset(sig)
	if setSigDefault(sig) == nil && syscall.Kill(syscall.Getpid(), sig) == nil {
		time.Sleep(time.Second) // the signal ends the process before this returns
	}
	os.Exit(128 + int(sig))
}

// ownDefault reports whether the signal is one whose default the
// interpreter itself supplies for this program. Such a signal is always
// asked for through sigs.dflt, and ignoring it is a bit the reader of
// that channel consults: no change of what the Go runtime is asked
// leaves a moment in which the signal would pass.
func (sigs *signalState) ownDefault(sig syscall.Signal) bool {
	if !sigs.own {
		return false
	}
	for _, s := range sigFatal {
		if s == sig {
			return true
		}
	}
	return false
}

func init() {
	for k, v := range map[string]func(*Interp, []Value, callCtx) []Value{
		"signal_open":  signalOpen,
		"signal_catch": signalCatch,
		"signal_close": signalClose,
		"signal_set":   signalSet,
		"signal_wait":  signalWait,
		"signal_raise": signalRaise,
		"signal_fd":    signalFD,
		"rand_fill":    randFill,
	} {
		intrinsics[k] = v
	}
}

// Stop only this run's subscriptions. Reset would also remove another
// interpreter's notification for the same OS signal.
func releaseSignals(sh *sharedState) {
	sigs := &sh.signals
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	sigs.held, sigs.ignored, sigs.pending, sigs.live, sigs.own = 0, 0, 0, false, false
	for i, ch := range sigs.drop {
		if ch != nil {
			signal.Stop(ch)
			sigs.drop[i] = nil
		}
	}
	if sigs.ch != nil {
		signal.Stop(sigs.ch)
		close(sigs.ch)
		sigs.ch = nil
	}
	if sigs.dflt != nil {
		signal.Stop(sigs.dflt)
		close(sigs.dflt)
		sigs.dflt = nil
	}
	if sigs.hasPipe {
		for _, fd := range sigs.pipe {
			_ = syscall.Close(fd)
		}
		sigs.hasPipe = false
	}
}

func signalOpen(it *Interp, _ []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	if sigs.live {
		return i32Val(-int32(syscall.EBUSY))
	}
	if !sigs.hasPipe {
		var p [2]int
		if err := syscall.Pipe(p[:]); err != nil {
			return i32Val(-int32(errnoOf(err)))
		}
		for _, fd := range p {
			syscall.CloseOnExec(fd)
			_ = syscall.SetNonblock(fd, true)
		}
		sigs.pipe, sigs.hasPipe = p, true
	}
	sigs.live = true
	if sigs.ch == nil {
		sigs.ch = make(chan os.Signal, 64)
		sigs.wake = make(chan struct{}, 1)
		go sigs.receiveSignals(sigs.ch, false)
	}
	return i32Val(0)
}

func signalCatch(it *Interp, a []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	i := int(u64(a[0]))
	if i < 0 || i >= len(sigNumbers) {
		return i32Val(-int32(syscall.EINVAL))
	}
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	if sigs.held&(1<<i) != 0 {
		return i32Val(0)
	}
	if !sigs.ownDefault(sigNumbers[i]) {
		signal.Notify(sigs.ch, sigNumbers[i])
	}
	sigs.held |= 1 << i
	return i32Val(0)
}

func signalClose(it *Interp, _ []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	// a signal goes back to what it was: dropped, when the program had
	// ignored it (its ignore subscription remains), else the Go runtime's default
	if sigs.ch != nil {
		signal.Stop(sigs.ch)
	}
	sigs.held, sigs.pending, sigs.live = 0, 0, false
	sigs.sigDrain()
	return nil
}

func signalSet(it *Interp, a []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	i, how := int(u64(a[0])), int32(a[1].(Int).Bits)
	if i < 0 || i >= len(sigNumbers) || how < 0 || how > 1 {
		return i32Val(-int32(syscall.EINVAL))
	}
	sigs.mu.Lock()
	defer sigs.mu.Unlock()
	if sigs.held&(1<<i) != 0 {
		return i32Val(-int32(syscall.EBUSY))
	}
	if how == 1 {
		sigs.ignored |= 1 << i
		if !sigs.ownDefault(sigNumbers[i]) && sigs.drop[i] == nil {
			sigs.drop[i] = make(chan os.Signal, 1)
			signal.Notify(sigs.drop[i], sigNumbers[i])
		}
	} else {
		sigs.ignored &^= 1 << i
		if sigs.drop[i] != nil {
			signal.Stop(sigs.drop[i])
			sigs.drop[i] = nil
		}
	}
	return i32Val(0)
}

// signalWait returns the first recorded signal of the mask, in Signal's
// order, and forgets it; it waits for one, at most the given time when
// timed.
func signalWait(it *Interp, a []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	mask := uint32(a[0].(Int).Bits)
	timed := bool(a[2].(Bool))
	var end time.Time
	if timed {
		end = time.Now().Add(time.Duration(min(a[1].(Int).Bits, uint64(1<<62))))
	}
	for {
		if code, ok := it.terminated(); ok {
			panic(exitCode(code))
		}
		sigs.mu.Lock()
		for i := range sigNumbers {
			if bit := uint32(1) << i; sigs.pending&mask&bit != 0 {
				sigs.pending &^= bit
				sigs.mu.Unlock()
				return i64Val(int64(i))
			}
		}
		// Nothing wanted is recorded, which is to say nothing is: one
		// Signals exists at a time and its mask is every signal held. The
		// pipe is emptied, so that it is readable only for an arrival
		// recorded from here on. The lock that guards the record also
		// guards the byte written for it, so no arrival lies between
		// this look and the emptying.
		sigs.sigDrain()
		wake := sigs.wake
		sigs.mu.Unlock()
		if !timed {
			select {
			case <-wake:
			case <-it.sh.fatalCh:
			}
			continue
		}
		left := time.Until(end)
		if left <= 0 {
			return i64Val(timedOut)
		}
		t := time.NewTimer(left)
		select {
		case <-wake:
		case <-t.C:
		case <-it.sh.fatalCh:
		}
		t.Stop()
	}
}

func signalRaise(it *Interp, a []Value, _ callCtx) []Value {
	sigs := &it.sh.signals
	i := int(u64(a[0]))
	if i < 0 || i >= len(sigNumbers) {
		return i32Val(-int32(syscall.EINVAL))
	}
	sigs.mu.Lock()
	// Apply a self-raise under the current disposition. Going through
	// os/signal could deliver it after the catch closed or ignore was reset.
	if sigs.held&(1<<i) != 0 {
		sigs.recordSignal(i)
		sigs.mu.Unlock()
		return i32Val(0)
	}
	ignored := sigs.ignored&(1<<i) != 0
	own := sigs.own
	sigs.mu.Unlock()
	if ignored || sigNumbers[i] == syscall.SIGCHLD {
		return i32Val(0)
	}
	if own {
		dieBySignal(sigNumbers[i])
	}
	// An embedded program must not signal its host. Propagate a fatal
	// disposition to every thread and distinguish it from an explicit exit.
	code := exitCode(128 + int(sigNumbers[i]))
	it.endProgram(code, true)
	status, _ := it.terminated()
	panic(exitCode(status))
}

// Signaled distinguishes a fatal self-raise from an explicit exit.
func (it *Interp) Signaled() bool { return it.sh.signaled.Load() }

// randFill fills the buffer from the system's generator in requests of at
// most 256 bytes, as the runtime does, so that testing.fail_random fails
// the same request in both engines.
func randFill(it *Interp, a []Value, _ callCtx) []Value {
	seq := byteSeq(acc(a[0]))
	buf := make([]byte, seq.length())
	for at := 0; at < len(buf); at += 256 {
		it.sh.mu.Lock()
		fail := it.sh.failRandom == 1
		if it.sh.failRandom > 0 {
			it.sh.failRandom--
		}
		it.sh.mu.Unlock()
		if fail {
			return i32Val(-int32(syscall.EIO))
		}
		if _, err := rand.Read(buf[at:min(at+256, len(buf))]); err != nil {
			return i32Val(-int32(syscall.EIO))
		}
	}
	seq.writeBytes(buf)
	return i32Val(0)
}
