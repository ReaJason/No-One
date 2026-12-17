package cmdexec

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	xunicode "golang.org/x/text/encoding/unicode"
)

const (
	EncodingAuto        = "auto"
	EncodingUTF8        = "utf-8"
	EncodingGBK         = "gbk"
	EncodingGB18030     = "gb18030"
	EncodingBig5        = "big5"
	EncodingShiftJIS    = "shift_jis"
	EncodingEUCKR       = "euc-kr"
	EncodingUTF16LE     = "utf-16le"
	EncodingUTF16BE     = "utf-16be"
	EncodingWindows1252 = "windows-1252"
	EncodingWindows1251 = "windows-1251"
	EncodingWindows1250 = "windows-1250"
	EncodingIBM850      = "ibm850"
	EncodingIBM866      = "ibm866"
	EncodingIBM437      = "ibm437"
)

var encodingAliases = map[string]string{
	"auto":           EncodingAuto,
	"utf-8":          EncodingUTF8,
	"utf8":           EncodingUTF8,
	"us-ascii":       EncodingUTF8,
	"ascii":          EncodingUTF8,
	"gbk":            EncodingGBK,
	"cp936":          EncodingGBK,
	"ms936":          EncodingGBK,
	"gb2312":         EncodingGBK,
	"gb_2312-80":     EncodingGBK,
	"csgb2312":       EncodingGBK,
	"x-gbk":          EncodingGBK,
	"windows-936":    EncodingGBK,
	"gb18030":        EncodingGB18030,
	"gb-18030":       EncodingGB18030,
	"big5":           EncodingBig5,
	"big-5":          EncodingBig5,
	"cp950":          EncodingBig5,
	"ms950":          EncodingBig5,
	"x-ms950-hkscs":  EncodingBig5,
	"big5-hkscs":     EncodingBig5,
	"csbig5":         EncodingBig5,
	"shift_jis":      EncodingShiftJIS,
	"shift-jis":      EncodingShiftJIS,
	"sjis":           EncodingShiftJIS,
	"cp932":          EncodingShiftJIS,
	"ms932":          EncodingShiftJIS,
	"windows-31j":    EncodingShiftJIS,
	"cswindows31j":   EncodingShiftJIS,
	"euc-kr":         EncodingEUCKR,
	"euckr":          EncodingEUCKR,
	"cp949":          EncodingEUCKR,
	"ms949":          EncodingEUCKR,
	"x-windows-949":  EncodingEUCKR,
	"ks_c_5601-1987": EncodingEUCKR,
	"uhc":            EncodingEUCKR,
	"utf-16le":       EncodingUTF16LE,
	"utf16le":        EncodingUTF16LE,
	"utf-16":         EncodingUTF16LE,
	"utf16":          EncodingUTF16LE,
	"utf-16be":       EncodingUTF16BE,
	"utf16be":        EncodingUTF16BE,
	"windows-1252":   EncodingWindows1252,
	"cp1252":         EncodingWindows1252,
	"latin1":         EncodingWindows1252,
	"latin-1":        EncodingWindows1252,
	"iso-8859-1":     EncodingWindows1252,
	"iso8859-1":      EncodingWindows1252,
	"windows-1251":   EncodingWindows1251,
	"cp1251":         EncodingWindows1251,
	"windows-1250":   EncodingWindows1250,
	"cp1250":         EncodingWindows1250,
	"ibm850":         EncodingIBM850,
	"cp850":          EncodingIBM850,
	"ibm866":         EncodingIBM866,
	"cp866":          EncodingIBM866,
	"ibm437":         EncodingIBM437,
	"cp437":          EncodingIBM437,
}

