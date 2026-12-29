package dubbo

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	hessian2 "github.com/apache/dubbo-go-hessian2"
)

const (
	HeaderLength    = 16
	DefaultMaxBody  = 8 * 1024 * 1024
	protocolVersion = "2.0.2"

	magicHigh = 0xda
	magicLow  = 0xbb

	flagRequest = 0x80
	flagTwoWay  = 0x40
	flagEvent   = 0x20
	serialMask  = 0x1f
	serialHess2 = 2
	hessianNull = 'N'

	StatusOK              byte = 20
	StatusClientTimeout   byte = 30
	StatusServerTimeout   byte = 31
	StatusBadRequest      byte = 40
	StatusBadResponse     byte = 50
	StatusServiceNotFound byte = 60
	StatusServiceError    byte = 70
	StatusServerError     byte = 80
	StatusClientError     byte = 90

	responseOK   = StatusOK
	resultError  = 0
	resultValue  = 1
	resultNull   = 2
	resultErrAtt = 3
	resultValAtt = 4
	resultNulAtt = 5
)

var ErrRequestBodyTooLarge = errors.New("dubbo request body exceeds frame limit")

type Request struct {
	Service           string
	Version           string
	Method            string
	ParameterDesc     string
	Arguments         []any
	Attachments       map[string]any
	ProtocolVersion   string
	SerializationMask byte
}

type Response struct {
	Status      byte
	Value       any
	Attachments map[any]any
}

type RemoteError struct {
	Status  byte
	Message string
	Value   any
}

func (e *RemoteError) Error() string {
	if e.Status != responseOK {
		return fmt.Sprintf("dubbo remote status %d: %s", e.Status, e.Message)
	}
	return fmt.Sprintf("dubbo remote exception: %s", e.Message)
}

type ProtocolError struct {
	Message string
	Err     error
}

func (e *ProtocolError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("dubbo protocol: %s: %v", e.Message, e.Err)
	}
	return fmt.Sprintf("dubbo protocol: %s", e.Message)
}

func (e *ProtocolError) Unwrap() error {
	return e.Err
}

func EncodeRequestFrame(requestID uint64, req Request) ([]byte, error) {
	return EncodeRequestFrameWithLimit(requestID, req, DefaultMaxBody)
}

func EncodeRequestFrameWithLimit(requestID uint64, req Request, maxBody int) ([]byte, error) {
	if maxBody <= 0 {
		return nil, &ProtocolError{Message: fmt.Sprintf("invalid frame body limit %d", maxBody)}
	}
	if req.Service == "" {
		return nil, &ProtocolError{Message: "service is required"}
	}
	if req.Method == "" {
		return nil, &ProtocolError{Message: "method is required"}
	}
	version := req.ProtocolVersion
	if version == "" {
		version = protocolVersion
	}
	serialization := req.SerializationMask & serialMask
	if serialization == 0 {
		serialization = serialHess2
	}

	encoder := hessian2.NewEncoder()
	values := make([]any, 0, len(req.Arguments)+6)
	values = append(values, version, req.Service, req.Version, req.Method, req.ParameterDesc)
	values = append(values, req.Arguments...)
	attachments := req.Attachments
	if attachments == nil {
		attachments = map[string]any{}
	}
	values = append(values, attachments)
	for _, value := range values {
		if err := encoder.Encode(value); err != nil {
			return nil, &ProtocolError{Message: "encode request body", Err: err}
		}
	}
	body := encoder.Buffer()
	if len(body) > maxBody {
		return nil, &ProtocolError{Message: "request body exceeds Dubbo frame limit", Err: ErrRequestBodyTooLarge}
	}

	frame := make([]byte, HeaderLength+len(body))
	frame[0] = magicHigh
	frame[1] = magicLow
	frame[2] = flagRequest | flagTwoWay | serialization
	frame[3] = 0
	binary.BigEndian.PutUint64(frame[4:12], requestID)
	binary.BigEndian.PutUint32(frame[12:16], uint32(len(body)))
	copy(frame[HeaderLength:], body)
	return frame, nil
}

