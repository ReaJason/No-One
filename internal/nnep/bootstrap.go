package nnep

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Bootstrap plaintext mode constants (Ver=1, Flags=0x02 request).
const (
	BootModeStage  uint8 = 0x01 // Load connector into resident memory (if supported) + optional inline inner frame
	BootModeInline uint8 = 0x02 // Load connector ephemerally for this request + execute inner frame
	BootModeStatus uint8 = 0x03 // Query stub state (loaded, resident, active connector sha256)
)

// Bootstrap response status constants (Ver=1, Flags=0x03 response).
const (
	BootStatusOK                uint8 = 0x00 // Loaded / executed / status OK
	BootStatusConnectorRequired uint8 = 0x01 // Valid 0x10 NNEP frame arrived while no connector is loaded
	BootStatusLoadError         uint8 = 0x02 // Connector bytes failed to load/instantiate (previous connector preserved)
	BootStatusBadRequest        uint8 = 0x03 // Malformed bootstrap request plaintext
)

// Bootstrap capability flags in response byte 1.
const (
	BootCapResident uint8 = 0x01 // Target retains connector in memory across requests
	BootCapLoaded   uint8 = 0x02 // Target currently has a connector loaded in memory
)

// MaxBootstrapConnectorBytes guards against oversized connector deliveries (2 MiB).
const MaxBootstrapConnectorBytes = 2 * 1024 * 1024

var (
	ErrNotBootstrapFrame = errors.New("nnep: not a bootstrap frame")
	ErrMalformedBootBody = errors.New("nnep: malformed bootstrap plaintext")
)

// BootstrapRequest represents the decrypted plaintext of a FlagBootstrap (0x12) request.
type BootstrapRequest struct {
	Mode           uint8
	ConnectorBytes []byte
	InnerFrame     []byte
}

// BootstrapResponse represents the decrypted plaintext of a FlagBootstrap|FlagResponse (0x13) response.
type BootstrapResponse struct {
	Status          uint8
	CapsFlags       uint8
	ConnectorSHA256 [32]byte
	InnerResp       []byte
	Detail          string
}

// Resident reports whether the target stub caches the connector across requests.
func (r *BootstrapResponse) Resident() bool {
	return (r.CapsFlags & BootCapResident) != 0
}

// Loaded reports whether the target stub currently holds a connector in memory.
func (r *BootstrapResponse) Loaded() bool {
	return (r.CapsFlags & BootCapLoaded) != 0
}

// ConnectorSHA256Hex returns the lowercase hex digest of the active connector (or empty if all zeros).
func (r *BootstrapResponse) ConnectorSHA256Hex() string {
	allZero := true
	for _, b := range r.ConnectorSHA256 {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return ""
	}
	return hex.EncodeToString(r.ConnectorSHA256[:])
}

// BootstrapError represents a structured failure returned by a target bootstrap stub.
type BootstrapError struct {
	Status uint8
	Detail string
}

func (e *BootstrapError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("nnep bootstrap error (status=0x%02x): %s", e.Status, e.Detail)
	}
	return fmt.Sprintf("nnep bootstrap error (status=0x%02x)", e.Status)
}

// BootstrapXOR encrypts/decrypts data using domain-separated HMAC-SHA256-CTR:
//
//	block_i = HMAC-SHA256(encKey, "NNEP-BOOT" || nonce(12B) || uint32BE(i))
//
// This keeps website bootstrap stubs tiny (standard library SHA-256 + HMAC-SHA256 only).
func BootstrapXOR(encKey [KeySize]byte, nonce [NonceSize]byte, src []byte) []byte {
	dst := make([]byte, len(src))
	if len(src) == 0 {
		return dst
	}
	var ctrInput [9 + NonceSize + 4]byte
	copy(ctrInput[0:9], "NNEP-BOOT")
	copy(ctrInput[9:9+NonceSize], nonce[:])

	mac := hmac.New(sha256.New, encKey[:])
	var ks [sha256.Size]byte
	var blockIdx uint32
	for off := 0; off < len(src); off += sha256.Size {
		binary.BigEndian.PutUint32(ctrInput[9+NonceSize:], blockIdx)
		blockIdx++
		mac.Reset()
		mac.Write(ctrInput[:])
		mac.Sum(ks[:0])
		n := len(src) - off
		if n > sha256.Size {
			n = sha256.Size
		}
		for i := 0; i < n; i++ {
			dst[off+i] = src[off+i] ^ ks[i]
		}
	}
	return dst
}

