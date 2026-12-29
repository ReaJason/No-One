package procnet

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"strings"
	"testing"

	"noone/internal/comm/sessiontest"
)

func TestParseLinuxProcAndNetCorrelation(t *testing.T) {
	procRaw := "1\t0\t0\tS\tsystemd\t/sbin/init\n" +
		"123\t1\t33\tS\tnginx\tnginx: worker process\n"
	uidRaw := "0\troot\n33\twww-data\n"
	// 0100007F:0050 -> 127.0.0.1:80, 00000000:0000 -> 0.0.0.0:0, state 0A -> LISTEN
	// 00000000000000000000000001000000:01BB -> ::1:443
	netRaw := "t\t0100007F:0050\t00000000:0000\t0A\t123\n" +
		"t6\t00000000000000000000000001000000:01BB\t00000000000000000000000000000000:0000\t0A\t123\n" +
		"u\t00000000:0035\t00000000:0000\t07\t1\n"

	procs := ParseProcesses("lp", procRaw, uidRaw)
	if len(procs) != 2 {
		t.Fatalf("got %d procs, want 2", len(procs))
	}
	if procs[1].User != "www-data" || procs[1].Name != "nginx" || procs[1].Command != "nginx: worker process" {
		t.Fatalf("unexpected proc[1]: %+v", procs[1])
	}

	ports := ParsePorts("ln", netRaw)
	if len(ports) != 3 {
		t.Fatalf("got %d ports, want 3", len(ports))
	}
	if ports[0].LocalAddr != "127.0.0.1" || ports[0].LocalPort != 80 || ports[0].State != "LISTEN" {
		t.Fatalf("unexpected port[0]: %+v", ports[0])
	}
	if ports[1].LocalAddr != "::1" || ports[1].LocalPort != 443 || ports[1].Protocol != "tcp6" {
		t.Fatalf("unexpected port[1]: %+v", ports[1])
	}
	if ports[2].LocalPort != 53 || ports[2].State != "UNCONN" {
		t.Fatalf("unexpected port[2]: %+v", ports[2])
	}

	snap := CorrelateAndSummarize("linux", ModeAll, "procfs", 12, false, nil, procs, ports)
	if snap.Summary.ProcessCount != 2 || snap.Summary.PortCount != 3 || snap.Summary.ListeningCount != 2 || snap.Summary.CorrelatedPIDCount != 2 {
		t.Fatalf("unexpected summary: %+v", snap.Summary)
	}
	if snap.Processes[1].PortCount != 2 {
		t.Fatalf("expected nginx port_count=2, got %d", snap.Processes[1].PortCount)
	}
	if snap.Ports[0].Process != "nginx" {
		t.Fatalf("expected correlated process nginx, got %+v", snap.Ports[0])
	}
}

func TestParseWindowsTasklistAndNetstat(t *testing.T) {
	tasklist := "\"System Idle Process\",\"0\",\"Services\",\"0\",\"8 K\"\n" +
		"\"node.exe\",\"4020\",\"Console\",\"1\",\"65,536 K\"\n"
	netstat := "TCP    0.0.0.0:3000           0.0.0.0:0              LISTENING       4020\n" +
		"TCP    [::1]:3000             [::1]:54321            ESTABLISHED     4020\n" +
		"UDP    0.0.0.0:5353           *:*                                    4020\n"

	procs := ParseProcesses("wt", tasklist, "")
	if len(procs) != 2 || procs[1].PID != 4020 || procs[1].Name != "node.exe" {
		t.Fatalf("unexpected windows procs: %+v", procs)
	}
	ports := ParsePorts("wn", netstat)
	if len(ports) != 3 {
		t.Fatalf("got %d windows ports, want 3", len(ports))
	}
	if ports[0].State != "LISTEN" || ports[0].LocalPort != 3000 || ports[0].PID != 4020 {
		t.Fatalf("unexpected port[0]: %+v", ports[0])
	}
	if ports[1].Protocol != "tcp6" || ports[1].LocalAddr != "::1" || ports[1].RemotePort != 54321 {
		t.Fatalf("unexpected port[1]: %+v", ports[1])
	}
	if ports[2].Protocol != "udp" || ports[2].State != "UNCONN" {
		t.Fatalf("unexpected port[2]: %+v", ports[2])
	}

	snap := CorrelateAndSummarize("windows", ModeAll, "win-cmd", 30, false, nil, procs, ports)
	if snap.Summary.CorrelatedPIDCount != 1 || snap.Summary.ListeningCount != 1 || snap.Summary.EstablishedCount != 1 {
		t.Fatalf("unexpected windows summary: %+v", snap.Summary)
	}
}

