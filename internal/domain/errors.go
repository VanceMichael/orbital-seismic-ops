package domain

import "errors"

var (
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrInvalidTransition = errors.New("invalid state transition")
	ErrUnauthorized      = errors.New("unauthorized")
	ErrForbidden         = errors.New("forbidden")
	ErrExpired           = errors.New("expired")
	ErrLeaseLost         = errors.New("lease lost")
	ErrValidation        = errors.New("validation failed")
	ErrDependency        = errors.New("dependency unavailable")
	ErrPermanent         = errors.New("permanent failure")
)
