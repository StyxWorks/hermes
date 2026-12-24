// Package e2ee adds opt-in end-to-end encryption to the Matrix provider of
// github.com/styxworks/hermes. It is a module of its own, so that a host that
// does not use it gets none of its dependencies.
//
// The package is not complete: it defines the Store that a host implements, but
// does not yet provide an implementation of matrix.Encryptor.
package e2ee
