package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"testing"
	"time"

	"noone/internal/comm/envelope"
	"noone/internal/comm/traffic"
)

const (
	bsNumNodes        = 3
	bsMaxChunks       = 3
	bsMaxNodeRounds   = 3
	bsMaxChunkRetries = 3
)

type bsClientPhase uint8

const (
	bsPhaseSendChunk bsClientPhase = iota
	bsPhaseBusinessRetry
	bsPhaseSucceeded
	bsPhaseFailedBounded
)

type bsChunkOrigin struct {
	present    bool
	transferID uint8
	nodeID     uint8
	epoch      uint8
	chunkIdx   uint8
}

type bsNodeState struct {
	epoch          uint8
	staged         bool
	stagedTransfer uint8
	stagedEpoch    uint8
	activeTransfer uint8
	nextChunk      uint8
	origins        [bsMaxChunks]bsChunkOrigin
}

type bsClusterState struct {
	totalChunks    uint8
	phase          bsClientPhase
	round          uint8
	transferID     uint8
	chunkIdx       uint8
	attempt        uint8
	stagedAny      bool
	challengedNode uint8
	challengedEp   uint8
	restartsLeft   uint8
	replaysLeft    uint8
	seenChallenge  [bsNumNodes][2]uint8
	nodes          [bsNumNodes]bsNodeState
}

func (s bsClusterState) isTerminal() bool {
	return s.phase == bsPhaseSucceeded || s.phase == bsPhaseFailedBounded
}

type bsFixture struct {
	totalChunks int
	fullPayload []byte
	wantSHA256  [32]byte
	chunks      [bsMaxChunks][]byte
}

func newBSFixture(totalChunks int) bsFixture {
	var f bsFixture
	f.totalChunks = totalChunks
	for i := range totalChunks {
		chunk := fmt.Appendf(nil, "nnep5-connector-chunk-%d-of-%d-payload|", i, totalChunks)
		f.chunks[i] = chunk
		f.fullPayload = append(f.fullPayload, chunk...)
	}
	f.wantSHA256 = sha256.Sum256(f.fullPayload)
	return f
}

func deliverChunkToNode(f bsFixture, node bsNodeState, nodeID, transferID, idx, total uint8) (bsNodeState, bool, bool, bool) {
	// Returns: (nextNode, stageAck, completed, retryableErr)
	if node.staged {
		return node, true, true, false
	}
	if idx >= total {
		return node, false, false, true
	}
	if idx == 0 {
		node.activeTransfer = transferID
		node.nextChunk = 1
		node.origins = [bsMaxChunks]bsChunkOrigin{}
		node.origins[0] = bsChunkOrigin{
			present:    true,
			transferID: transferID,
			nodeID:     nodeID,
			epoch:      node.epoch,
			chunkIdx:   0,
		}
		if total == 1 {
			node.staged = true
			node.stagedTransfer = transferID
			node.stagedEpoch = node.epoch
			return node, true, true, false
		}
		return node, true, false, false
	}

	// Out-of-order or cross-transfer/cross-epoch chunk arrival: reject with chunk_invalid.
	if node.activeTransfer == 0 || node.activeTransfer != transferID || idx > node.nextChunk {
		return node, false, false, true
	}

	// Duplicate chunk arrival: idempotent on already-received prefix without mutating origins.
	if idx < node.nextChunk {
		if idx+1 == node.nextChunk {
			return node, true, false, false
		}
		// Stale duplicate (nextChunk != idx+1) fails validateStageAck on client.
		return node, false, false, false
	}

	// Exact in-order chunk arrival (idx == node.nextChunk).
	node.origins[idx] = bsChunkOrigin{
		present:    true,
		transferID: transferID,
		nodeID:     nodeID,
		epoch:      node.epoch,
		chunkIdx:   idx,
	}
	node.nextChunk = idx + 1
	if node.nextChunk == total {
		var assembled []byte
		for c := range total {
			o := node.origins[c]
			if !o.present {
				return node, false, false, true
			}
			assembled = append(assembled, f.chunks[o.chunkIdx]...)
		}
		if sha256.Sum256(assembled) != f.wantSHA256 {
			node.activeTransfer = 0
			node.nextChunk = 0
			node.origins = [bsMaxChunks]bsChunkOrigin{}
			return node, false, false, false
		}
		node.staged = true
		node.stagedTransfer = transferID
		node.stagedEpoch = node.epoch
		return node, true, true, false
	}
	return node, true, false, false
}

