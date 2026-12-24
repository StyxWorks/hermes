// Package e2ee adds opt-in end-to-end encryption to the Matrix provider of
// github.com/styxworks/hermes. It is a module of its own, so that a host that
// does not use it gets none of its dependencies.
//
// An Encryptor implements matrix.Encryptor. It sends only: it has no /sync loop
// and receives nothing.
//
// Before an Encryptor can encrypt, Setup cross-signs its device. That needs a
// device from a new login, and an account that already has cross-signing and a
// recovery key.
package e2ee