func DecodeResponse(status byte, body []byte) (Response, error) {
	return DecodeResponseWithFlags(serialHess2, status, body)
}

func DecodeResponseWithFlags(flags, status byte, body []byte) (Response, error) {
	response := Response{Status: status}
	if status != responseOK {
		return response, decodeRemoteErrorResponse(flags, status, body)
	}
	if len(body) == 0 {
		return response, &ProtocolError{Message: "successful response has an empty body"}
	}
	decoder := hessian2.NewDecoder(body)
	flagValue, err := decoder.Decode()
	if err != nil {
		return response, &ProtocolError{Message: "decode result flag", Err: err}
	}
	flag, err := resultFlag(flagValue)
	if err != nil {
		return response, err
	}

	switch flag {
	case resultNull:
		return response, nil
	case resultNulAtt:
		attachments, err := decodeAttachments(decoder)
		if err != nil {
			return response, err
		}
		response.Attachments = attachments
		return response, nil
	case resultError, resultErrAtt:
		value, err := decoder.Decode()
		if err != nil {
			return response, &ProtocolError{Message: "decode remote exception", Err: err}
		}
		message := remoteExceptionMessage(value)
		if flag == resultErrAtt {
			attachments, attErr := decodeAttachments(decoder)
			if attErr != nil {
				return response, attErr
			}
			response.Attachments = attachments
		}
		return response, &RemoteError{Status: responseOK, Message: message, Value: value}
	case resultValue, resultValAtt:
		value, err := decoder.Decode()
		if err != nil {
			return response, &ProtocolError{Message: "decode response value", Err: err}
		}
		response.Value = value
		if flag == resultValAtt {
			attachments, attErr := decodeAttachments(decoder)
			if attErr != nil {
				return response, attErr
			}
			response.Attachments = attachments
		}
		return response, nil
	default:
		return response, &ProtocolError{Message: fmt.Sprintf("unsupported response result flag %d", flag)}
	}
}

func resultFlag(value any) (int, error) {
	switch flag := value.(type) {
	case int32:
		return int(flag), nil
	case int64:
		return int(flag), nil
	case int:
		return flag, nil
	case byte:
		return int(flag), nil
	case int16:
		return int(flag), nil
	default:
		return 0, &ProtocolError{Message: fmt.Sprintf("unexpected result flag type %T", value)}
	}
}

func decodeAttachments(decoder *hessian2.Decoder) (map[any]any, error) {
	value, err := decoder.Decode()
	if err != nil {
		return nil, &ProtocolError{Message: "decode response attachments", Err: err}
	}
	if value == nil {
		return nil, nil
	}
	switch attachments := value.(type) {
	case map[any]any:
		return attachments, nil
	case map[string]string:
		out := make(map[any]any, len(attachments))
		for key, item := range attachments {
			out[key] = item
		}
		return out, nil
	default:
		return nil, &ProtocolError{Message: fmt.Sprintf("unexpected attachments type %T", value)}
	}
}

func resultBytes(response Response) ([]byte, error) {
	switch value := response.Value.(type) {
	case []byte:
		return value, nil
	case nil:
		return nil, nil
	default:
		return nil, &ProtocolError{Message: fmt.Sprintf("bridge returned %T, want byte[]", value)}
	}
}

func stringify(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if value == nil {
		return "empty error response"
	}
	return fmt.Sprint(value)
}

func remoteExceptionMessage(value any) string {
	switch exception := value.(type) {
	case nil:
		return "remote exception"
	case string:
		return exception
	case error:
		return exception.Error()
	case map[any]any:
		for _, key := range []string{"detailMessage", "message", "cause"} {
			if message, ok := exception[key]; ok && message != nil {
				return stringify(message)
			}
		}
	case map[string]any:
		for _, key := range []string{"detailMessage", "message", "cause"} {
			if message, ok := exception[key]; ok && message != nil {
				return stringify(message)
			}
		}
	}
	return fmt.Sprint(value)
}