func expandBootstrapTransitions(f bsFixture, cur bsClusterState) []bsClusterState {
	if cur.isTerminal() {
		return nil
	}
	var out []bsClusterState

	// 1. Nondeterministic worker epoch restart on any backend node (within restart budget).
	if cur.restartsLeft > 0 {
		for k := range bsNumNodes {
			if cur.nodes[k].epoch < 1 {
				next := cur
				next.restartsLeft--
				next.nodes[k] = bsNodeState{epoch: cur.nodes[k].epoch + 1}
				out = append(out, next)
			}
		}
	}

	// 2. Nondeterministic out-of-order or duplicate chunk packet arrival at any LB node (within replay budget).
	if cur.replaysLeft > 0 && cur.phase == bsPhaseSendChunk {
		for k := range bsNumNodes {
			for replayIdx := range cur.totalChunks {
				next := cur
				next.replaysLeft--
				updatedNode, _, _, _ := deliverChunkToNode(f, next.nodes[k], uint8(k), next.transferID, replayIdx, next.totalChunks)
				next.nodes[k] = updatedNode
				out = append(out, next)
			}
		}
	}

	// 3. Client protocol step routed by load balancer to any of K=3 backend nodes.
	switch cur.phase {
	case bsPhaseSendChunk:
		for k := range bsNumNodes {
			next := cur
			updatedNode, ackOK, completed, retryable := deliverChunkToNode(
				f, next.nodes[k], uint8(k), next.transferID, next.chunkIdx, next.totalChunks,
			)
			next.nodes[k] = updatedNode

			if ackOK {
				switch {
				case completed && next.stagedAny:
					// forceTarget=true: already-staged sibling ACK retries to reach target unstaged node.
					if next.attempt+1 < bsMaxChunkRetries {
						next.attempt++
					} else {
						// Early-completed after bounded retries; advance to business retry without bumping seenStubs.
						next.phase = bsPhaseBusinessRetry
						next.attempt = 0
					}
				case completed:
					earlyCompleted := next.chunkIdx+1 < next.totalChunks
					next.stagedAny = true
					if !earlyCompleted {
						next.seenChallenge[next.challengedNode][next.challengedEp]++
					}
					next.phase = bsPhaseBusinessRetry
					next.attempt = 0
				default:
					next.chunkIdx++
					next.attempt = 0
				}
			} else {
				canRetry := next.chunkIdx > 0 && (retryable || !ackOK) && next.attempt+1 < bsMaxChunkRetries
				if canRetry {
					next.attempt++
				} else {
					next.phase = bsPhaseFailedBounded
				}
			}
			out = append(out, next)
		}

	case bsPhaseBusinessRetry:
		for k := range bsNumNodes {
			next := cur
			target := next.nodes[k]
			if target.staged {
				next.phase = bsPhaseSucceeded
				out = append(out, next)
				continue
			}
			// Node k is unstaged and responds with FlagChallenge(StubBootID=(k, target.epoch)).
			if next.seenChallenge[k][target.epoch] >= 2 || next.round+1 >= bsMaxNodeRounds {
				next.phase = bsPhaseFailedBounded
			} else {
				next.round++
				next.transferID++
				next.challengedNode = uint8(k)
				next.challengedEp = target.epoch
				next.chunkIdx = 0
				next.attempt = 0
				next.phase = bsPhaseSendChunk
			}
			out = append(out, next)
		}
	}

	return out
}