func TestParseUnixPSAndLsofF(t *testing.T) {
	psRaw := "  512     1 alice /usr/local/bin/node server.js --port 8080\n"
	lsofRaw := "p512\nf12\nPTCP\nn127.0.0.1:8080\nTST=LISTEN\nf13\nPTCP\nn127.0.0.1:8080->127.0.0.1:52100\nTST=ESTABLISHED\n"

	procs := ParseProcesses("ps", psRaw, "")
	if len(procs) != 1 || procs[0].Name != "node" || procs[0].User != "alice" {
		t.Fatalf("unexpected unix procs: %+v", procs)
	}
	ports := ParsePorts("lf", lsofRaw)
	if len(ports) != 2 {
		t.Fatalf("got %d lsof ports, want 2", len(ports))
	}
	if ports[0].LocalPort != 8080 || ports[0].State != "LISTEN" || ports[0].PID != 512 {
		t.Fatalf("unexpected lsof port[0]: %+v", ports[0])
	}
	if ports[1].RemotePort != 52100 || ports[1].State != "ESTABLISHED" {
		t.Fatalf("unexpected lsof port[1]: %+v", ports[1])
	}
}

func TestGzipPayloadDecode(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte("hello procnet")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := decodePayloadBytes(buf.Bytes(), true)
	if err != nil {
		t.Fatalf("decodePayloadBytes: %v", err)
	}
	if got != "hello procnet" {
		t.Fatalf("got %q, want %q", got, "hello procnet")
	}
}

func TestParseLongCommandLinePreserved(t *testing.T) {
	longCmd := "/usr/bin/java -Dapp.home=/opt/service " + strings.Repeat("-Darg=value1234567890 ", 40) + "-jar /opt/service/app.jar --tail-marker"
	if len(longCmd) <= 256 {
		t.Fatalf("expected test command longer than 256 bytes, got %d", len(longCmd))
	}

	lp := ParseProcesses("lp", "2048\t1\t0\tS\tjava\t"+longCmd+"\n", "0\troot\n")
	if len(lp) != 1 || lp[0].Command != longCmd {
		t.Fatalf("lp command mismatch: got %+v", lp)
	}

	wm := ParseProcesses("wm", "2048\t1\tjava.exe\t"+longCmd+"\n", "")
	if len(wm) != 1 || wm[0].Command != longCmd {
		t.Fatalf("wm command mismatch: got %+v", wm)
	}

	wp := ParseProcesses("wp", "2048\t612\tIIS APPPOOL\\DefaultAppPool\tw3wp.exe\t"+longCmd+"\n", "")
	if len(wp) != 1 || wp[0].PPID != 612 || wp[0].User != `IIS APPPOOL\DefaultAppPool` || wp[0].Name != "w3wp.exe" || wp[0].Command != longCmd {
		t.Fatalf("wp command mismatch: got %+v", wp)
	}

	ps := ParseProcesses("ps", "  2048     1 root "+longCmd+"\n", "")
	if len(ps) != 1 || ps[0].Command != longCmd {
		t.Fatalf("ps command mismatch: got %+v", ps)
	}
}

