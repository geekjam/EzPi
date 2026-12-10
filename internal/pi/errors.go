// Package pi implements the pi-compatible data formats ezpi shares with pi
// agent: session entries, messages, and the names of the files pi reads.
package pi

import "errors"

// Sentinel errors from Standards.md §2. They live in this low level package so
// that both the configuration layer and the provider adapters can wrap them
// without importing each other.
var (
	// ErrNoCredentials reports a missing or unusable API credential.
	ErrNoCredentials = errors.New("no credentials")
	// ErrUnsupportedAPI reports a provider using an API ezpi does not implement.
	ErrUnsupportedAPI = errors.New("unsupported api")
	// ErrUnsupportedAuth reports a credential type ezpi cannot use, such as OAuth.
	ErrUnsupportedAuth = errors.New("unsupported auth method")
	// ErrContextOverflow reports a request that does not fit the model window.
	ErrContextOverflow = errors.New("context overflow")
)
