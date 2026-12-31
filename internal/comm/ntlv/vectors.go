package ntlv

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"

	"noone/internal/comm/envelope"
)

type GoldenVectors struct {
	ProtocolVersion int                  `json:"protocol_version"`
	Keys            GoldenKeyVectors     `json:"keys"`
	NTLV            GoldenNTLVVectors    `json:"ntlv"`
	Frames          GoldenFrameVectors   `json:"frames"`
	ASPRespNonce    GoldenASPNonceVector `json:"asp_resp_nonce"`
	Negative        GoldenNegativeCases  `json:"negative"`
}

type GoldenKeyVectors struct {
	PSKHex         string `json:"psk_hex"`
	SiteBaseIDHex  string `json:"site_base_id_hex"`
	DefaultBaseHex string `json:"default_site_base_id_hex"`
	WorkerSubIDHex string `json:"worker_sub_id_hex"`
	EndpointIDHex  string `json:"endpoint_id_hex"`
	PRKHex         string `json:"prk_hex"`
	MagicHex       string `json:"magic_hex"`
	C2EEncKeyHex   string `json:"c2e_enc_key_hex"`
	C2EMacKeyHex   string `json:"c2e_mac_key_hex"`
	E2CEncKeyHex   string `json:"e2c_enc_key_hex"`
	E2CMacKeyHex   string `json:"e2c_mac_key_hex"`
}

type GoldenNTLVVectors struct {
	EmptyMapHex        string `json:"empty_map_hex"`
	AllTagsHex         string `json:"all_tags_hex"`
	IntBoundariesHex   string `json:"int_boundaries_hex"`
	NestedHandshakeHex string `json:"nested_handshake_hex"`
}

type GoldenFrameVectors struct {
	TimestampUnix          uint32 `json:"timestamp_unix"`
	TraceIDHex             string `json:"trace_id_hex"`
	ClientSaltHex          string `json:"client_salt_hex"`
	ServerSaltHex          string `json:"server_salt_hex"`
	HandshakeReqWireHex    string `json:"handshake_req_wire_hex"`
	HandshakeRespWireHex   string `json:"handshake_resp_wire_hex"`
	UnaryEchoReqWireHex    string `json:"unary_echo_req_wire_hex"`
	ASPHandshakeReqWireHex string `json:"asp_handshake_req_wire_hex"`
	ASPUnaryEchoReqWireHex string `json:"asp_unary_echo_req_wire_hex"`
	StreamOpenWireHex      string `json:"stream_open_wire_hex"`
	StreamDataWireHex      string `json:"stream_data_wire_hex"`
	StreamWindowWireHex    string `json:"stream_window_wire_hex"`
	StreamCloseWireHex     string `json:"stream_close_wire_hex"`
	StreamResetWireHex     string `json:"stream_reset_wire_hex"`
	KeepaliveWireHex       string `json:"keepalive_wire_hex"`
}

type GoldenASPNonceVector struct {
	ReqNonceHex          string `json:"req_nonce_hex"`
	NowUnix              uint32 `json:"now_unix"`
	NowMillisStr         string `json:"now_millis_str"`
	Counter              uint32 `json:"counter"`
	ExpectedRespHex      string `json:"expected_resp_nonce_hex"`
	ExpectedRespOuterHex string `json:"expected_resp_outer_nonce_hex"`
}

type GoldenNegativeCases struct {
	TamperedAADWireHex        string `json:"tampered_aad_wire_hex"`
	TamperedCiphertextWireHex string `json:"tampered_ciphertext_wire_hex"`
	TamperedTagWireHex        string `json:"tampered_tag_wire_hex"`
	ExpiredTimestampUnix      uint32 `json:"expired_timestamp_unix"`
	NTLVDepthExceededHex      string `json:"ntlv_depth_exceeded_hex"`
	NTLVLengthOverflowHex     string `json:"ntlv_length_overflow_hex"`
}

