package ntlv

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type polyglotCodecWorker struct {
	name      string
	cmd       *exec.Cmd
	stdinPipe io.WriteCloser
	stdin     *bufio.Writer
	stdout    *bufio.Reader
	stderr    *bytes.Buffer
}

func startNodeNTLVWorker(t *testing.T, connectorPath string) *polyglotCodecWorker {
	t.Helper()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available in PATH")
	}
	script := `'use strict';
const readline = require('readline');
const { encodeNTLV, decodeNTLV } = require(process.argv[1]);
const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on('line', (line) => {
  const hex = line.trim();
  if (!hex) return;
  try {
    const raw = Buffer.from(hex, 'hex');
    const val = decodeNTLV(raw, false);
    if (val === null && !(raw.length === 1 && raw[0] === 0)) {
      process.stdout.write('ERR:decode_null\n');
      return;
    }
    if (Object.getPrototypeOf({}) !== Object.prototype || ({}).polluted !== undefined) {
      process.stdout.write('ERR:prototype_polluted\n');
      return;
    }
    const out = encodeNTLV(val);
    process.stdout.write(out.toString('hex') + '\n');
  } catch (e) {
    process.stdout.write('ERR:' + (e && e.message ? e.message : String(e)) + '\n');
  }
});
`
	return spawnPolyglotWorker(t, "nodejs", nodeBin, "-e", script, connectorPath)
}

func startPHPNTLVWorker(t *testing.T, connectorPath string) *polyglotCodecWorker {
	t.Helper()
	phpBin, err := exec.LookPath("php")
	if err != nil {
		t.Skip("php binary not available in PATH")
	}
	script := `require $argv[1];
while (($line = fgets(STDIN)) !== false) {
    $hex = trim($line);
    if ($hex === '') continue;
    try {
        $raw = hex2bin($hex);
        if ($raw === false) {
            fwrite(STDOUT, "ERR:hex2bin\n");
            fflush(STDOUT);
            continue;
        }
        $val = NoOneConnector::decodeNTLV($raw);
        if ($val === null && $raw !== "\x00") {
            fwrite(STDOUT, "ERR:decode_null\n");
            fflush(STDOUT);
            continue;
        }
        $out = NoOneConnector::encodeNTLV($val);
        fwrite(STDOUT, bin2hex($out) . "\n");
        fflush(STDOUT);
    } catch (Throwable $e) {
        fwrite(STDOUT, "ERR:" . $e->getMessage() . "\n");
        fflush(STDOUT);
    }
}
`
	return spawnPolyglotWorker(t, "php", phpBin, "-r", script, connectorPath)
}

