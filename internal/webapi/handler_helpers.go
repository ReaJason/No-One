package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"noone/internal/app"
)

type jsonDecodeOptions struct {
	maxBytes        int64
	allowEmpty      bool
	useNumber       bool
	enforceMaxBytes bool
}

var (
	decodeStandard = jsonDecodeOptions{maxBytes: 4 << 20}
	decodeOptional = jsonDecodeOptions{maxBytes: 1 << 20, allowEmpty: true}
)

func decodeLimit(maxBytes int64) jsonDecodeOptions {
	return jsonDecodeOptions{maxBytes: maxBytes, enforceMaxBytes: true}
}

func decodeNumberLimit(maxBytes int64) jsonDecodeOptions {
	return jsonDecodeOptions{maxBytes: maxBytes, useNumber: true}
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, opts jsonDecodeOptions) error {
	if opts.allowEmpty && (r.Body == nil || r.ContentLength == 0) {
		return nil
	}
	if r.Body == nil {
		return io.EOF
	}
	var reader io.Reader = r.Body
	if opts.maxBytes > 0 {
		if opts.enforceMaxBytes {
			r.Body = http.MaxBytesReader(w, r.Body, opts.maxBytes)
			reader = r.Body
		} else {
			reader = io.LimitReader(r.Body, opts.maxBytes)
		}
	}
	defer r.Body.Close()
	dec := json.NewDecoder(reader)
	if opts.useNumber {
		dec.UseNumber()
	}
	err := dec.Decode(dst)
	if opts.allowEmpty && errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	return decodeJSONBody(nil, r, dst, decodeOptional)
}

func decodeJSONOrWriteErr(w http.ResponseWriter, r *http.Request, dst any, opts jsonDecodeOptions, tooLargeMsg string) bool {
	if err := decodeJSONBody(w, r, dst, opts); err != nil {
		if tooLargeMsg != "" {
			if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
				writeErrCode(w, http.StatusRequestEntityTooLarge, "payload_too_large", tooLargeMsg)
				return false
			}
		}
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return false
	}
	return true
}

type actionEnvelopeOptions struct {
	decode        jsonDecodeOptions
	mergeTopLevel bool
}

func actionEnvelopeLimit(maxBytes int64, allowEmpty bool) actionEnvelopeOptions {
	return actionEnvelopeOptions{
		decode: jsonDecodeOptions{
			maxBytes:        maxBytes,
			allowEmpty:      allowEmpty,
			enforceMaxBytes: true,
		},
	}
}

// decodeActionEnvelopeWithOptions decodes either {"action":"...","args":{...}}
// or a flat JSON object. When mergeTopLevel is true, top-level keys take
// precedence over args and non-object non-null args fail decoding.
func decodeActionEnvelopeWithOptions(w http.ResponseWriter, r *http.Request, dst any, opts actionEnvelopeOptions) error {
	var raw map[string]json.RawMessage
	if err := decodeJSONBody(w, r, &raw, opts.decode); err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	if argsRaw, hasArgs := raw["args"]; hasArgs {
		trimmed := strings.TrimSpace(string(argsRaw))
		if opts.mergeTopLevel {
			if len(argsRaw) > 0 && string(argsRaw) != "null" {
				var nested map[string]json.RawMessage
				if err := json.Unmarshal(argsRaw, &nested); err != nil {
					return err
				}
				for k, v := range nested {
					if k == "action" {
						continue
					}
					if _, exists := raw[k]; !exists {
						raw[k] = v
					}
				}
				delete(raw, "args")
			}
		} else if strings.HasPrefix(trimmed, "{") {
			var inner map[string]json.RawMessage
			if err := json.Unmarshal(argsRaw, &inner); err != nil {
				return err
			}
			if actRaw, hasAct := raw["action"]; hasAct {
				if _, already := inner["action"]; !already {
					inner["action"] = actRaw
				}
			}
			raw = inner
		}
	}
	merged, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(merged, dst)
}

