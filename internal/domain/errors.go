package domain

import "errors"

var (
	// ErrNotFound means the requested record does not exist.
	ErrNotFound = errors.New("record not found")

	// ErrInvalidInput means the caller sent data that can never be accepted.
	ErrInvalidInput = errors.New("invalid input")

	// ErrJudgeUnavailable means the model service could not answer at all
	// (not running, model not installed, overloaded). It says nothing about the
	// record that was being judged.
	ErrJudgeUnavailable = errors.New("judge unavailable")
)
