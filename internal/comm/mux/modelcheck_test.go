package mux

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"testing"
	"time"

	"noone/internal/comm/envelope"
)

type mcStreamPhase uint8

const (
	mcIdle mcStreamPhase = iota
	mcOpen
	mcHalfClosedLocal
	mcHalfClosedRemote
	mcReset
	mcSessionClosed
)

const (
	mcNumStreams       = 2
	mcMaxStreamCredit  = 2
	mcSessionBudgetCap = 3
)

type mcStreamState struct {
	phase    mcStreamPhase
	sendWin  int8
	recvWin  int8
	buffered int8
}

func (s mcStreamState) isActive() bool {
	return s.phase == mcOpen || s.phase == mcHalfClosedLocal || s.phase == mcHalfClosedRemote
}

type mcMuxState struct {
	sessionClosed  bool
	activeStreams  int8
	recvBudgetUsed int8
	streams        [mcNumStreams]mcStreamState
}

type mcActionKind uint8

const (
	mcActOpen mcActionKind = iota
	mcActLocalSend
	mcActPeerWindow
	mcActPeerData
	mcActPeerDataFIN
	mcActAppReadRefill
	mcActLocalCloseWrite
	mcActLocalCloseFull
	mcActPeerClose
	mcActReset
	mcActSessionClose
)

type mcAction struct {
	kind   mcActionKind
	stream int
	amount int8
}

func mcStep(cur mcMuxState, act mcAction) (mcMuxState, bool) {
	if cur.sessionClosed {
		return cur, false
	}

	if act.kind == mcActSessionClose {
		next := cur
		next.sessionClosed = true
		for i := range mcNumStreams {
			if next.streams[i].isActive() {
				next.recvBudgetUsed -= next.streams[i].buffered
				next.activeStreams--
				next.streams[i] = mcStreamState{phase: mcSessionClosed}
			}
		}
		return next, true
	}

	i := act.stream
	st := cur.streams[i]
	next := cur

	resetStream := func(targetPhase mcStreamPhase) (mcMuxState, bool) {
		next.recvBudgetUsed -= st.buffered
		next.activeStreams--
		next.streams[i] = mcStreamState{phase: targetPhase}
		return next, true
	}

	switch act.kind {
	case mcActOpen:
		if st.phase != mcIdle {
			return cur, false
		}
		next.activeStreams++
		next.streams[i] = mcStreamState{
			phase:    mcOpen,
			sendWin:  mcMaxStreamCredit,
			recvWin:  mcMaxStreamCredit,
			buffered: 0,
		}
		return next, true

	case mcActLocalSend:
		if (st.phase != mcOpen && st.phase != mcHalfClosedRemote) || act.amount <= 0 || st.sendWin < act.amount {
			return cur, false
		}
		st.sendWin -= act.amount
		next.streams[i] = st
		return next, true

	case mcActPeerWindow:
		if (st.phase != mcOpen && st.phase != mcHalfClosedRemote) || act.amount <= 0 {
			return cur, false
		}
		if int(st.sendWin)+int(act.amount) > mcMaxStreamCredit {
			// Protocol window-overflow guard triggers immediate stream reset.
			return resetStream(mcReset)
		}
		st.sendWin += act.amount
		next.streams[i] = st
		return next, true

	case mcActPeerData, mcActPeerDataFIN:
		if (st.phase != mcOpen && st.phase != mcHalfClosedLocal) || act.amount <= 0 {
			return cur, false
		}
		if act.amount > st.recvWin || int(next.recvBudgetUsed)+int(act.amount) > mcSessionBudgetCap {
			// Peer exceeded granted window or session receive budget: abort stream with reset.
			return resetStream(mcReset)
		}
		st.recvWin -= act.amount
		st.buffered += act.amount
		next.recvBudgetUsed += act.amount
		if act.kind == mcActPeerDataFIN {
			if st.phase == mcHalfClosedLocal && st.buffered == 0 {
				return resetStream(mcIdle)
			}
			st.phase = mcHalfClosedRemote
			st.recvWin = 0
		}
		next.streams[i] = st
		return next, true

	case mcActAppReadRefill:
		if !st.isActive() || st.buffered < act.amount || act.amount <= 0 {
			return cur, false
		}
		st.buffered -= act.amount
		next.recvBudgetUsed -= act.amount
		if st.phase == mcOpen || st.phase == mcHalfClosedLocal {
			st.recvWin += act.amount
		}
		next.streams[i] = st
		return next, true

	case mcActLocalCloseWrite:
		switch st.phase {
		case mcOpen:
			st.phase = mcHalfClosedLocal
			next.streams[i] = st
			return next, true
		case mcHalfClosedRemote:
			if st.buffered == 0 {
				return resetStream(mcIdle)
			}
			return cur, false
		default:
			return cur, false
		}

	case mcActLocalCloseFull:
		if !st.isActive() {
			return cur, false
		}
		return resetStream(mcIdle)

	case mcActPeerClose:
		switch st.phase {
		case mcOpen:
			st.phase = mcHalfClosedRemote
			st.recvWin = 0
			next.streams[i] = st
			return next, true
		case mcHalfClosedLocal:
			if st.buffered == 0 {
				return resetStream(mcIdle)
			}
			st.phase = mcHalfClosedRemote
			st.recvWin = 0
			next.streams[i] = st
			return next, true
		default:
			return cur, false
		}

	case mcActReset:
		if !st.isActive() {
			return cur, false
		}
		return resetStream(mcReset)

	default:
		return cur, false
	}
}

