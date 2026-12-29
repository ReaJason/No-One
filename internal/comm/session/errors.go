package session

import (
	"errors"

	"noone/internal/comm/carrier"
)

func normalizeTransportError(err error) error {
	if err == nil {
		return nil
	}
	transport, ok := errors.AsType[*carrier.TransportError](err)
	if !ok {
		return err
	}
	code, msg := carrier.NormalizeErrorCode(transport)
	return &carrier.TransportError{
		Code:       code,
		HTTPStatus: transport.HTTPStatus,
		Message:    msg,
		Err:        err,
	}
}