// High-frequency character sets for disambiguating overlapping multi-byte CJK encodings
// (GBK, Big5, and EUC-KR share wide lead/trail byte ranges).
var (
	commonSimplifiedRunes  = runeSet("的一是不了人我在有他这为之大来以个中上们到说国和地也子时道出而要于就下得可你年生自会那后能对着事其里所去行过家十用发天如然作方成者多日都三小军二无同么经法当起与好看学进种将还分此心前面又定见只主没公从文件目录路径命令程序系统驱动器卷标签序列号内部外部批处理运行错误失败成功无法找到访问拒绝权限网络地址端口进程服务用户名密码版本时间日期字节可用空间总计回复来自")
	commonTraditionalRunes = runeSet("的一是不了人我在有他這為之大來以個中上們到說國和地也子時道出而要於就下得可你年生自會那後能對著事其裡所去行過家十用發天如然作方成者多日都三小軍二無同麼經法當起與好看學進種將還分此心前面又定見只主沒公從檔案目錄路徑命令程式系統磁碟區標籤序號內部外部批次執行錯誤失敗成功無法找到存取拒絕權限網路位址埠處理服務使用者名稱密碼版本時間日期位元組可用空間總計回覆來自")
	commonKoreanRunes      = runeSet("이가은는을를의에서로으로와과도만까지부터하다되다이다아닙니다습니다합니다됩니다있없수것등내부외부명령실행할프로그램배치파일디렉터리볼륨레이블일련번호드라이브오류실패성공권한거부찾경로시스템네트워크주소포트프로세스서비스사용자이름암호버전시간날짜바이트사용가능공간합계")
)

func runeSet(s string) map[rune]struct{} {
	m := make(map[rune]struct{}, len(s))
	for _, r := range s {
		m[r] = struct{}{}
	}
	return m
}

func NormalizeEncoding(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return EncodingAuto, nil
	}
	canonical, ok := encodingAliases[trimmed]
	if !ok {
		return "", &Error{
			Code:    "invalid_encoding",
			Message: fmt.Sprintf("unsupported character encoding %q", raw),
		}
	}
	return canonical, nil
}

func normalizeHintCharset(raw string) string {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" {
		return ""
	}
	canonical, ok := encodingAliases[trimmed]
	if !ok || canonical == EncodingAuto {
		return ""
	}
	return canonical
}

func lookupDecoder(name string) encoding.Encoding {
	switch name {
	case EncodingGBK:
		return simplifiedchinese.GBK
	case EncodingGB18030:
		return simplifiedchinese.GB18030
	case EncodingBig5:
		return traditionalchinese.Big5
	case EncodingShiftJIS:
		return japanese.ShiftJIS
	case EncodingEUCKR:
		return korean.EUCKR
	case EncodingUTF16LE:
		return xunicode.UTF16(xunicode.LittleEndian, xunicode.UseBOM)
	case EncodingUTF16BE:
		return xunicode.UTF16(xunicode.BigEndian, xunicode.UseBOM)
	case EncodingWindows1252:
		return charmap.Windows1252
	case EncodingWindows1251:
		return charmap.Windows1251
	case EncodingWindows1250:
		return charmap.Windows1250
	case EncodingIBM850:
		return charmap.CodePage850
	case EncodingIBM866:
		return charmap.CodePage866
	case EncodingIBM437:
		return charmap.CodePage437
	default:
		return nil
	}
}