func allMuxActions() []mcAction {
	var actions []mcAction
	for s := range mcNumStreams {
		actions = append(actions,
			mcAction{kind: mcActOpen, stream: s},
			mcAction{kind: mcActLocalSend, stream: s, amount: 1},
			mcAction{kind: mcActLocalSend, stream: s, amount: 2},
			mcAction{kind: mcActPeerWindow, stream: s, amount: 1},
			mcAction{kind: mcActPeerWindow, stream: s, amount: 2},
			mcAction{kind: mcActPeerData, stream: s, amount: 1},
			mcAction{kind: mcActPeerData, stream: s, amount: 2},
			mcAction{kind: mcActPeerDataFIN, stream: s, amount: 1},
			mcAction{kind: mcActAppReadRefill, stream: s, amount: 1},
			mcAction{kind: mcActLocalCloseWrite, stream: s},
			mcAction{kind: mcActLocalCloseFull, stream: s},
			mcAction{kind: mcActPeerClose, stream: s},
			mcAction{kind: mcActReset, stream: s},
		)
	}
	actions = append(actions, mcAction{kind: mcActSessionClose})
	return actions
}

func verifyMuxStateInvariants(t *testing.T, st mcMuxState) {
	t.Helper()

	// (a) recvBudgetUsed == sum(streamBuffered) in every reachable state.
	var sumBuffered int8
	var sumActive int8
	for i := range mcNumStreams {
		s := st.streams[i]
		sumBuffered += s.buffered
		if s.isActive() {
			sumActive++
		} else if s.buffered != 0 || s.sendWin != 0 || s.recvWin != 0 {
			t.Fatalf("inactive stream %d (phase=%d) retained credits/buffer: %+v", i, s.phase, s)
		}

		// (c) Zero negative credit underflow or credit overflow.
		if s.sendWin < 0 || s.sendWin > mcMaxStreamCredit {
			t.Fatalf("stream %d sendWin out of bounds [0,%d]: %d (state=%+v)", i, mcMaxStreamCredit, s.sendWin, st)
		}
		if s.recvWin < 0 || s.recvWin > mcMaxStreamCredit {
			t.Fatalf("stream %d recvWin out of bounds [0,%d]: %d (state=%+v)", i, mcMaxStreamCredit, s.recvWin, st)
		}
		if s.buffered < 0 || s.buffered > mcMaxStreamCredit {
			t.Fatalf("stream %d buffered out of bounds [0,%d]: %d (state=%+v)", i, mcMaxStreamCredit, s.buffered, st)
		}
		if int(s.recvWin)+int(s.buffered) > mcMaxStreamCredit {
			t.Fatalf("stream %d recvWin+buffered overflow (%d+%d > %d) in state=%+v", i, s.recvWin, s.buffered, mcMaxStreamCredit, st)
		}
	}

	if st.recvBudgetUsed < 0 || st.recvBudgetUsed > mcSessionBudgetCap {
		t.Fatalf("recvBudgetUsed out of bounds [0,%d]: %d (state=%+v)", mcSessionBudgetCap, st.recvBudgetUsed, st)
	}
	if st.recvBudgetUsed != sumBuffered {
		t.Fatalf("invariant (a) violated: recvBudgetUsed=%d != sum(streamBuffered)=%d (state=%+v)", st.recvBudgetUsed, sumBuffered, st)
	}
	if st.activeStreams != sumActive {
		t.Fatalf("activeStreams mismatch: got %d, want %d (state=%+v)", st.activeStreams, sumActive, st)
	}

	// (b) ActiveStreams == 0 after any SessionClosed or full Reset sequence.
	if st.sessionClosed && (st.activeStreams != 0 || st.recvBudgetUsed != 0) {
		t.Fatalf("invariant (b) violated after SessionClosed: activeStreams=%d recvBudgetUsed=%d (state=%+v)", st.activeStreams, st.recvBudgetUsed, st)
	}
	allResetOrIdle := true
	anyReset := false
	for i := range mcNumStreams {
		ph := st.streams[i].phase
		if ph != mcIdle && ph != mcReset {
			allResetOrIdle = false
		}
		if ph == mcReset {
			anyReset = true
		}
	}
	if allResetOrIdle && anyReset && (st.activeStreams != 0 || st.recvBudgetUsed != 0) {
		t.Fatalf("invariant (b) violated after Reset sequence: activeStreams=%d recvBudgetUsed=%d (state=%+v)", st.activeStreams, st.recvBudgetUsed, st)
	}
}

