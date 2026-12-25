package hooks

import "strings"

func renderBootstrapTemplate(source string, needReqChunk, needRespPull bool) string {
	var out strings.Builder
	out.Grow(len(source))
	skipping := false
	for _, line := range strings.SplitAfter(source, "\n") {
		switch strings.TrimSpace(line) {
		case "//@@NN_ANY_BEGIN":
			skipping = !(needReqChunk || needRespPull)
			continue
		case "//@@NN_REQ_BEGIN":
			skipping = !needReqChunk
			continue
		case "//@@NN_RESP_BEGIN":
			skipping = !needRespPull
			continue
		case "//@@NN_END":
			skipping = false
			continue
		}
		if !skipping {
			out.WriteString(line)
		}
	}
	return out.String()
}