func decodeActionEnvelopeOrWriteErr(w http.ResponseWriter, r *http.Request, dst any, opts actionEnvelopeOptions) bool {
	if err := decodeActionEnvelopeWithOptions(w, r, dst, opts); err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return false
	}
	return true
}

func parseTimeParam(name, raw string, allowDateOnly, endOfDay bool) (time.Time, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, "", nil
	}
	if t, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
		return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
	}
	if t, err := time.Parse(time.RFC3339, trimmed); err == nil {
		return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
	}
	if allowDateOnly {
		if t, err := time.Parse("2006-01-02", trimmed); err == nil {
			if endOfDay {
				t = t.Add(24*time.Hour - time.Nanosecond)
			}
			return t.UTC(), t.UTC().Format(time.RFC3339Nano), nil
		}
		return time.Time{}, "", fmt.Errorf("%s must be a valid RFC3339 timestamp or YYYY-MM-DD date", name)
	}
	return time.Time{}, "", fmt.Errorf("%s must be a valid RFC3339 timestamp", name)
}

func parseTimeRangeQuery(q url.Values, allowDateOnly bool) (string, string, error) {
	rawFrom := strings.TrimSpace(q.Get("from"))
	if rawFrom == "" {
		rawFrom = strings.TrimSpace(q.Get("since"))
	}
	rawTo := strings.TrimSpace(q.Get("to"))
	if rawTo == "" {
		rawTo = strings.TrimSpace(q.Get("until"))
	}
	fromTime, normFrom, err := parseTimeParam("from", rawFrom, allowDateOnly, false)
	if err != nil {
		return "", "", err
	}
	toTime, normTo, err := parseTimeParam("to", rawTo, allowDateOnly, true)
	if err != nil {
		return "", "", err
	}
	if !fromTime.IsZero() && !toTime.IsZero() && fromTime.After(toTime) {
		return "", "", fmt.Errorf("from must be earlier than or equal to to")
	}
	return normFrom, normTo, nil
}

func parsePaginationQuery(r *http.Request, defaultLimit int, allowZeroLimit bool) (int, int, error) {
	limit := defaultLimit
	offset := 0
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if allowZeroLimit {
			if err != nil || v < 0 {
				return 0, 0, errors.New("limit must be a non-negative integer")
			}
		} else if err != nil || v <= 0 {
			return 0, 0, errors.New("limit must be a positive integer")
		}
		limit = v
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return 0, 0, errors.New("offset must be a non-negative integer")
		}
		offset = v
	}
	return limit, offset, nil
}

func parseLimitOrWriteErr(w http.ResponseWriter, r *http.Request, defaultLimit int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return defaultLimit, true
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", "limit must be a positive integer")
		return 0, false
	}
	return v, true
}

func parsePaginationOrWriteErr(w http.ResponseWriter, r *http.Request, defaultLimit int, allowZeroLimit bool) (int, int, bool) {
	limit, offset, err := parsePaginationQuery(r, defaultLimit, allowZeroLimit)
	if err != nil {
		writeErrCode(w, http.StatusBadRequest, "invalid_input", err.Error())
		return 0, 0, false
	}
	return limit, offset, true
}

func writeResult(w http.ResponseWriter, status int, resp any, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, status, resp)
}

func writeKeyedResult(w http.ResponseWriter, status int, key string, resp any, err error) {
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, status, map[string]any{key: resp})
}

func writeOKResult(w http.ResponseWriter, err error) {
	writeResult(w, http.StatusOK, map[string]any{"ok": true}, err)
}

func siteActionHandler[In, Out any](maxBytes int64, allowEmpty bool, fn func(context.Context, app.Actor, string, In) (Out, error)) http.HandlerFunc {
	opts := actionEnvelopeLimit(maxBytes, allowEmpty)
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		if !decodeActionEnvelopeOrWriteErr(w, r, &in, opts) {
			return
		}
		resp, err := fn(r.Context(), app.AdminActor(), r.PathValue("id"), in)
		writeResult(w, http.StatusOK, resp, err)
	}
}