func TestMuxExhaustiveBFSModelCheck(t *testing.T) {
	actions := allMuxActions()
	initState := mcMuxState{}

	visited := make(map[mcMuxState]struct{}, 4096)
	visited[initState] = struct{}{}
	queue := make([]mcMuxState, 0, 4096)
	queue = append(queue, initState)

	var phaseSeen [6]bool
	transitions := 0

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		verifyMuxStateInvariants(t, cur)
		for i := range mcNumStreams {
			phaseSeen[cur.streams[i].phase] = true
		}

		for _, act := range actions {
			next, ok := mcStep(cur, act)
			if !ok {
				continue
			}
			transitions++
			if _, seen := visited[next]; !seen {
				visited[next] = struct{}{}
				queue = append(queue, next)
			}
		}
	}

	for ph, name := range []string{"Idle", "Open", "HalfClosedLocal", "HalfClosedRemote", "Reset", "SessionClosed"} {
		if !phaseSeen[ph] {
			t.Fatalf("BFS failed to reach abstract stream phase %s", name)
		}
	}
	if len(visited) < 500 {
		t.Fatalf("unexpectedly small reachable state space: %d states", len(visited))
	}
	t.Logf("mux BFS model checker verified %d reachable states and %d transitions", len(visited), transitions)
}

func TestMuxRealEngineWindowAndTeardownInvariants(t *testing.T) {
	const unitWin = 64
	client, server := newTestPair(t, func(cfg *Config) {
		cfg.InitialWindow = unitWin
		cfg.MaxWindow = unitWin * 2
		cfg.SessionBufferSize = unitWin * 2
	}, func(cfg *Config) {
		cfg.InitialWindow = unitWin
		cfg.MaxWindow = unitWin * 2
		cfg.SessionBufferSize = unitWin * 2
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Open 2 concurrent streams consuming the exact 2*unitWin session receive budget.
	c1, err := client.OpenStream(ctx, "mc.s1", nil)
	if err != nil {
		t.Fatalf("OpenStream 1: %v", err)
	}
	c2, err := client.OpenStream(ctx, "mc.s2", nil)
	if err != nil {
		t.Fatalf("OpenStream 2: %v", err)
	}

	// Third stream must be rejected with ErrBusy without underflowing or overflowing budget.
	if _, err := client.OpenStream(ctx, "mc.s3", nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("expected ErrBusy when recvBudget exhausted, got %v", err)
	}

	s1, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream 1: %v", err)
	}
	s2, err := server.AcceptStream(ctx)
	if err != nil {
		t.Fatalf("AcceptStream 2: %v", err)
	}

	// Inject window-overflow ModeStreamWindow frame on s1: must reset stream 1 cleanly and release budget.
	var overflowWin [4]byte
	binary.BigEndian.PutUint32(overflowWin[:], uint32(maxSendWindowLimit)+1)
	if err := server.dispatchStreamWindow(envelope.SessionHeader{
		Mode:     envelope.ModeStreamWindow,
		StreamID: s1.ID(),
	}, overflowWin[:]); err != nil {
		t.Fatalf("dispatchStreamWindow: %v", err)
	}

	// Inject inbound window-violation data on c2 (> unitWin): must abort c2 and release budget.
	_ = client.dispatchStreamData(envelope.SessionHeader{
		Mode:     envelope.ModeStreamData,
		StreamID: c2.ID(),
	}, make([]byte, unitWin+1), nil)

	buf := make([]byte, 16)
	if _, err := c1.Read(buf); err == nil {
		t.Fatal("expected reset error on c1 after server window overflow")
	}
	if _, err := s2.Read(buf); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("expected reset error on s2 after client window violation, got %v", err)
	}

	_ = client.Close()
	_ = server.Close()
	client.Wait()
	server.Wait()

	if client.ActiveStreams() != 0 || server.ActiveStreams() != 0 {
		t.Fatalf("ActiveStreams after close: client=%d server=%d", client.ActiveStreams(), server.ActiveStreams())
	}
	assertZeroSessionBudgets(t, 0, "client", client)
	assertZeroSessionBudgets(t, 0, "server", server)
}
