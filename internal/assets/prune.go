package assets

import (
	"errors"
	"strings"
)

var ErrUnbalancedMuxMarkers = errors.New("assets: unbalanced mux source markers")

type muxMarker struct {
	index int
	end   int
	begin bool
}

func PruneMuxSource(source string, stateless bool) (string, error) {
	markers := findMuxMarkers(source)
	if !stateless {
		if len(markers) == 0 {
			return source, nil
		}
		if err := validateMuxMarkers(markers); err != nil {
			return "", err
		}
		return source, nil
	}
	var out strings.Builder
	position := 0
	for index := 0; index < len(markers); index++ {
		begin := markers[index]
		if !begin.begin || index+1 >= len(markers) || markers[index+1].begin {
			return "", ErrUnbalancedMuxMarkers
		}
		end := markers[index+1]
		out.WriteString(source[position:begin.index])
		position = end.end
		index++
	}
	out.WriteString(source[position:])
	return out.String(), nil
}

func validateMuxMarkers(markers []muxMarker) error {
	open := false
	for _, marker := range markers {
		if marker.begin == open {
			return ErrUnbalancedMuxMarkers
		}
		open = marker.begin
	}
	if open {
		return ErrUnbalancedMuxMarkers
	}
	return nil
}

func findMuxMarkers(source string) []muxMarker {
	markers := make([]muxMarker, 0)
	for position := 0; position < len(source); {
		lineEnd := strings.IndexByte(source[position:], '\n')
		next := len(source)
		if lineEnd >= 0 {
			lineEnd += position
			next = lineEnd + 1
		} else {
			lineEnd = len(source)
		}
		line := strings.TrimSpace(source[position:lineEnd])
		if line == "@mux:begin" || line == "@mux:end" {
			markers = append(markers, muxMarker{index: position, end: next, begin: line == "@mux:begin"})
		} else if strings.HasPrefix(line, "//") {
			body := strings.TrimSpace(line[2:])
			if body == "@mux:begin" || body == "@mux:end" {
				markers = append(markers, muxMarker{index: position, end: next, begin: body == "@mux:begin"})
			}
		} else if strings.HasPrefix(line, "/*") {
			end := strings.Index(line, "*/")
			if end >= 0 {
				body := strings.TrimSpace(line[2:end])
				if body == "@mux:begin" || body == "@mux:end" {
					markers = append(markers, muxMarker{index: position, end: next, begin: body == "@mux:begin"})
				}
			}
		}
		position = next
	}
	return markers
}