func BuildGoldenVectors() (GoldenVectors, envelope.DerivedKeys, error) {
	psk := make([]byte, envelope.KeySize)
	for i := range psk {
		psk[i] = byte(0x40 + i)
	}
	var siteBaseID [envelope.SiteBaseIDSize]byte
	for i := range siteBaseID {
		siteBaseID[i] = byte(0x80 + i)
	}
	defaultBaseID, err := envelope.DefaultSiteBaseID(psk)
	if err != nil {
		return GoldenVectors{}, envelope.DerivedKeys{}, err
	}
	workerSubID := [envelope.WorkerSubIDSize]byte{0x0a, 0x0b, 0x0c, 0x0d}
	epID := envelope.MakeEndpointID(siteBaseID, workerSubID)

	keys, err := envelope.DeriveKeys(psk, siteBaseID)
	if err != nil {
		return GoldenVectors{}, envelope.DerivedKeys{}, err
	}

	emptyMapBytes, err := EncodeMap(map[string]any{})
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	allTagsBytes, err := EncodeMap(map[string]any{
		"nil":  nil,
		"t":    true,
		"f":    false,
		"i32":  int32(-123456),
		"i64":  int64(9007199254740991),
		"str":  "NoOne NNEP/5.0 多维编码",
		"bin":  []byte{0x00, 0x01, 0x02, 0x7f, 0x80, 0xfe, 0xff},
		"list": []any{"a", int32(1), true, nil, []byte{0xde, 0xad}},
		"map": map[string]any{
			"nested_k": "nested_v",
			"nested_n": int64(-9007199254740991),
		},
	})
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	intBoundariesBytes, err := EncodeMap(map[string]any{
		"i32_min":       int32(-2147483648),
		"i32_max":       int32(2147483647),
		"i32_neg1":      int32(-1),
		"i64_zero":      int64(0),
		"i64_u32_edge":  int64(4294967296),
		"i64_neg_u32":   int64(-4294967296),
		"i64_safe_max":  int64(9007199254740991),
		"i64_safe_min":  int64(-9007199254740991),
		"i64_signed_hi": int64(-1),
	})
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	handshakeRespMap := map[string]any{
		"status":           "ok",
		"boot_instance_id": "a4f91c028b77e310",
		"runtime": map[string]any{
			"language":     "java",
			"version":      "1.8.0_402",
			"container":    "Apache Tomcat/9.0",
			"os":           "linux",
			"arch":         "amd64",
			"work_dir":     "/usr/local/tomcat",
			"path_sep":     "/",
			"worker_model": "resident",
			"reactive":     false,
		},
		"capabilities": map[string]any{
			"memory_resident":   true,
			"local_cache_store": "collectible_loader",
			"websocket_upgrade": true,
			"http2_trailers":    true,
			"chunked_streaming": true,
			"reverse_outbound":  false,
		},
		"limits": map[string]any{
			"max_payload_bytes":  int32(262144),
			"max_cache_bytes":    int32(2097152),
			"max_cached_plugins": int32(16),
		},
		"cached_plugins": []any{"fs.manager@2.0.0"},
		"builtin_apis":   []any{"sys.env_probe"},
	}
	nestedHandshakeBytes, err := EncodeMap(handshakeRespMap)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	now := uint32(1800000000)
	var traceID [envelope.TraceIDSize]byte
	for i := range traceID {
		traceID[i] = byte(0x50 + i)
	}
	var clientSalt, serverSalt [envelope.SessionSaltSize]byte
	for i := range clientSalt {
		clientSalt[i] = byte(0x10 + i)
		serverSalt[i] = byte(0x20 + i)
	}

	makeStatelessNonce := func(seed byte) [envelope.NonceSize]byte {
		var n [envelope.NonceSize]byte
		binary.BigEndian.PutUint32(n[0:4], now)
		for i := 4; i < envelope.NonceSize; i++ {
			n[i] = seed + byte(i)
		}
		return n
	}

	makeOuterNonce := func(seed byte) [envelope.OuterNonceSize]byte {
		var n [envelope.OuterNonceSize]byte
		for i := range n {
			n[i] = seed + byte(i*7+3)
		}
		return n
	}

	hsReqPlain, err := EncodeMap(map[string]any{"ver": int32(envelope.ProtocolVer)})
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	hsReqWire, err := envelope.PackFrameWithOuterNonce(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		CipherSuite: envelope.SuiteAES128CTRHMACSHA256,
		EndpointID:  epID,
		Nonce:       makeStatelessNonce(0x10),
		TraceID:     traceID,
	}, makeOuterNonce(0x61), hsReqPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	aspHsReqWire, err := envelope.PackFrameWithOuterNonce(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		CipherSuite: envelope.SuiteChaCha20HMACSHA256,
		EndpointID:  epID,
		Nonce:       makeStatelessNonce(0x14),
		TraceID:     traceID,
	}, makeOuterNonce(0x62), hsReqPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	hsRespWire, err := envelope.PackFrameWithOuterNonce(keys, envelope.Header{
		Mode:        envelope.ModeHandshake,
		Flags:       envelope.FlagResponse,
		CipherSuite: envelope.SuiteAES128CTRHMACSHA256,
		EndpointID:  epID,
		Nonce:       makeStatelessNonce(0x18),
		TraceID:     traceID,
	}, makeOuterNonce(0x63), nestedHandshakeBytes)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	echoPlain, err := EncodeMap(map[string]any{
		"op":   "echo",
		"text": "NoOne NNEP/5.0",
		"data": []byte{0x00, 0x01, 0x02, 0xfe, 0xff},
		"meta": map[string]any{"items": []any{int32(1), int64(9007199254740991), true}},
	})
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	echoWire, err := envelope.PackFrameWithOuterNonce(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		CipherSuite: envelope.SuiteAES128CTRHMACSHA256,
		EndpointID:  epID,
		Nonce:       makeStatelessNonce(0x20),
		TraceID:     traceID,
	}, makeOuterNonce(0x64), echoPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	aspEchoWire, err := envelope.PackFrameWithOuterNonce(keys, envelope.Header{
		Mode:        envelope.ModeUnaryRPC,
		CipherSuite: envelope.SuiteChaCha20HMACSHA256,
		EndpointID:  epID,
		Nonce:       makeStatelessNonce(0x24),
		TraceID:     traceID,
	}, makeOuterNonce(0x65), echoPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	sessKeys, err := envelope.DeriveSessionKeys(keys.PRK, envelope.SuiteAES128GCM, clientSalt, serverSalt)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	codec, err := envelope.NewSessionCodec(sessKeys, true)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	argsBytes, err := EncodeMap(map[string]any{"path": "/sandbox/demo.bin"})
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	target := "fs.download"
	streamOpenPlain := make([]byte, 2+len(target)+len(argsBytes))
	streamOpenPlain[0] = 0x00
	streamOpenPlain[1] = byte(len(target))
	copy(streamOpenPlain[2:2+len(target)], target)
	copy(streamOpenPlain[2+len(target):], argsBytes)

	streamOpenWire, err := codec.SealFrame(envelope.ModeStreamOpen, 0, 1, streamOpenPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	streamDataWire, err := codec.SealFrame(envelope.ModeStreamData, 0, 1, []byte{0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08})
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	var winPayload [4]byte
	binary.BigEndian.PutUint32(winPayload[:], 65536)
	streamWindowWire, err := codec.SealFrame(envelope.ModeStreamWindow, 0, 1, winPayload[:])
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	streamCloseWire, err := codec.SealFrame(envelope.ModeStreamClose, envelope.SessFlagFIN, 1, nil)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	resetPlain := append([]byte{0x00, 0x11}, []byte("peer closed")...)
	streamResetWire, err := codec.SealFrame(envelope.ModeStreamReset, envelope.SessFlagError, 1, resetPlain)
	if err != nil {
		return GoldenVectors{}, keys, err
	}
	keepaliveWire, err := codec.SealFrame(envelope.ModeKeepalive, 0, 0, nil)
	if err != nil {
		return GoldenVectors{}, keys, err
	}

	aspReqNonce := makeStatelessNonce(0x40)
	aspRespNonce := envelope.DeriveDeterministicRespNonce(keys.E2CMacKey, aspReqNonce, now, "1800000000123", 1)
	aspRespOuterNonce := envelope.DeriveDeterministicRespOuterNonce(keys.E2CMacKey, aspReqNonce, "1800000000123", 1)

	tamperedAAD := append([]byte(nil), echoWire...)
	tamperedAAD[0] ^= 0x01
	tamperedCT := append([]byte(nil), echoWire...)
	tamperedCT[envelope.OuterNonceSize+envelope.HeaderSize] ^= 0x80
	tamperedTag := append([]byte(nil), echoWire...)
	tamperedTag[len(tamperedTag)-1] ^= 0x01

	depthBytes := make([]byte, 0, 18*5+1)
	for range MaxNTLVDepth + 1 {
		depthBytes = append(depthBytes, TagList, 0x00, 0x00, 0x00, 0x01)
	}
	depthBytes = append(depthBytes, TagNull)

	lenOverflowBytes := []byte{TagBytes, 0x00, 0x01, 0x00, 0x00, 0xaa, 0xbb}

	vectors := GoldenVectors{
		ProtocolVersion: envelope.ProtocolVer,
		Keys: GoldenKeyVectors{
			PSKHex:         hex.EncodeToString(psk),
			SiteBaseIDHex:  hex.EncodeToString(siteBaseID[:]),
			DefaultBaseHex: hex.EncodeToString(defaultBaseID[:]),
			WorkerSubIDHex: hex.EncodeToString(workerSubID[:]),
			EndpointIDHex:  hex.EncodeToString(epID[:]),
			PRKHex:         hex.EncodeToString(keys.PRK[:]),
			MagicHex:       hex.EncodeToString(keys.Magic[:]),
			C2EEncKeyHex:   hex.EncodeToString(keys.C2EEncKey[:]),
			C2EMacKeyHex:   hex.EncodeToString(keys.C2EMacKey[:]),
			E2CEncKeyHex:   hex.EncodeToString(keys.E2CEncKey[:]),
			E2CMacKeyHex:   hex.EncodeToString(keys.E2CMacKey[:]),
		},
		NTLV: GoldenNTLVVectors{
			EmptyMapHex:        hex.EncodeToString(emptyMapBytes),
			AllTagsHex:         hex.EncodeToString(allTagsBytes),
			IntBoundariesHex:   hex.EncodeToString(intBoundariesBytes),
			NestedHandshakeHex: hex.EncodeToString(nestedHandshakeBytes),
		},
		Frames: GoldenFrameVectors{
			TimestampUnix:          now,
			TraceIDHex:             hex.EncodeToString(traceID[:]),
			ClientSaltHex:          hex.EncodeToString(clientSalt[:]),
			ServerSaltHex:          hex.EncodeToString(serverSalt[:]),
			HandshakeReqWireHex:    hex.EncodeToString(hsReqWire),
			HandshakeRespWireHex:   hex.EncodeToString(hsRespWire),
			UnaryEchoReqWireHex:    hex.EncodeToString(echoWire),
			ASPHandshakeReqWireHex: hex.EncodeToString(aspHsReqWire),
			ASPUnaryEchoReqWireHex: hex.EncodeToString(aspEchoWire),
			StreamOpenWireHex:      hex.EncodeToString(streamOpenWire),
			StreamDataWireHex:      hex.EncodeToString(streamDataWire),
			StreamWindowWireHex:    hex.EncodeToString(streamWindowWire),
			StreamCloseWireHex:     hex.EncodeToString(streamCloseWire),
			StreamResetWireHex:     hex.EncodeToString(streamResetWire),
			KeepaliveWireHex:       hex.EncodeToString(keepaliveWire),
		},
		ASPRespNonce: GoldenASPNonceVector{
			ReqNonceHex:          hex.EncodeToString(aspReqNonce[:]),
			NowUnix:              now,
			NowMillisStr:         "1800000000123",
			Counter:              1,
			ExpectedRespHex:      hex.EncodeToString(aspRespNonce[:]),
			ExpectedRespOuterHex: hex.EncodeToString(aspRespOuterNonce[:]),
		},
		Negative: GoldenNegativeCases{
			TamperedAADWireHex:        hex.EncodeToString(tamperedAAD),
			TamperedCiphertextWireHex: hex.EncodeToString(tamperedCT),
			TamperedTagWireHex:        hex.EncodeToString(tamperedTag),
			ExpiredTimestampUnix:      now + envelope.MaxSkewSec + 1,
			NTLVDepthExceededHex:      hex.EncodeToString(depthBytes),
			NTLVLengthOverflowHex:     hex.EncodeToString(lenOverflowBytes),
		},
	}
	return vectors, keys, nil
}

func WriteGoldenVectorsJSON(path string) error {
	vectors, _, err := BuildGoldenVectors()
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(vectors, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