func TestParseWindowsProcTSVPartialPrivilegeAndWarning(t *testing.T) {
	wpRaw := "0\t0\t\tSystem Idle Process\t\n" +
		"4\t0\t\tSystem\t\n" +
		"644\t520\t\tsvchost.exe\t\n" +
		"5152\t1920\tIIS APPPOOL\\DefaultAppPool\tw3wp.exe\tc:\\windows\\system32\\inetsrv\\w3wp.exe -ap \"DefaultAppPool\"\n"
	netstat := "TCP    0.0.0.0:80             0.0.0.0:0              LISTENING       4\n" +
		"TCP    192.168.15.84:80       192.168.15.1:51234     ESTABLISHED     5152\n"

	_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x56}, 32), func(_ context.Context, _ map[string]any) map[string]any {
		return map[string]any{
			"status":      "ok",
			"runtime":     "dotnet",
			"cache_mode":  "appdomain_mem",
			"duration_ms": int64(9),
			"data": map[string]any{
				"ok": "1",
				"os": "windows",
				"pf": "wp",
				"nf": "wn",
				"p":  []byte(wpRaw),
				"n":  []byte(netstat),
				"z":  "0",
				"b":  "dotnet-win32+netstat",
				"ms": "9",
				"pw": `partial_proc_details_denied (1/2 processes restricted under IIS APPPOOL\DefaultAppPool)`,
			},
		}
	})

	cli := NewClient(sess, []byte("proc-net-dotnet"), "")
	snap, err := cli.CollectContext(context.Background(), SnapshotRequest{Mode: ModeAll})
	if err != nil {
		t.Fatalf("CollectContext: %v", err)
	}
	if snap.Backend != "dotnet-win32+netstat" || snap.Summary.ProcessCount != 4 || snap.Summary.CorrelatedPIDCount != 2 {
		t.Fatalf("unexpected snapshot summary: %+v", snap)
	}
	if len(snap.Warnings) != 1 || !strings.Contains(snap.Warnings[0], "partial_proc_details_denied") {
		t.Fatalf("expected partial_proc_details_denied warning, got %+v", snap.Warnings)
	}
	var w3wp, svchost *ProcessEntry
	for i := range snap.Processes {
		switch snap.Processes[i].PID {
		case 5152:
			w3wp = &snap.Processes[i]
		case 644:
			svchost = &snap.Processes[i]
		}
	}
	if w3wp == nil || w3wp.PPID != 1920 || w3wp.User != `IIS APPPOOL\DefaultAppPool` || w3wp.Name != "w3wp.exe" || !strings.Contains(w3wp.Command, `-ap "DefaultAppPool"`) || w3wp.PortCount != 1 {
		t.Fatalf("unexpected w3wp entry: %+v", w3wp)
	}
	if svchost == nil || svchost.PPID != 520 || svchost.Name != "svchost.exe" || svchost.User != "" || svchost.Command != "" {
		t.Fatalf("unexpected restricted svchost entry: %+v", svchost)
	}
}

func TestClientCollectRejectsMalformedEndpointPayload(t *testing.T) {
	cases := []struct {
		name string
		data map[string]any
	}{
		{
			name: "unknown process format",
			data: map[string]any{"ok": "1", "pf": "bogus", "nf": "", "p": []byte("1\t0\n"), "n": []byte{}, "z": "0"},
		},
		{
			name: "missing process format with payload",
			data: map[string]any{"ok": "1", "pf": "", "nf": "", "p": []byte("1\t0\n"), "n": []byte{}, "z": "0"},
		},
		{
			name: "unknown port format",
			data: map[string]any{"ok": "1", "pf": "", "nf": "bogus", "p": []byte{}, "n": []byte("TCP 0.0.0.0:80"), "z": "0"},
		},
		{
			name: "unsupported compression flag",
			data: map[string]any{"ok": "1", "pf": "lp", "nf": "", "p": []byte{}, "n": []byte{}, "z": "brotli"},
		},
		{
			name: "invalid duration",
			data: map[string]any{"ok": "1", "pf": "lp", "nf": "", "p": []byte{}, "n": []byte{}, "z": "0", "ms": "not-a-number"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, sess := sessiontest.NewServer(t, bytes.Repeat([]byte{0x55}, 32), func(_ context.Context, _ map[string]any) map[string]any {
				return map[string]any{
					"status":      "ok",
					"runtime":     "java",
					"cache_mode":  "classloader",
					"duration_ms": int64(3),
					"data":        tc.data,
				}
			})
			cli := NewClient(sess, []byte("proc-net-plugin-bytes"), "")
			_, err := cli.CollectContext(context.Background(), SnapshotRequest{Mode: ModeAll})
			if err == nil {
				t.Fatalf("expected decode_failed error for %s, got nil", tc.name)
			}
			if pe, ok := errors.AsType[*Error](err); !ok || pe.Code != "decode_failed" {
				t.Fatalf("got err=%v, want decode_failed", err)
			}
		})
	}
}