func EncodeResponseBody(value any, attachments map[string]string) ([]byte, error) {
	encoder := hessian2.NewEncoder()
	resultFlag := int32(resultValue)
	if len(attachments) > 0 {
		resultFlag = resultValAtt
	}
	if err := encoder.Encode(resultFlag); err != nil {
		return nil, err
	}
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	if len(attachments) > 0 {
		if err := encoder.Encode(attachments); err != nil {
			return nil, err
		}
	}
	return append([]byte(nil), encoder.Buffer()...), nil
}

func DecodeRequestBody(body []byte) (Request, error) {
	decoder := hessian2.NewDecoder(body)
	values := make([]any, 0, 5)
	for len(values) < 5 {
		value, err := decoder.Decode()
		if err != nil {
			return Request{}, &ProtocolError{Message: "decode request header values", Err: err}
		}
		values = append(values, value)
	}
	req := Request{
		ProtocolVersion: stringify(values[0]),
		Service:         stringify(values[1]),
		Version:         stringify(values[2]),
		Method:          stringify(values[3]),
		ParameterDesc:   stringify(values[4]),
	}
	argCount, err := parameterCount(req.ParameterDesc)
	if err != nil {
		return Request{}, err
	}
	for range argCount {
		arg, argErr := decoder.Decode()
		if argErr != nil {
			return Request{}, &ProtocolError{Message: "decode request arguments", Err: argErr}
		}
		req.Arguments = append(req.Arguments, arg)
	}
	attachmentValue, err := decoder.Decode()
	if err != nil {
		return Request{}, &ProtocolError{Message: "decode request attachments", Err: err}
	}
	attachments := map[string]any{}
	switch raw := attachmentValue.(type) {
	case map[any]any:
		for key, value := range raw {
			if key != nil && value != nil {
				attachments[stringify(key)] = value
			}
		}
	case map[string]any:
		for key, value := range raw {
			if value != nil {
				attachments[key] = value
			}
		}
	}
	req.Attachments = attachments
	return req, nil
}

func parameterCount(descriptor string) (int, error) {
	count := 0
	for index := 0; index < len(descriptor); {
		switch descriptor[index] {
		case '[':
			index++
			continue
		case 'L':
			end := index + 1
			for end < len(descriptor) && descriptor[end] != ';' {
				end++
			}
			if end >= len(descriptor) {
				return 0, &ProtocolError{Message: "unterminated object descriptor"}
			}
			index = end + 1
		case 'B', 'C', 'D', 'F', 'I', 'J', 'S', 'Z':
			index++
		default:
			return 0, &ProtocolError{Message: fmt.Sprintf("invalid parameter descriptor at byte %d", index)}
		}
		count++
	}
	return count, nil
}

func decodeFrameHeader(header []byte) (flags, status byte, requestID uint64, bodyLength uint32, err error) {
	if len(header) != HeaderLength {
		return 0, 0, 0, 0, &ProtocolError{Message: "frame header is truncated"}
	}
	if header[0] != magicHigh || header[1] != magicLow {
		return 0, 0, 0, 0, &ProtocolError{Message: "invalid magic"}
	}
	return header[2], header[3], binary.BigEndian.Uint64(header[4:12]), binary.BigEndian.Uint32(header[12:16]), nil
}