func verifyBootstrapNodeInvariants(t *testing.T, f bsFixture, st bsClusterState) {
	t.Helper()
	for k := range bsNumNodes {
		n := st.nodes[k]
		if !n.staged {
			continue
		}
		// (a) Reassembled payload must equal original SHA-256 with zero cross-node / cross-epoch / cross-transfer splicing.
		var assembled []byte
		for c := range st.totalChunks {
			orig := n.origins[c]
			if !orig.present {
				t.Fatalf("node %d marked staged with missing chunk %d in state %+v", k, c, st)
			}
			if orig.nodeID != uint8(k) {
				t.Fatalf("cross-node chunk splicing detected on node %d chunk %d: origin node=%d", k, c, orig.nodeID)
			}
			if orig.epoch != n.epoch || orig.epoch != n.stagedEpoch {
				t.Fatalf("cross-epoch chunk splicing detected on node %d chunk %d: origin epoch=%d node epoch=%d", k, c, orig.epoch, n.epoch)
			}
			if orig.transferID != n.stagedTransfer {
				t.Fatalf("cross-transfer chunk splicing detected on node %d chunk %d: origin transfer=%d staged=%d", k, c, orig.transferID, n.stagedTransfer)
			}
			if orig.chunkIdx != c {
				t.Fatalf("out-of-order chunk slot corruption on node %d slot %d: got chunkIdx=%d", k, c, orig.chunkIdx)
			}
			assembled = append(assembled, f.chunks[orig.chunkIdx]...)
		}
		if gotSum := sha256.Sum256(assembled); gotSum != f.wantSHA256 {
			t.Fatalf("reassembled SHA-256 mismatch on node %d: got %x want %x", k, gotSum, f.wantSHA256)
		}
	}
}

func TestBootstrapClusterExhaustiveBFSModelCheck(t *testing.T) {
	for _, totalChunks := range []int{2, 3} {
		t.Run(fmt.Sprintf("K=3_C=%d", totalChunks), func(t *testing.T) {
			runBootstrapClusterBFS(t, totalChunks)
		})
	}
}

func runBootstrapClusterBFS(t *testing.T, totalChunks int) {
	t.Helper()
	fixture := newBSFixture(totalChunks)

	initState := bsClusterState{
		totalChunks:    uint8(totalChunks),
		phase:          bsPhaseSendChunk,
		round:          0,
		transferID:     1,
		challengedNode: 0,
		challengedEp:   0,
		restartsLeft:   1,
		replaysLeft:    1,
	}

	depthByState := make(map[bsClusterState]int, 16384)
	edges := make(map[bsClusterState][]bsClusterState, 16384)
	depthByState[initState] = 0
	queue := make([]bsClusterState, 0, 16384)
	queue = append(queue, initState)

	maxDepth := 0
	succeededStates := 0
	boundedErrStates := 0
	totalTransitions := 0

	// Strict upper bound on transition steps: rounds * chunks * retries + business retries + restarts + replays.
	const maxAllowedSteps = bsMaxNodeRounds*(bsMaxChunks*bsMaxChunkRetries+1) + 4

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		curDepth := depthByState[cur]
		if curDepth > maxDepth {
			maxDepth = curDepth
		}
		if curDepth > maxAllowedSteps {
			t.Fatalf("invariant (b) violated: retry path exceeded step bound %d (depth=%d state=%+v)", maxAllowedSteps, curDepth, cur)
		}

		verifyBootstrapNodeInvariants(t, fixture, cur)
		switch cur.phase {
		case bsPhaseSucceeded:
			succeededStates++
		case bsPhaseFailedBounded:
			boundedErrStates++
		}

		nexts := expandBootstrapTransitions(fixture, cur)
		edges[cur] = nexts
		for _, nxt := range nexts {
			totalTransitions++
			if _, seen := depthByState[nxt]; !seen {
				depthByState[nxt] = curDepth + 1
				queue = append(queue, nxt)
			}
		}
	}

	// Prove (b) complete absence of LB livelock cycles across the entire reachable transition graph via 3-color DFS.
	color := make(map[bsClusterState]uint8, len(depthByState)) // 0=unvisited, 1=visiting, 2=done
	var dfs func(bsClusterState)
	dfs = func(u bsClusterState) {
		color[u] = 1
		for _, v := range edges[u] {
			if color[v] == 1 {
				t.Fatalf("invariant (b) violated: livelock cycle detected in bootstrap state graph at %+v", v)
			}
			if color[v] == 0 {
				dfs(v)
			}
		}
		color[u] = 2
	}
	dfs(initState)

	if succeededStates == 0 || boundedErrStates == 0 {
		t.Fatalf("expected both succeeded (%d) and bounded-termination (%d) terminal states", succeededStates, boundedErrStates)
	}
	t.Logf("bootstrap BFS (K=3, C=%d): verified %d reachable states, %d transitions, maxDepth=%d (succeeded=%d, boundedReject=%d)",
		totalChunks, len(depthByState), totalTransitions, maxDepth, succeededStates, boundedErrStates)
}

