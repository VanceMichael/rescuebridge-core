package domain

import "errors"

var (
	ErrInvalid      = errors.New("invalid input")
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrUnauthorized = errors.New("unauthorized")
	ErrForbidden    = errors.New("forbidden")
	ErrExpired      = errors.New("expired")
	ErrUnavailable  = errors.New("temporarily unavailable")
	ErrVersion      = errors.New("version conflict")
	ErrIllegalState = errors.New("illegal state transition")
	ErrIdempotency  = errors.New("idempotency conflict")
	ErrPermanentJob = errors.New("permanent job failure")
)