func spawnPolyglotWorker(t *testing.T, name, bin string, args ...string) *polyglotCodecWorker {
	t.Helper()
	cmd := exec.Command(bin, args...)
	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("%s StdinPipe: %v", name, err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("%s StdoutPipe: %v", name, err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("%s Start: %v", name, err)
	}
	w := &polyglotCodecWorker{
		name:      name,
		cmd:       cmd,
		stdinPipe: stdinPipe,
		stdin:     bufio.NewWriterSize(stdinPipe, 64*1024),
		stdout:    bufio.NewReaderSize(stdoutPipe, 256*1024),
		stderr:    &stderr,
	}
	t.Cleanup(func() {
		_ = stdinPipe.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})
	return w
}

func (w *polyglotCodecWorker) roundTripBatch(t *testing.T, frames [][]byte) [][]byte {
	t.Helper()
	// Write stdin concurrently while reading stdout so Win32 4 KiB pipes cannot deadlock.
	writeErrCh := make(chan error, 1)
	go func() {
		for i, frame := range frames {
			if _, err := w.stdin.WriteString(hex.EncodeToString(frame)); err != nil {
				_ = w.stdinPipe.Close()
				writeErrCh <- fmt.Errorf("%s write frame %d: %w", w.name, i, err)
				return
			}
			if err := w.stdin.WriteByte('\n'); err != nil {
				_ = w.stdinPipe.Close()
				writeErrCh <- fmt.Errorf("%s write newline %d: %w", w.name, i, err)
				return
			}
		}
		if err := w.stdin.Flush(); err != nil {
			_ = w.stdinPipe.Close()
			writeErrCh <- fmt.Errorf("%s flush batch: %w", w.name, err)
			return
		}
		_ = w.stdinPipe.Close()
		writeErrCh <- nil
	}()

	results := make([][]byte, len(frames))
	for i := range frames {
		line, err := w.stdout.ReadString('\n')
		if err != nil && err != io.EOF {
			t.Fatalf("%s read frame %d: %v (stderr=%s)", w.name, i, err, w.stderr.String())
		}
		line = strings.TrimSpace(line)
		if line == "" {
			t.Fatalf("%s empty response at frame %d (stderr=%s)", w.name, i, w.stderr.String())
		}
		if strings.HasPrefix(line, "ERR:") {
			t.Fatalf("%s runtime failed at frame %d: %s (input=%x stderr=%s)", w.name, i, line, frames[i], w.stderr.String())
		}
		decoded, decErr := hex.DecodeString(line)
		if decErr != nil {
			t.Fatalf("%s invalid hex at frame %d (%q): %v", w.name, i, line, decErr)
		}
		results[i] = decoded
	}
	if wErr := <-writeErrCh; wErr != nil {
		t.Fatalf("%v (stderr=%s)", wErr, w.stderr.String())
	}
	return results
}

func TestPolyglotNTLVDifferentialProperty(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")
	sharedCases := buildPolyglotNTLVCases(220, false)
	nodeOnlyCases := buildPolyglotNTLVCases(16, true)

	t.Run("nodejs", func(t *testing.T) {
		worker := startNodeNTLVWorker(t, filepath.Join(repoRoot, "runtimes", "connectors", "node", "NoOneConnector.js"))
		allCases := make([]any, 0, len(sharedCases)+len(nodeOnlyCases))
		allCases = append(allCases, sharedCases...)
		allCases = append(allCases, nodeOnlyCases...)
		assertPolyglotCanonicalBatch(t, worker, allCases)
	})

	t.Run("php", func(t *testing.T) {
		worker := startPHPNTLVWorker(t, filepath.Join(repoRoot, "runtimes", "connectors", "php", "NoOneConnector.php"))
		assertPolyglotCanonicalBatch(t, worker, sharedCases)
	})
}

func assertPolyglotCanonicalBatch(t *testing.T, worker *polyglotCodecWorker, values []any) {
	t.Helper()
	goFrames := make([][]byte, len(values))
	for i, val := range values {
		raw, err := Encode(val)
		if err != nil {
			t.Fatalf("case %d Go Encode failed: %v", i, err)
		}
		goFrames[i] = raw
	}

	rtFrames := worker.roundTripBatch(t, goFrames)
	for i, wantWire := range goFrames {
		gotWire := rtFrames[i]
		gotVal, err := Decode(gotWire)
		if err != nil {
			t.Fatalf("%s case %d Go Decode(runtimeWire) failed: %v\nwant=%x\ngot =%x", worker.name, i, err, wantWire, gotWire)
		}
		if !reflect.DeepEqual(values[i], gotVal) {
			t.Fatalf("%s case %d semantic mismatch:\nwant=%#v\ngot =%#v", worker.name, i, values[i], gotVal)
		}
		if !bytes.Equal(wantWire, gotWire) {
			t.Fatalf("%s case %d canonical wire mismatch:\nwant=%x\ngot =%x", worker.name, i, wantWire, gotWire)
		}
	}
}

func buildPolyglotNTLVCases(randomCount int, allowPHPArrayAmbiguity bool) []any {
	var cases []any

	if !allowPHPArrayAmbiguity {
		cases = append(cases,
			nil,
			true,
			false,
			int32(0),
			int32(-1),
			int32(1),
			int32(math.MinInt32),
			int32(math.MaxInt32),
			int64(0),
			int64(-1),
			int64(42),
			int64(math.MinInt32)-1,
			int64(math.MaxInt32)+1,
			int64(9007199254740991),
			int64(-9007199254740991),
			int64(9007199254740992),
			int64(-9007199254740992),
			int64(math.MinInt64),
			int64(math.MaxInt64),
			"",
			"\x00",
			"nul\x00mid\x00end",
			"中文 UTF-8 字符串 🔒🧪🚀 ！￥Ａ",
			[]byte{},
			[]byte{0x00, 0x01, 0x7f, 0x80, 0xfe, 0xff, 0x00},
			map[string]any{},
			map[string]any{
				"":            "empty-key",
				"__proto__":   map[string]any{"polluted": "never", "constructor": int32(7), "prototype": []byte{0x00, 0xff}},
				"constructor": []any{"fn-collision", true, nil, int64(math.MinInt64)},
				"prototype":   "proto-val\x00raw",
				"toString":    int32(-42),
				"valueOf":     false,
				"hasOwnProperty": map[string]any{
					"__proto__":   []any{int32(math.MinInt32), int32(math.MaxInt32), int64(math.MaxInt64)},
					"constructor": "nested-ctor",
					"prototype":   "nested-proto",
					"":            []byte{0x00},
				},
				"Ａ_fullwidth": "bmp-high-uFF21",
				"🔒_emoji":     "astral-u1F512",
				"中文键":         "汉字值\x00🚀",
			},
		)
	} else {
		cases = append(cases,
			[]any{},
			map[string]any{"0": "numeric-zero-key", "__proto__": []any{}},
			map[string]any{"0": int32(1), "1": []any{}, "constructor": map[string]any{}},
		)
	}

	rng := rand.New(rand.NewPCG(0x4e544c565f444946, 0x504f4c59474c4f54))
	for i := range randomCount {
		root := genRandomNTLVMap(rng, 0, allowPHPArrayAmbiguity)
		if i%5 == 0 {
			root["__proto__"] = genRandomNTLVValue(rng, 1, allowPHPArrayAmbiguity)
			root["constructor"] = genRandomNTLVValue(rng, 1, allowPHPArrayAmbiguity)
			root["prototype"] = genRandomNTLVValue(rng, 1, allowPHPArrayAmbiguity)
		}
		if i%7 == 0 {
			root[""] = genRandomNTLVValue(rng, 1, allowPHPArrayAmbiguity)
		}
		cases = append(cases, root)
	}
	return cases
}

var specialKeyPool = []string{
	"__proto__",
	"constructor",
	"prototype",
	"",
	"toString",
	"valueOf",
	"then",
	"key\x00nul",
	"中文_键",
	"！fullwidth",
	"🧪_emoji",
	"Authorization",
	"Cookie",
	"x-trace-id",
	"alpha",
	"beta",
}

var boundaryInt32Pool = []int32{
	0, 1, -1, 127, -128, 32767, -32768, math.MaxInt32, math.MinInt32,
}

var boundaryInt64Pool = []int64{
	0, 1, -1,
	int64(math.MaxInt32), int64(math.MinInt32),
	int64(math.MaxInt32) + 1, int64(math.MinInt32) - 1,
	9007199254740991, -9007199254740991,
	9007199254740992, -9007199254740992,
	math.MaxInt64, math.MinInt64,
}

func genRandomNTLVMap(rng *rand.Rand, depth int, allowPHPArrayAmbiguity bool) map[string]any {
	count := rng.IntN(6)
	m := make(map[string]any, count+1)
	for i := range count {
		var k string
		if rng.IntN(2) == 0 {
			k = specialKeyPool[rng.IntN(len(specialKeyPool))]
		} else {
			k = fmt.Sprintf("k_%d_%s", i, genRandomUTF8(rng))
		}
		if !allowPHPArrayAmbiguity && isPHPIntegerKey(k) {
			k = "s_" + k
		}
		m[k] = genRandomNTLVValue(rng, depth+1, allowPHPArrayAmbiguity)
	}
	return m
}

func genRandomNTLVValue(rng *rand.Rand, depth int, allowPHPArrayAmbiguity bool) any {
	maxKind := 8
	if depth >= 4 {
		maxKind = 6
	}
	switch rng.IntN(maxKind) {
	case 0:
		return nil
	case 1:
		return rng.IntN(2) == 1
	case 2:
		if rng.IntN(2) == 0 {
			return boundaryInt32Pool[rng.IntN(len(boundaryInt32Pool))]
		}
		return int32(rng.Uint32())
	case 3:
		if rng.IntN(2) == 0 {
			return boundaryInt64Pool[rng.IntN(len(boundaryInt64Pool))]
		}
		return int64(rng.Uint64())
	case 4:
		return genRandomUTF8(rng)
	case 5:
		n := rng.IntN(24)
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rng.IntN(256))
		}
		if n > 0 && rng.IntN(3) == 0 {
			b[rng.IntN(n)] = 0x00
		}
		return b
	case 6:
		minLen := 1
		if allowPHPArrayAmbiguity {
			minLen = 0
		}
		n := minLen + rng.IntN(4)
		items := make([]any, n)
		for i := range items {
			items[i] = genRandomNTLVValue(rng, depth+1, allowPHPArrayAmbiguity)
		}
		return items
	default:
		return genRandomNTLVMap(rng, depth+1, allowPHPArrayAmbiguity)
	}
}

var utf8Fragments = []string{
	"",
	"ascii",
	"\x00",
	"a\x00b",
	"中文",
	"日本語",
	"🔒🚀🧪",
	"￥！Ａ",
	"line1\r\nline2\tend",
}

func genRandomUTF8(rng *rand.Rand) string {
	parts := 1 + rng.IntN(3)
	var b strings.Builder
	for range parts {
		b.WriteString(utf8Fragments[rng.IntN(len(utf8Fragments))])
	}
	return b.String()
}

func isPHPIntegerKey(k string) bool {
	if k == "" {
		return false
	}
	start := 0
	if k[0] == '-' {
		if len(k) == 1 {
			return false
		}
		start = 1
	}
	if k[start] == '0' && len(k)-start > 1 {
		return false
	}
	for i := start; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	return true
}