func TestStageOrInlineThreeNodeClusterEpochRestartNoSplicing(t *testing.T) {
	keys, epID := bootstrapTestIdentity(t)
	profile := traffic.DefaultTrafficProfile()

	bundle, err := PrepareConnectorBundle(RuntimeNodeJS, CapPersistMemory)
	if err != nil {
		t.Fatalf("PrepareConnectorBundle: %v", err)
	}
	// Force exact C=3 chunks for the real Node.js connector bundle.
	maxChunk := uint32(len(bundle.Payload)/2 - 16)

	type simNode struct {
		epoch      byte
		staged     bool
		stagedRaw  []byte
		transferID [8]byte
		nextIdx    uint16
		buf        [][]byte
	}

	var nodes [3]simNode
	for i := range nodes {
		nodes[i].epoch = 1
	}
	bootIDFor := func(nodeIdx int) [8]byte {
		return [8]byte{'n', 'o', 'd', 'e', byte(nodeIdx), 'e', 'p', nodes[nodeIdx].epoch}
	}

	businessCount := 0
	restartedNode0 := false
	detouredRound := [4]bool{}
	activeRound := 1
	reqHdr := bootstrapTestHeader(t, keys, epID)
	businessPlain := []byte("cluster-3node-verify")

	exchange := func(_ context.Context, wire []byte) ([]byte, error) {
		hdr, plain, uErr := envelope.UnpackFrame(keys, wire, envelope.UnpackOptions{
			ExpectResponse: false,
			NowUnix:        uint32(time.Now().Unix()),
		})
		if uErr != nil {
			return nil, uErr
		}

		if hdr.Flags&envelope.FlagBootstrap == 0 {
			businessCount++
			var nodeIdx int
			switch businessCount {
			case 1:
				nodeIdx = 1 // Unstaged sibling node 1 -> challenge(node1-ep1)
				activeRound = 2
			case 2:
				nodeIdx = 0 // Restarted node 0 (epoch 2) -> challenge(node0-ep2)
				activeRound = 3
			default:
				nodeIdx = 0 // Re-staged node 0 (epoch 2) -> business success
			}
			n := &nodes[nodeIdx]
			if !n.staged {
				return sealTestResponseFlags(t, keys, epID, hdr, FlagChallenge, bootstrapChallengePlainWithMax(RuntimeNodeJS, CapPersistMemory, maxChunk, bootIDFor(nodeIdx))), nil
			}
			return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse, []byte("cluster-ok")), nil
		}

		var tid [8]byte
		copy(tid[:], plain[8:16])
		idx := binary.BigEndian.Uint16(plain[16:18])
		total := binary.BigEndian.Uint16(plain[18:20])
		if total != 3 {
			return nil, fmt.Errorf("expected C=3 chunks, got %d", total)
		}

		targetNode := 0
		detourNode := 1
		switch activeRound {
		case 2:
			targetNode = 1
			detourNode = 2
		case 3:
			targetNode = 0
			detourNode = 2
		}
		nodeIdx := targetNode
		if idx == 1 && !detouredRound[activeRound] {
			detouredRound[activeRound] = true
			nodeIdx = detourNode
		}
		n := &nodes[nodeIdx]
		var wantSHA [32]byte
		copy(wantSHA[:], plain[24:56])
		metaLen := int(plain[7])
		chunkData := append([]byte(nil), plain[StageHeadSize+metaLen:]...)

		if n.staged {
			return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
		}
		if idx == 0 {
			n.transferID = tid
			n.nextIdx = 1
			n.buf = make([][]byte, total)
			n.buf[0] = chunkData
			ack := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 1}
			return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, ack), nil
		}
		if n.transferID != tid || idx != n.nextIdx {
			return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse|envelope.FlagBootstrap|envelope.FlagError, []byte("NNBS\x05\xffchunk_invalid")), nil
		}
		n.buf[idx] = chunkData
		n.nextIdx++
		if n.nextIdx == total {
			assembled := bytes.Join(n.buf, nil)
			if sha256.Sum256(assembled) != wantSHA {
				return sealTestResponseFlags(t, keys, epID, hdr, envelope.FlagResponse|envelope.FlagBootstrap|envelope.FlagError, []byte("NNBS\x05\xffdigest_mismatch")), nil
			}
			n.staged = true
			n.stagedRaw = assembled
			if nodeIdx == 0 && !restartedNode0 {
				restartedNode0 = true
				*n = simNode{epoch: n.epoch + 1}
			}
			return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, []byte{'N', 'N', 'B', 'S', 5, 1, 0, 0}), nil
		}
		ack := []byte{'N', 'N', 'B', 'S', 5, 0, 0, 0}
		binary.BigEndian.PutUint16(ack[6:8], n.nextIdx)
		return sealTestResponseFlags(t, keys, epID, hdr, FlagStageAck, ack), nil
	}

	resp, err := StageOrInline(context.Background(), StageRequest{
		Exchange:       exchange,
		Keys:           keys,
		EndpointID:     epID,
		Profile:        profile,
		Challenge:      Challenge{RuntimeCode: RuntimeNodeJS, StubCaps: CapPersistMemory, MaxChunkBytes: maxChunk, StubBootID: bootIDFor(0)},
		OriginalPlain:  businessPlain,
		OriginalHeader: reqHdr,
		Now:            time.Now,
	})
	if err != nil {
		t.Fatalf("StageOrInline across 3-node LB with epoch restart: %v", err)
	}
	_, respPlain, err := envelope.UnpackFrame(keys, resp, envelope.UnpackOptions{
		ExpectResponse: true,
		NowUnix:        uint32(time.Now().Unix()),
	})
	if err != nil || string(respPlain) != "cluster-ok" {
		t.Fatalf("unexpected response %q err=%v", respPlain, err)
	}
	if nodes[0].epoch != 2 || !nodes[0].staged || !nodes[1].staged || nodes[2].staged {
		t.Fatalf("unexpected final node states: n0=(ep=%d,staged=%v) n1=(staged=%v) n2=(staged=%v)",
			nodes[0].epoch, nodes[0].staged, nodes[1].staged, nodes[2].staged)
	}
	for _, idx := range []int{0, 1} {
		if sha256.Sum256(nodes[idx].stagedRaw) != bundle.RawSHA256 {
			t.Fatalf("node %d staged payload SHA-256 mismatch", idx)
		}
	}
}

func bootstrapChallengePlainWithMax(runtimeCode, caps uint8, maxChunk uint32, bootID [8]byte) []byte {
	plain := make([]byte, ChallengeSize)
	copy(plain[:5], BootstrapMagic)
	plain[5] = runtimeCode
	plain[6] = caps
	binary.BigEndian.PutUint32(plain[12:16], maxChunk)
	copy(plain[16:24], bootID[:])
	return plain
}
