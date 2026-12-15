package session

import (
	"errors"

	"noone/internal/comm/carrier"
)

func normalizeTransportError(err error) error {
	if err == nil {
		return nil
	}
	var transport *carrier.TransportError
	if !errors.As(err, &transport) {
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