// IsBootstrapResponse reports whether wire has a valid NNEP/1.0 FlagBootstrap|FlagResponse byte (0x13)
// and matching Magic (if keys != nil).
func IsBootstrapResponse(keys *DerivedKeys, wire []byte) bool {
	if len(wire) < MinFrameSize {
		return false
	}
	if keys != nil && (wire[0] != keys.Magic[0] || wire[1] != keys.Magic[1]) {
		return false
	}
	ver := (wire[2] >> 4) & 0x0f
	flags := wire[2] & 0x0f
	return ver == ProtocolVer && flags == (FlagBootstrap|FlagResponse)
}

// PackBootstrapRequest encodes, encrypts (BootstrapXOR), and authenticates a 0x12 bootstrap request.
func PackBootstrapRequest(keys DerivedKeys, req BootstrapRequest, nowUnix uint32, fixedNonce *[NonceSize]byte) ([]byte, error) {
	if len(req.ConnectorBytes) > MaxBootstrapConnectorBytes {
		return nil, fmt.Errorf("nnep bootstrap: connector payload too large (%d > %d)", len(req.ConnectorBytes), MaxBootstrapConnectorBytes)
	}
	plain := make([]byte, 1+4+len(req.ConnectorBytes)+4+len(req.InnerFrame))
	plain[0] = req.Mode
	binary.BigEndian.PutUint32(plain[1:5], uint32(len(req.ConnectorBytes)))
	copy(plain[5:5+len(req.ConnectorBytes)], req.ConnectorBytes)
	innerOff := 5 + len(req.ConnectorBytes)
	binary.BigEndian.PutUint32(plain[innerOff:innerOff+4], uint32(len(req.InnerFrame)))
	copy(plain[innerOff+4:], req.InnerFrame)

	return packBootstrapRaw(keys, false, plain, nowUnix, fixedNonce)
}

// UnpackBootstrapRequest verifies and decrypts a 0x12 bootstrap request frame.
func UnpackBootstrapRequest(keys DerivedKeys, wire []byte, nowUnix uint32) (Header, BootstrapRequest, error) {
	hdr, plain, err := unpackBootstrapRaw(keys, false, wire, nowUnix)
	if err != nil {
		return hdr, BootstrapRequest{}, err
	}
	if len(plain) < 9 {
		return hdr, BootstrapRequest{}, ErrMalformedBootBody
	}
	mode := plain[0]
	connLen := binary.BigEndian.Uint32(plain[1:5])
	if uint64(connLen) > uint64(len(plain)-9) {
		return hdr, BootstrapRequest{}, ErrMalformedBootBody
	}
	innerOff := 5 + int(connLen)
	innerLen := binary.BigEndian.Uint32(plain[innerOff : innerOff+4])
	if uint64(innerOff+4)+uint64(innerLen) != uint64(len(plain)) {
		return hdr, BootstrapRequest{}, ErrMalformedBootBody
	}
	req := BootstrapRequest{
		Mode:           mode,
		ConnectorBytes: append([]byte(nil), plain[5:innerOff]...),
		InnerFrame:     append([]byte(nil), plain[innerOff+4:]...),
	}
	return hdr, req, nil
}

// PackBootstrapResponse encodes, encrypts (BootstrapXOR), and authenticates a 0x13 bootstrap response.
func PackBootstrapResponse(keys DerivedKeys, resp BootstrapResponse, nowUnix uint32, fixedNonce *[NonceSize]byte) ([]byte, error) {
	detail := []byte(resp.Detail)
	if len(detail) > 512 {
		detail = detail[:512]
	}
	plain := make([]byte, 38+len(resp.InnerResp)+len(detail))
	plain[0] = resp.Status
	plain[1] = resp.CapsFlags
	copy(plain[2:34], resp.ConnectorSHA256[:])
	binary.BigEndian.PutUint32(plain[34:38], uint32(len(resp.InnerResp)))
	copy(plain[38:38+len(resp.InnerResp)], resp.InnerResp)
	copy(plain[38+len(resp.InnerResp):], detail)

	return packBootstrapRaw(keys, true, plain, nowUnix, fixedNonce)
}