func decodeWithEncoding(raw []byte, name string) string {
	if len(raw) == 0 {
		return ""
	}
	if name == EncodingUTF8 {
		raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
		if utf8.Valid(raw) {
			return string(raw)
		}
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	enc := lookupDecoder(name)
	if enc == nil {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	decoded, err := enc.NewDecoder().Bytes(raw)
	if err != nil {
		return strings.ToValidUTF8(string(raw), "\uFFFD")
	}
	if name == EncodingUTF16LE || name == EncodingUTF16BE {
		decoded = bytes.TrimPrefix(decoded, []byte{0xEF, 0xBB, 0xBF})
	}
	return string(decoded)
}

func DecodeOutput(stdoutRaw, stderrRaw []byte, requestedEncoding string, truncated bool, hints ...string) (string, string, string, error) {
	canonical, err := NormalizeEncoding(requestedEncoding)
	if err != nil {
		return "", "", "", err
	}
	if canonical != EncodingAuto {
		return decodeWithEncoding(stdoutRaw, canonical), decodeWithEncoding(stderrRaw, canonical), canonical, nil
	}
	resolved := detectOutputEncoding(stdoutRaw, stderrRaw, truncated, hints)
	return decodeWithEncoding(stdoutRaw, resolved), decodeWithEncoding(stderrRaw, resolved), resolved, nil
}

func detectOutputEncoding(stdoutRaw, stderrRaw []byte, truncated bool, hints []string) string {
	if len(stdoutRaw) == 0 && len(stderrRaw) == 0 {
		return EncodingUTF8
	}

	if bomEnc := detectBOM(stdoutRaw, stderrRaw); bomEnc != "" {
		return bomEnc
	}
	if utf16Enc := detectUTF16WithoutBOM(stdoutRaw, stderrRaw); utf16Enc != "" {
		return utf16Enc
	}
	if isValidUTF8Stream(stdoutRaw, truncated) && isValidUTF8Stream(stderrRaw, truncated) {
		return EncodingUTF8
	}

	// Non-UTF-8 bytes present: prioritize explicit non-UTF-8 OS/runtime charset hints
	// (e.g. Java sun.jnu.encoding/native.encoding or diagnostic snapshot charset) when
	// they cleanly decode the payload.
	seenHints := make(map[string]struct{}, len(hints))
	var singleByteHint string
	for _, rawHint := range hints {
		h := normalizeHintCharset(rawHint)
		if h == "" || h == EncodingUTF8 {
			continue
		}
		if _, dup := seenHints[h]; dup {
			continue
		}
		seenHints[h] = struct{}{}
		if isSingleByteEncoding(h) {
			if singleByteHint == "" {
				singleByteHint = h
			}
			continue
		}
		if hintDecodesCleanly(h, stdoutRaw, stderrRaw, truncated) {
			return h
		}
	}

	// Isolated single high bytes embedded in ASCII words (e.g. "Müller", "Öffentlich")
	// indicate a single-byte Western European codepage rather than a multi-byte CJK encoding.
	if looksLikeSingleByteLatin(stdoutRaw, stderrRaw) {
		if singleByteHint != "" {
			return singleByteHint
		}
		return EncodingWindows1252
	}

	// Score common multi-byte CJK codepages before falling back to single-byte charmaps.
	candidates := []string{EncodingGBK, EncodingGB18030, EncodingBig5, EncodingShiftJIS, EncodingEUCKR}
	bestName := ""
	bestScore := -1 << 30
	bestErrs := 1 << 30
	for _, cand := range candidates {
		score, errs, nonASCII := evaluateCandidate(cand, stdoutRaw, stderrRaw)
		if nonASCII == 0 {
			continue
		}
		maxAllowedErrs := max(1, nonASCII/8)
		if errs > maxAllowedErrs {
			continue
		}
		if score > bestScore || (score == bestScore && errs < bestErrs) {
			bestName = cand
			bestScore = score
			bestErrs = errs
		}
	}
	if bestName != "" && bestScore > 0 {
		return bestName
	}

	if singleByteHint != "" {
		return singleByteHint
	}
	return EncodingWindows1252
}

func isSingleByteEncoding(name string) bool {
	switch name {
	case EncodingWindows1252, EncodingWindows1251, EncodingWindows1250, EncodingIBM850, EncodingIBM866, EncodingIBM437:
		return true
	default:
		return false
	}
}

func looksLikeSingleByteLatin(streams ...[]byte) bool {
	highBytes := 0
	adjacentHighPairs := 0
	latinHighBytes := 0
	for _, s := range streams {
		for i := 0; i < len(s); i++ {
			b := s[i]
			if b < 0x80 {
				continue
			}
			highBytes++
			if b >= 0xC0 {
				latinHighBytes++
			}
			if i+1 < len(s) && s[i+1] >= 0x80 {
				adjacentHighPairs++
				i++
				highBytes++
				if s[i] >= 0xC0 {
					latinHighBytes++
				}
			}
		}
	}
	return highBytes > 0 && adjacentHighPairs == 0 && latinHighBytes*10 >= highBytes*7
}

func detectBOM(streams ...[]byte) string {
	for _, s := range streams {
		if len(s) >= 3 && s[0] == 0xEF && s[1] == 0xBB && s[2] == 0xBF {
			return EncodingUTF8
		}
		if len(s) >= 2 && s[0] == 0xFF && s[1] == 0xFE {
			return EncodingUTF16LE
		}
		if len(s) >= 2 && s[0] == 0xFE && s[1] == 0xFF {
			return EncodingUTF16BE
		}
	}
	return ""
}

func detectUTF16WithoutBOM(streams ...[]byte) string {
	for _, s := range streams {
		if len(s) < 4 || len(s)%2 != 0 || bytes.IndexByte(s, 0x00) < 0 {
			continue
		}
		pairs := len(s) / 2
		leASCII := 0
		beASCII := 0
		for i := 0; i < len(s); i += 2 {
			b0, b1 := s[i], s[i+1]
			if b1 == 0x00 && isCommonTextByte(b0) {
				leASCII++
			}
			if b0 == 0x00 && isCommonTextByte(b1) {
				beASCII++
			}
		}
		if leASCII*10 >= pairs*4 && leASCII > beASCII*2 {
			return EncodingUTF16LE
		}
		if beASCII*10 >= pairs*4 && beASCII > leASCII*2 {
			return EncodingUTF16BE
		}
	}
	return ""
}

func isCommonTextByte(b byte) bool {
	return (b >= 0x20 && b <= 0x7E) || b == '\r' || b == '\n' || b == '\t'
}

// isValidUTF8Stream accepts strictly valid UTF-8 and, when truncated at a fixed byte
// boundary, tolerates up to 3 trailing incomplete UTF-8 bytes from a split code point.
func isValidUTF8Stream(raw []byte, truncated bool) bool {
	if len(raw) == 0 || utf8.Valid(raw) {
		return true
	}
	if !truncated {
		return false
	}
	limit := min(3, len(raw))
	for trim := 1; trim <= limit; trim++ {
		prefix := raw[:len(raw)-trim]
		if len(prefix) > 0 && utf8.Valid(prefix) {
			tail := raw[len(raw)-trim:]
			if isIncompleteUTF8Prefix(tail) {
				return true
			}
		}
	}
	return false
}

func isIncompleteUTF8Prefix(tail []byte) bool {
	if len(tail) == 0 || len(tail) > 3 {
		return false
	}
	lead := tail[0]
	var expected int
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		expected = 2
	case lead >= 0xE0 && lead <= 0xEF:
		expected = 3
	case lead >= 0xF0 && lead <= 0xF4:
		expected = 4
	default:
		return false
	}
	if len(tail) >= expected {
		return false
	}
	for i := 1; i < len(tail); i++ {
		if tail[i]&0xC0 != 0x80 {
			return false
		}
	}
	return true
}

func hintDecodesCleanly(name string, stdoutRaw, stderrRaw []byte, truncated bool) bool {
	_, errs, nonASCII := evaluateCandidate(name, stdoutRaw, stderrRaw)
	if nonASCII == 0 {
		return false
	}
	if errs == 0 {
		return true
	}
	return truncated && errs <= 2
}

func evaluateCandidate(name string, stdoutRaw, stderrRaw []byte) (score, errs, nonASCII int) {
	s1, e1, n1 := scoreStream(name, stdoutRaw)
	s2, e2, n2 := scoreStream(name, stderrRaw)
	return s1 + s2, e1 + e2, n1 + n2
}

func scoreStream(name string, raw []byte) (score, errs, nonASCII int) {
	if len(raw) == 0 {
		return 0, 0, 0
	}
	enc := lookupDecoder(name)
	if enc == nil {
		return -1 << 20, len(raw), 0
	}
	decoded, err := enc.NewDecoder().Bytes(raw)
	if err != nil {
		return -1 << 20, len(raw), 0
	}

	switch name {
	case EncodingGBK, EncodingGB18030:
		score += scoreGBKByteDistribution(raw)
	case EncodingBig5:
		score += scoreBig5ByteDistribution(raw)
	case EncodingEUCKR:
		score += scoreEUCKRByteDistribution(raw)
	}

	var halfWidthKana, totalCJK, hangulCount, kanaCount, commonHits, noiseCount int
	for _, r := range string(decoded) {
		if r < 0x80 {
			continue
		}
		nonASCII++
		if r == utf8.RuneError {
			errs++
			score -= 120
			continue
		}
		switch name {
		case EncodingGBK, EncodingGB18030:
			if _, ok := commonSimplifiedRunes[r]; ok {
				commonHits++
				score += 10
			}
		case EncodingBig5:
			if _, ok := commonTraditionalRunes[r]; ok {
				commonHits++
				score += 10
			}
		case EncodingEUCKR:
			if _, ok := commonKoreanRunes[r]; ok {
				commonHits++
				score += 12
			}
		}

		switch {
		case r >= 0x4E00 && r <= 0x9FFF:
			totalCJK++
			if name == EncodingEUCKR {
				score -= 2
			} else {
				score += 2
			}
		case (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF01 && r <= 0xFF5E):
			score += 4
		case (r >= 0x3040 && r <= 0x309F) || (r >= 0x30A0 && r <= 0x30FF):
			kanaCount++
			if name == EncodingShiftJIS {
				score += 14
			} else {
				noiseCount++
				score -= 12
			}
		case r >= 0xFF61 && r <= 0xFF9F:
			halfWidthKana++
			if name == EncodingShiftJIS {
				score -= 8
			} else {
				noiseCount++
				score -= 12
			}
		case r >= 0xAC00 && r <= 0xD7A3:
			hangulCount++
			if name == EncodingEUCKR {
				score += 3
			}
		case r >= 0x3130 && r <= 0x318F:
			noiseCount++
			score -= 8
		case (r >= 0x2500 && r <= 0x257F) || (r >= 0x3300 && r <= 0x33FF) || (r >= 0x0370 && r <= 0x04FF):
			// Box drawing, CJK compatibility units, Greek/Cyrillic symbols frequently appear
			// when one CJK codepage is mis-decoded as another.
			noiseCount++
			score -= 10
		case (r >= 0xE000 && r <= 0xF8FF) || r < 0xA0:
			noiseCount++
			score -= 15
		}
	}

	if name == EncodingGBK && errs == 0 && nonASCII > 0 {
		score++
	}
	if name == EncodingEUCKR {
		if hangulCount == 0 && totalCJK > 0 {
			score -= totalCJK * 5
		}
		if hangulCount >= 4 && commonHits == 0 {
			score -= hangulCount * 4
		}
	}
	if name == EncodingShiftJIS && kanaCount == 0 && halfWidthKana > 0 {
		score -= halfWidthKana * 6
	}
	if noiseCount > 0 && commonHits == 0 {
		score -= noiseCount * 6
	}
	return score, errs, nonASCII
}

func scoreGBKByteDistribution(raw []byte) int {
	score := 0
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < 0x80 {
			i++
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		b2 := raw[i+1]
		switch {
		case b >= 0xB0 && b <= 0xD7 && b2 >= 0xA1 && b2 <= 0xFE:
			score += 5
			i += 2
		case b >= 0xA1 && b <= 0xA9 && b2 >= 0xA1 && b2 <= 0xFE:
			score += 3
			i += 2
		case b >= 0x81 && b <= 0xFE && ((b2 >= 0x40 && b2 <= 0x7E) || (b2 >= 0x80 && b2 <= 0xFE)):
			if b2 < 0x80 {
				score -= 2
			}
			i += 2
		default:
			i++
		}
	}
	return score
}

func scoreBig5ByteDistribution(raw []byte) int {
	score := 0
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < 0x80 {
			i++
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		b2 := raw[i+1]
		validTrail := (b2 >= 0x40 && b2 <= 0x7E) || (b2 >= 0xA1 && b2 <= 0xFE)
		switch {
		case b >= 0xA4 && b <= 0xC6 && validTrail:
			score += 5
			i += 2
		case b >= 0xA1 && b <= 0xA3 && validTrail:
			score += 3
			i += 2
		case b >= 0x81 && b <= 0xFE && validTrail:
			i += 2
		default:
			i++
		}
	}
	return score
}

func scoreEUCKRByteDistribution(raw []byte) int {
	score := 0
	for i := 0; i < len(raw); {
		b := raw[i]
		if b < 0x80 {
			i++
			continue
		}
		if i+1 >= len(raw) {
			break
		}
		b2 := raw[i+1]
		switch {
		case b >= 0xB0 && b <= 0xC8 && b2 >= 0xA1 && b2 <= 0xFE:
			// KS X 1001 common Hangul syllable block.
			score += 3
			i += 2
		case b >= 0x81 && b <= 0xFE && ((b2 >= 0x41 && b2 <= 0x5A) || (b2 >= 0x61 && b2 <= 0x7A) || (b2 >= 0x81 && b2 <= 0xFE)):
			// CP949 extended rare syllables or Hanja block.
			score -= 3
			i += 2
		default:
			i++
		}
	}
	return score
}