func decodeRemoteErrorResponse(flags, status byte, body []byte) *RemoteError {
	if len(body) == 0 {
		return &RemoteError{
			Status:  status,
			Message: "empty error response",
		}
	}
	serialization := flags & serialMask
	if serialization == 0 || serialization == serialHess2 {
		decoder := hessian2.NewDecoder(body)
		value, err := decoder.Decode()
		if err == nil {
			if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
				return &RemoteError{
					Status:  status,
					Message: text,
					Value:   value,
				}
			}
			if value != nil || len(body) > 1 {
				if extracted := extractReadableErrorText(body); extracted != "" {
					return &RemoteError{
						Status:  status,
						Message: extracted,
						Value:   value,
					}
				}
			}
			return &RemoteError{
				Status:  status,
				Message: stringify(value),
				Value:   value,
			}
		}
		if extracted := extractReadableErrorText(body); extracted != "" {
			return &RemoteError{
				Status:  status,
				Message: extracted,
			}
		}
		return &RemoteError{
			Status:  status,
			Message: fmt.Sprintf("response body could not be decoded: %v", err),
		}
	}
	if extracted := extractReadableErrorText(body); extracted != "" {
		return &RemoteError{
			Status:  status,
			Message: extracted,
		}
	}
	return &RemoteError{
		Status:  status,
		Message: fmt.Sprintf("non-hessian2 error response (serialization=%d, len=%d)", serialization, len(body)),
	}
}

func extractReadableErrorText(body []byte) string {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '"' {
		var decoded string
		if err := json.Unmarshal(trimmed, &decoded); err == nil && strings.TrimSpace(decoded) != "" {
			return strings.TrimSpace(decoded)
		}
	}
	var runs []string
	var current strings.Builder
	flush := func() {
		if text := strings.TrimSpace(current.String()); text != "" {
			runs = append(runs, text)
		}
		current.Reset()
	}
	for i := 0; i < len(body); {
		r, size := utf8.DecodeRune(body[i:])
		if (r == utf8.RuneError && size == 1) || (!unicode.IsPrint(r) && r != '\t' && r != '\n' && r != '\r') {
			flush()
			i += size
			continue
		}
		current.WriteRune(r)
		i += size
	}
	flush()
	if len(runs) == 0 {
		return ""
	}
	hasLongRun := false
	for _, run := range runs {
		if len(run) >= 4 {
			hasLongRun = true
			break
		}
	}
	if hasLongRun {
		filtered := runs[:0]
		for _, run := range runs {
			if len(run) >= 3 {
				filtered = append(filtered, run)
			}
		}
		if len(filtered) > 0 {
			runs = filtered
		}
	}
	return strings.Join(runs, " ")
}

func encodeHeartbeatResponse(requestID uint64, _ byte) []byte {
	frame := make([]byte, HeaderLength+1)
	frame[0] = magicHigh
	frame[1] = magicLow
	frame[2] = flagEvent | serialHess2
	frame[3] = responseOK
	binary.BigEndian.PutUint64(frame[4:12], requestID)
	binary.BigEndian.PutUint32(frame[12:16], 1)
	frame[HeaderLength] = hessianNull
	return frame
}

func readResponseBody(response Response) ([]byte, error) {
	if response.Status != responseOK {
		return nil, errors.New("dubbo response is not successful")
	}
	return resultBytes(response)
}

func readFrame(reader io.Reader, maxBody int) (flags, status byte, requestID uint64, body []byte, err error) {
	var header [HeaderLength]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return 0, 0, 0, nil, err
	}
	flags, status, requestID, bodyLength, err := decodeFrameHeader(header[:])
	if err != nil {
		return 0, 0, 0, nil, err
	}
	if maxBody <= 0 {
		return 0, 0, 0, nil, &ProtocolError{Message: fmt.Sprintf("invalid frame body limit %d", maxBody)}
	}
	if uint64(bodyLength) > uint64(maxBody) {
		return 0, 0, 0, nil, &ProtocolError{
			Message: fmt.Sprintf("frame body length %d exceeds limit %d", bodyLength, maxBody),
		}
	}
	body = make([]byte, int(bodyLength))
	if _, err := io.ReadFull(reader, body); err != nil {
		return 0, 0, 0, nil, err
	}
	return flags, status, requestID, body, nil
}