// UnpackBootstrapResponse verifies and decrypts a 0x13 bootstrap response frame.
func UnpackBootstrapResponse(keys DerivedKeys, wire []byte, nowUnix uint32) (Header, *BootstrapResponse, error) {
	hdr, plain, err := unpackBootstrapRaw(keys, true, wire, nowUnix)
	if err != nil {
		return hdr, nil, err
	}
	if len(plain) < 38 {
		return hdr, nil, ErrMalformedBootBody
	}
	innerLen := binary.BigEndian.Uint32(plain[34:38])
	if uint64(38)+uint64(innerLen) > uint64(len(plain)) {
		return hdr, nil, ErrMalformedBootBody
	}
	resp := &BootstrapResponse{
		Status:    plain[0],
		CapsFlags: plain[1],
		InnerResp: append([]byte(nil), plain[38:38+int(innerLen)]...),
		Detail:    string(plain[38+int(innerLen):]),
	}
	copy(resp.ConnectorSHA256[:], plain[2:34])
	return hdr, resp, nil
}

func packBootstrapRaw(keys DerivedKeys, isResponse bool, plain []byte, nowUnix uint32, fixedNonce *[NonceSize]byte) ([]byte, error) {
	var nonce [NonceSize]byte
	var err error
	if fixedNonce != nil {
		nonce = *fixedNonce
	} else {
		nonce, err = MakeNonce(nowUnix)
		if err != nil {
			return nil, err
		}
	}
	flags := uint8(FlagBootstrap)
	if isResponse {
		flags |= FlagResponse
	}
	hdr := Header{
		Magic:   keys.Magic,
		Version: ProtocolVer,
		Flags:   flags,
		Nonce:   nonce,
	}
	hdrBytes := hdr.Encode()
	ct := BootstrapXOR(keys.EncKey, nonce, plain)
	tag := ComputeTag(keys.MacKey, hdrBytes[:], ct)

	wire := make([]byte, HeaderSize+len(ct)+TagSize)
	copy(wire[0:HeaderSize], hdrBytes[:])
	copy(wire[HeaderSize:HeaderSize+len(ct)], ct)
	copy(wire[HeaderSize+len(ct):], tag[:])
	return wire, nil
}

func unpackBootstrapRaw(keys DerivedKeys, expectResponse bool, wire []byte, nowUnix uint32) (Header, []byte, error) {
	var hdr Header
	if len(wire) < MinFrameSize {
		return hdr, nil, ErrTruncatedFrame
	}
	copy(hdr.Magic[:], wire[0:2])
	if hdr.Magic != keys.Magic {
		return hdr, nil, ErrMagicMismatch
	}
	hdr.Version = (wire[2] >> 4) & 0x0f
	hdr.Flags = wire[2] & 0x0f
	if hdr.Version != ProtocolVer {
		return hdr, nil, ErrVersionMismatch
	}
	if (hdr.Flags & FlagBootstrap) == 0 {
		return hdr, nil, ErrNotBootstrapFrame
	}
	isResp := (hdr.Flags & FlagResponse) != 0
	if isResp != expectResponse {
		return hdr, nil, ErrDirection
	}
	copy(hdr.Nonce[:], wire[3:15])

	if nowUnix > 0 {
		ts := hdr.TimestampSec()
		var diff uint32
		if nowUnix >= ts {
			diff = nowUnix - ts
		} else {
			diff = ts - nowUnix
		}
		if diff > MaxSkewSec {
			return hdr, nil, fmt.Errorf("%w: skew=%ds", ErrTimestampSkew, diff)
		}
	}

	ctEnd := len(wire) - TagSize
	ct := wire[HeaderSize:ctEnd]
	gotTag := wire[ctEnd:]
	wantTag := ComputeTag(keys.MacKey, wire[:HeaderSize], ct)
	if !VerifyTag(gotTag, wantTag) {
		return hdr, nil, ErrAuthFailed
	}

	plain := BootstrapXOR(keys.EncKey, hdr.Nonce, ct)
	return hdr, plain, nil
}

// BootstrapStats records delivery and upgrade telemetry for BootstrapTransport.
type BootstrapStats struct {
	DirectCalls     int    // Standard 0x10 frames served directly by resident in-memory connector
	Deliveries      int    // Total 0x12 bootstrap deliveries (cold start, ephemeral inline, or explicit upgrade)
	Upgrades        int    // Explicit DeployConnector calls that succeeded
	Ephemeral       bool   // True when target is stateless (e.g. PHP-FPM) and needs inline 1-RTT delivery
	ActiveSHA256Hex string // SHA-256 of the connector bytes currently active on target
}

