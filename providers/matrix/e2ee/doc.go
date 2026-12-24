// Package e2ee adds opt-in end-to-end encryption to the Matrix provider of
// github.com/styxworks/hermes. It is a module of its own, so that a host that
// does not use it gets none of its dependencies.
//
// An Encryptor implements matrix.Encryptor. It sends only: it has no /sync loop
// and receives nothing.
//
// The package is not complete: it does not yet set up a device, which an
// Encryptor needs before it can encrypt.
package e2ee
