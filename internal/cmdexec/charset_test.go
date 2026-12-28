package cmdexec

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	xunicode "golang.org/x/text/encoding/unicode"
)

func mustEncode(t *testing.T, enc encoding.Encoding, text string) []byte {
	t.Helper()
	b, err := enc.NewEncoder().Bytes([]byte(text))
	if err != nil {
		t.Fatalf("encode %q: %v", text, err)
	}
	return b
}

func TestNormalizeEncodingAliasesAndRejection(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", EncodingAuto},
		{"auto", EncodingAuto},
		{"UTF8", EncodingUTF8},
		{"utf-8", EncodingUTF8},
		{"CP936", EncodingGBK},
		{"ms936", EncodingGBK},
		{"gb2312", EncodingGBK},
		{"gb18030", EncodingGB18030},
		{"cp950", EncodingBig5},
		{"sjis", EncodingShiftJIS},
		{"CP932", EncodingShiftJIS},
		{"cp949", EncodingEUCKR},
		{"utf16le", EncodingUTF16LE},
		{"utf-16be", EncodingUTF16BE},
		{"cp1252", EncodingWindows1252},
		{"latin1", EncodingWindows1252},
		{"cp850", EncodingIBM850},
	}
	for _, tc := range cases {
		got, err := NormalizeEncoding(tc.in)
		if err != nil {
			t.Fatalf("NormalizeEncoding(%q) error = %v", tc.in, err)
		}
		if got != tc.want {
			t.Errorf("NormalizeEncoding(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	_, err := NormalizeEncoding("unsupported-xyz-999")
	if execErr, ok := errors.AsType[*Error](err); !ok || execErr.Code != "invalid_encoding" {
		t.Fatalf("NormalizeEncoding(invalid) = %v, want invalid_encoding", err)
	}
}

func TestDecodeOutputAutoDetectsWindowsCodepages(t *testing.T) {
	winGBKDir := " 驱动器 C 中的卷没有标签。\r\n 卷的序列号是 F083-5B6A\r\n\r\n C:\\Users\\Administrator\\Desktop\\apache-tomcat-8.5.96\\bin 的目录\r\n"
	winGBKIdErr := "'id' 不是内部或外部命令，也不是可运行的程序\r\n或批处理文件。\r\n"
	winBig5Dir := " 磁碟區 C 中的磁碟沒有標籤。\r\n 磁碟區序號: F083-5B6A\r\n\r\n C:\\Users\\Admin 的目錄\r\n"
	winShiftJIS := "'id' は、内部コマンドまたは外部コマンド、\r\n操作可能なプログラムまたはバッチ ファイルとして認識されていません。\r\n"
	winEUCKR := "'id'은(는) 내부 또는 외부 명령, 실행할 수 있는 프로그램, 또는\r\n배치 파일이 아닙니다.\r\n"
	win1252 := "Verzeichnis von C:\\Benutzer\\Müller\\Öffentlich\r\n"
	utf16Text := "Caption=Windows Server\r\n"

	t.Run("simplified chinese windows GBK without hint", func(t *testing.T) {
		rawOut := mustEncode(t, simplifiedchinese.GBK, winGBKDir)
		rawErr := mustEncode(t, simplifiedchinese.GBK, winGBKIdErr)
		out, errText, enc, err := DecodeOutput(rawOut, rawErr, EncodingAuto, false)
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingGBK {
			t.Fatalf("encoding = %q, want %q", enc, EncodingGBK)
		}
		if out != winGBKDir || errText != winGBKIdErr {
			t.Fatalf("decoded mismatch:\nout=%q\nerr=%q", out, errText)
		}
	})

	t.Run("simplified chinese windows GBK ignores misleading utf-8 file.encoding hint", func(t *testing.T) {
		rawErr := mustEncode(t, simplifiedchinese.GBK, winGBKIdErr)
		_, errText, enc, err := DecodeOutput(nil, rawErr, EncodingAuto, false, "UTF-8")
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingGBK {
			t.Fatalf("encoding = %q, want %q", enc, EncodingGBK)
		}
		if errText != winGBKIdErr {
			t.Fatalf("stderr = %q, want %q", errText, winGBKIdErr)
		}
	})

	t.Run("traditional chinese windows Big5", func(t *testing.T) {
		rawOut := mustEncode(t, traditionalchinese.Big5, winBig5Dir)
		out, _, enc, err := DecodeOutput(rawOut, nil, EncodingAuto, false)
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingBig5 {
			t.Fatalf("encoding = %q, want %q (decoded=%q)", enc, EncodingBig5, out)
		}
		if out != winBig5Dir {
			t.Fatalf("stdout = %q, want %q", out, winBig5Dir)
		}
	})

	t.Run("japanese windows Shift_JIS", func(t *testing.T) {
		rawErr := mustEncode(t, japanese.ShiftJIS, winShiftJIS)
		_, errText, enc, err := DecodeOutput(nil, rawErr, EncodingAuto, false)
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingShiftJIS {
			t.Fatalf("encoding = %q, want %q", enc, EncodingShiftJIS)
		}
		if errText != winShiftJIS {
			t.Fatalf("stderr = %q, want %q", errText, winShiftJIS)
		}
	})

	t.Run("korean windows EUC-KR", func(t *testing.T) {
		rawErr := mustEncode(t, korean.EUCKR, winEUCKR)
		_, errText, enc, err := DecodeOutput(nil, rawErr, EncodingAuto, false)
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingEUCKR {
			t.Fatalf("encoding = %q, want %q", enc, EncodingEUCKR)
		}
		if errText != winEUCKR {
			t.Fatalf("stderr = %q, want %q", errText, winEUCKR)
		}
	})

	t.Run("western european windows-1252", func(t *testing.T) {
		rawOut := mustEncode(t, charmap.Windows1252, win1252)
		out, _, enc, err := DecodeOutput(rawOut, nil, EncodingAuto, false)
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingWindows1252 {
			t.Fatalf("encoding = %q, want %q", enc, EncodingWindows1252)
		}
		if out != win1252 {
			t.Fatalf("stdout = %q, want %q", out, win1252)
		}
	})

	t.Run("utf-16le with BOM and without BOM", func(t *testing.T) {
		withBOM := mustEncode(t, xunicode.UTF16(xunicode.LittleEndian, xunicode.ExpectBOM), utf16Text)
		out, _, enc, err := DecodeOutput(withBOM, nil, EncodingAuto, false)
		if err != nil || enc != EncodingUTF16LE || out != utf16Text {
			t.Fatalf("BOM UTF-16LE got enc=%q out=%q err=%v", enc, out, err)
		}

		noBOM := mustEncode(t, xunicode.UTF16(xunicode.LittleEndian, xunicode.IgnoreBOM), utf16Text)
		out, _, enc, err = DecodeOutput(noBOM, nil, EncodingAuto, false)
		if err != nil || enc != EncodingUTF16LE || out != utf16Text {
			t.Fatalf("no-BOM UTF-16LE got enc=%q out=%q err=%v", enc, out, err)
		}
	})

	t.Run("utf-8 with BOM and truncated multi-byte tail stays utf-8", func(t *testing.T) {
		utf8Text := "中文UTF-8输出测试"
		withBOM := append([]byte{0xEF, 0xBB, 0xBF}, []byte(utf8Text)...)
		out, _, enc, err := DecodeOutput(withBOM, nil, EncodingAuto, false)
		if err != nil || enc != EncodingUTF8 || out != utf8Text {
			t.Fatalf("UTF-8 BOM got enc=%q out=%q err=%v", enc, out, err)
		}

		// Simulate hard byte truncation splitting the final 3-byte Chinese character.
		raw := []byte(utf8Text)
		split := raw[:len(raw)-1]
		out, _, enc, err = DecodeOutput(split, nil, EncodingAuto, true)
		if err != nil || enc != EncodingUTF8 {
			t.Fatalf("truncated UTF-8 got enc=%q out=%q err=%v", enc, out, err)
		}
		if !strings.HasPrefix(out, "中文UTF-8输出测") {
			t.Fatalf("truncated UTF-8 prefix corrupted: %q", out)
		}
	})

	t.Run("explicit non-utf8 hint disambiguates short sequence", func(t *testing.T) {
		shortBig5 := mustEncode(t, traditionalchinese.Big5, "目錄")
		out, _, enc, err := DecodeOutput(shortBig5, nil, EncodingAuto, false, "MS950")
		if err != nil {
			t.Fatalf("DecodeOutput: %v", err)
		}
		if enc != EncodingBig5 || out != "目錄" {
			t.Fatalf("got enc=%q out=%q, want big5 / 目錄", enc, out)
		}
	})

	t.Run("gb18030 four-byte character decodes cleanly", func(t *testing.T) {
		text := "驱动器测试𠀀"
		raw := mustEncode(t, simplifiedchinese.GB18030, text)
		out, _, enc, err := DecodeOutput(raw, nil, EncodingGB18030, false)
		if err != nil || enc != EncodingGB18030 || out != text {
			t.Fatalf("GB18030 got enc=%q out=%q err=%v", enc, out, err)
		}
		autoOut, _, autoEnc, err := DecodeOutput(raw, nil, EncodingAuto, false)
		if err != nil || autoEnc != EncodingGB18030 || autoOut != text {
			t.Fatalf("GB18030 auto got enc=%q out=%q err=%v", autoEnc, autoOut, err)
		}
	})
}

func TestClientExecDecodesGBKAndRejectsInvalidEncoding(t *testing.T) {
	gbkOut := mustEncode(t, simplifiedchinese.GBK, "驱动器 C 中的卷没有标签。\r\n")
	gbkErr := mustEncode(t, simplifiedchinese.GBK, "'id' 不是内部或外部命令。\r\n")

	client, calls := newLocalNNEPExecServer(t, func(args map[string][]byte) map[string][]byte {
		return map[string][]byte{
			"ok":          []byte("1"),
			"exit_code":   []byte("1"),
			"stdout":      gbkOut,
			"stderr":      gbkErr,
			"cwd":         []byte(`C:\tomcat\bin`),
			"backend":     []byte("ProcessBuilder"),
			"charset":     []byte("GBK"),
			"duration_ms": []byte("31"),
			"truncated":   []byte("0"),
		}
	})

	resp, err := client.Exec(ExecRequest{Cmd: "dir"})
	if err != nil {
		t.Fatalf("Exec(auto): %v", err)
	}
	if resp.Encoding != EncodingGBK {
		t.Fatalf("Encoding = %q, want %q", resp.Encoding, EncodingGBK)
	}
	if resp.Stdout != "驱动器 C 中的卷没有标签。\r\n" || resp.Stderr != "'id' 不是内部或外部命令。\r\n" {
		t.Fatalf("decoded mismatch: stdout=%q stderr=%q", resp.Stdout, resp.Stderr)
	}

	explicitResp, err := client.Exec(ExecRequest{Cmd: "dir", Encoding: "cp936"})
	if err != nil {
		t.Fatalf("Exec(cp936): %v", err)
	}
	if explicitResp.Encoding != EncodingGBK || explicitResp.Stdout != "驱动器 C 中的卷没有标签。\r\n" {
		t.Fatalf("explicit cp936 mismatch: %+v", explicitResp)
	}

	callsBefore := len(*calls)
	_, err = client.Exec(ExecRequest{Cmd: "dir", Encoding: "no-such-charset"})
	if execErr, ok := errors.AsType[*Error](err); !ok || execErr.Code != "invalid_encoding" {
		t.Fatalf("Exec(invalid encoding) = %v, want invalid_encoding", err)
	}
	if len(*calls) != callsBefore {
		t.Fatalf("invalid encoding should fail before invoking remote plugin")
	}
}