// BootstrapTransport wraps any FrameTransport (HTTPTransport, LBTransport, or RelayTransport)
// to transparently deliver and hot-upgrade the language-specific NoOneConnector from Go:
//   - On resident targets (Java, Node.js, .NET): cold-start or restart triggers 1-RTT
//     BootModeStage+exec; subsequent NNEP frames go directly as plain 0x10 frames with zero overhead.
//   - On ephemeral targets (PHP-FPM): automatically switches to 1-RTT BootModeInline delivery.
//   - Calling DeployConnector(newBytes) hot-upgrades the in-memory connector without touching
//     the target website or restarting the server, preserving the previous connector on load error.
type BootstrapTransport struct {
	Base    FrameTransport
	Keys    DerivedKeys
	NowUnix func() uint32

	mu             sync.Mutex
	connectorBytes []byte
	stats          BootstrapStats
}

// NewBootstrapTransport creates a BootstrapTransport backed by base using connectorBytes.
func NewBootstrapTransport(base FrameTransport, keys DerivedKeys, connectorBytes []byte) *BootstrapTransport {
	return &BootstrapTransport{
		Base:           base,
		Keys:           keys,
		connectorBytes: append([]byte(nil), connectorBytes...),
	}
}

func (b *BootstrapTransport) now() uint32 {
	if b.NowUnix != nil {
		return b.NowUnix()
	}
	return uint32(time.Now().Unix())
}

// Stats returns a snapshot of delivery and upgrade statistics.
func (b *BootstrapTransport) Stats() BootstrapStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// QueryStubStatus queries the target's minimal bootstrap stub without loading or modifying the connector.
func (b *BootstrapTransport) QueryStubStatus() (*BootstrapResponse, error) {
	now := b.now()
	reqWire, err := PackBootstrapRequest(b.Keys, BootstrapRequest{Mode: BootModeStatus}, now, nil)
	if err != nil {
		return nil, err
	}
	respWire, err := b.Base.RoundTrip(reqWire)
	if err != nil {
		return nil, err
	}
	_, resp, err := UnpackBootstrapResponse(b.Keys, respWire, now)
	if err != nil {
		return nil, err
	}
	if resp.Status != BootStatusOK {
		return resp, &BootstrapError{Status: resp.Status, Detail: resp.Detail}
	}
	b.mu.Lock()
	b.stats.Ephemeral = !resp.Resident()
	if h := resp.ConnectorSHA256Hex(); h != "" {
		b.stats.ActiveSHA256Hex = h
	}
	b.mu.Unlock()
	return resp, nil
}

// DeployConnector delivers or hot-upgrades the connector bytes on the target endpoint.
// On load error, the target preserves its previous resident connector and BootstrapTransport
// keeps its previous connectorBytes intact.
func (b *BootstrapTransport) DeployConnector(newConnectorBytes []byte) (*BootstrapResponse, error) {
	if len(newConnectorBytes) == 0 {
		return nil, errors.New("nnep bootstrap: empty connector bytes")
	}
	now := b.now()
	reqWire, err := PackBootstrapRequest(b.Keys, BootstrapRequest{
		Mode:           BootModeStage,
		ConnectorBytes: newConnectorBytes,
	}, now, nil)
	if err != nil {
		return nil, err
	}
	respWire, err := b.Base.RoundTrip(reqWire)
	if err != nil {
		return nil, err
	}
	_, resp, err := UnpackBootstrapResponse(b.Keys, respWire, now)
	if err != nil {
		return nil, err
	}
	if resp.Status != BootStatusOK {
		return resp, &BootstrapError{Status: resp.Status, Detail: resp.Detail}
	}
	wantSum := sha256.Sum256(newConnectorBytes)
	if resp.ConnectorSHA256 != wantSum {
		return resp, fmt.Errorf("nnep bootstrap: deployed connector sha256 mismatch (got %x want %x)", resp.ConnectorSHA256, wantSum)
	}
	b.mu.Lock()
	b.connectorBytes = append([]byte(nil), newConnectorBytes...)
	b.stats.Deliveries++
	b.stats.Upgrades++
	b.stats.Ephemeral = !resp.Resident()
	b.stats.ActiveSHA256Hex = hex.EncodeToString(wantSum[:])
	b.mu.Unlock()
	return resp, nil
}