func jsonHandler[In, Out any](opts jsonDecodeOptions, status int, key, tooLargeMsg string, fn func(context.Context, *http.Request, In) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		if !decodeJSONOrWriteErr(w, r, &in, opts, tooLargeMsg) {
			return
		}
		resp, err := fn(r.Context(), r, in)
		if key != "" {
			writeKeyedResult(w, status, key, resp, err)
			return
		}
		writeResult(w, status, resp, err)
	}
}

func siteJSONHandler[In, Out any](opts jsonDecodeOptions, status int, key string, fn func(context.Context, app.Actor, string, In) (Out, error)) http.HandlerFunc {
	return jsonHandler(opts, status, key, "", func(ctx context.Context, r *http.Request, in In) (Out, error) {
		return fn(ctx, app.AdminActor(), r.PathValue("id"), in)
	})
}

func siteSubJSONHandler[In, Out any](opts jsonDecodeOptions, subParam string, status int, key string, fn func(context.Context, app.Actor, string, string, In) (Out, error)) http.HandlerFunc {
	return jsonHandler(opts, status, key, "", func(ctx context.Context, r *http.Request, in In) (Out, error) {
		return fn(ctx, app.AdminActor(), r.PathValue("id"), r.PathValue(subParam), in)
	})
}

func actorJSONHandler[In, Out any](opts jsonDecodeOptions, status int, key string, fn func(context.Context, app.Actor, In) (Out, error)) http.HandlerFunc {
	return jsonHandler(opts, status, key, "", func(ctx context.Context, _ *http.Request, in In) (Out, error) {
		return fn(ctx, app.AdminActor(), in)
	})
}

func siteGetHandler[Out any](key string, fn func(context.Context, string) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := fn(r.Context(), r.PathValue("id"))
		if key != "" {
			writeKeyedResult(w, http.StatusOK, key, resp, err)
			return
		}
		writeResult(w, http.StatusOK, resp, err)
	}
}

func siteActorHandler[Out any](key string, fn func(context.Context, app.Actor, string) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := fn(r.Context(), app.AdminActor(), r.PathValue("id"))
		if key != "" {
			writeKeyedResult(w, http.StatusOK, key, resp, err)
			return
		}
		writeResult(w, http.StatusOK, resp, err)
	}
}

func siteSubGetHandler[Out any](subParam, key string, fn func(context.Context, string, string) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := fn(r.Context(), r.PathValue("id"), r.PathValue(subParam))
		if key != "" {
			writeKeyedResult(w, http.StatusOK, key, resp, err)
			return
		}
		writeResult(w, http.StatusOK, resp, err)
	}
}

func siteSubActorHandler[Out any](subParam, key string, fn func(context.Context, app.Actor, string, string) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := fn(r.Context(), app.AdminActor(), r.PathValue("id"), r.PathValue(subParam))
		if key != "" {
			writeKeyedResult(w, http.StatusOK, key, resp, err)
			return
		}
		writeResult(w, http.StatusOK, resp, err)
	}
}

func ctxGetHandler[Out any](key string, fn func(context.Context) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		resp, err := fn(r.Context())
		if key != "" {
			writeKeyedResult(w, http.StatusOK, key, resp, err)
			return
		}
		writeResult(w, http.StatusOK, resp, err)
	}
}

func siteListLimitHandler[Out any](defaultLimit int, key string, fn func(context.Context, string, int) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit, ok := parseLimitOrWriteErr(w, r, defaultLimit)
		if !ok {
			return
		}
		resp, err := fn(r.Context(), r.PathValue("id"), limit)
		writeKeyedResult(w, http.StatusOK, key, resp, err)
	}
}

func voidHandler(okBody map[string]any, fn func(context.Context, *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeResult(w, http.StatusOK, okBody, fn(r.Context(), r))
	}
}