// EnsureConnector reconciles the target stub with this transport's configured connectorBytes:
//   - On resident targets: queries stub status; if no connector is loaded or its SHA-256 differs,
//     hot-deploys connectorBytes and returns upgraded=true. If already matching, does nothing (upgraded=false).
//   - On ephemeral targets (e.g. PHP-FPM): marks Ephemeral=true so subsequent RoundTrip calls inline
//     connectorBytes in 1 RTT without an unnecessary stage upload (upgraded=false).
func (b *BootstrapTransport) EnsureConnector() (upgraded bool, resp *BootstrapResponse, err error) {
	b.mu.Lock()
	connBytes := append([]byte(nil), b.connectorBytes...)
	b.mu.Unlock()
	if len(connBytes) == 0 {
		return false, nil, errors.New("nnep bootstrap: empty connector bytes")
	}

	st, err := b.QueryStubStatus()
	if err != nil {
		return false, st, err
	}
	if !st.Resident() {
		return false, st, nil
	}
	wantSum := sha256.Sum256(connBytes)
	if st.Loaded() && st.ConnectorSHA256 == wantSum {
		return false, st, nil
	}
	depResp, err := b.DeployConnector(connBytes)
	if err != nil {
		return false, depResp, err
	}
	return true, depResp, nil
}

// RoundTrip sends a normal NNEP/1.0 request frame (0x10).
// If the target stub has no connector loaded (cold start / restart), RoundTrip automatically
// delivers the connector in 1 RTT (stage + exec). If the target is ephemeral (e.g. PHP-FPM),
// subsequent calls send the connector inline in 1 RTT without an extra probe round-trip.
func (b *BootstrapTransport) RoundTrip(reqWire []byte) ([]byte, error) {
	return b.RoundTripContext(context.Background(), reqWire)
}

// RoundTripContext sends an NNEP/1.0 request frame with per-call context cancellation and auto-bootstrap delivery.
func (b *BootstrapTransport) RoundTripContext(ctx context.Context, reqWire []byte) ([]byte, error) {
	b.mu.Lock()
	ephemeral := b.stats.Ephemeral
	connBytes := append([]byte(nil), b.connectorBytes...)
	b.mu.Unlock()

	if ephemeral {
		return b.deliverAndExec(ctx, BootModeInline, connBytes, reqWire)
	}

	respWire, err := roundTripWithContext(ctx, b.Base, reqWire)
	if err != nil {
		return nil, err
	}
	if !IsBootstrapResponse(&b.Keys, respWire) {
		b.mu.Lock()
		b.stats.DirectCalls++
		b.mu.Unlock()
		return respWire, nil
	}

	// Target stub returned a 0x13 BootstrapResponse (e.g. BootStatusConnectorRequired).
	now := b.now()
	_, bootResp, err := UnpackBootstrapResponse(b.Keys, respWire, now)
	if err != nil {
		return nil, fmt.Errorf("nnep bootstrap: unpack stub response: %w", err)
	}
	if bootResp.Status != BootStatusConnectorRequired {
		return nil, &BootstrapError{Status: bootResp.Status, Detail: bootResp.Detail}
	}
	if len(connBytes) == 0 {
		return nil, errors.New("nnep bootstrap: target requires connector delivery, but no connectorBytes configured")
	}

	mode := BootModeStage
	if !bootResp.Resident() {
		mode = BootModeInline
	}
	return b.deliverAndExec(ctx, mode, connBytes, reqWire)
}

func (b *BootstrapTransport) deliverAndExec(ctx context.Context, mode uint8, connBytes, innerReqWire []byte) ([]byte, error) {
	now := b.now()
	bootReqWire, err := PackBootstrapRequest(b.Keys, BootstrapRequest{
		Mode:           mode,
		ConnectorBytes: connBytes,
		InnerFrame:     innerReqWire,
	}, now, nil)
	if err != nil {
		return nil, err
	}
	respWire, err := roundTripWithContext(ctx, b.Base, bootReqWire)
	if err != nil {
		return nil, err
	}
	_, bootResp, err := UnpackBootstrapResponse(b.Keys, respWire, now)
	if err != nil {
		return nil, fmt.Errorf("nnep bootstrap: unpack delivery response: %w", err)
	}
	if bootResp.Status != BootStatusOK {
		return nil, &BootstrapError{Status: bootResp.Status, Detail: bootResp.Detail}
	}

	b.mu.Lock()
	b.stats.Deliveries++
	b.stats.Ephemeral = !bootResp.Resident()
	if h := bootResp.ConnectorSHA256Hex(); h != "" {
		b.stats.ActiveSHA256Hex = h
	}
	b.mu.Unlock()

	if len(bootResp.InnerResp) == 0 {
		return nil, errors.New("nnep bootstrap: delivered connector returned empty inner response")
	}
	return bootResp.InnerResp, nil
}
