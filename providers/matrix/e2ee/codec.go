package e2ee

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

// stateVersion is the format version of the stored state. It is the first byte
// of the sealed blob, authenticated as additional data, and is repeated inside
// the document.
const stateVersion = 1

// minPickleKeyBytes is the shortest PickleKey that is accepted.
const minPickleKeyBytes = 32

// codec seals the state for the Store and opens it again. Anyone who can write
// to the host's storage, but does not have the PickleKey, cannot read the state
// or put their own pins into it.
type codec struct {
	aead       cipher.AEAD // AES-256-GCM with a random nonce for each seal
	accountKey []byte      // for the libolm-format pickle of the Olm account
}

func newCodec(pickleKey []byte) (*codec, error) {
	if len(pickleKey) < minPickleKeyBytes {
		return nil, fmt.Errorf("e2ee: PickleKey must be at least %d bytes", minPickleKeyBytes)
	}
	stateKey, err := hkdf.Key(sha256.New, pickleKey, nil, "hermes matrix e2ee state", 32)
	if err != nil {
		return nil, fmt.Errorf("e2ee: derive the state key: %w", err)
	}
	accountKey, err := hkdf.Key(sha256.New, pickleKey, nil, "hermes matrix e2ee account", 32)
	if err != nil {
		return nil, fmt.Errorf("e2ee: derive the account key: %w", err)
	}
	block, err := aes.NewCipher(stateKey)
	if err != nil {
		return nil, fmt.Errorf("e2ee: set up the cipher: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("e2ee: set up the cipher: %w", err)
	}
	return &codec{aead: aead, accountKey: accountKey}, nil
}

// seal returns the blob to store for the document plain.
func (c *codec) seal(plain []byte) []byte {
	return c.aead.Seal([]byte{stateVersion}, nil, plain, []byte{stateVersion})
}

// open returns the document in a blob made by seal.
func (c *codec) open(blob []byte) ([]byte, error) {
	if blob[0] != stateVersion {
		return nil, errors.New("e2ee: the state has an unknown format version")
	}
	plain, err := c.aead.Open(nil, nil, blob[1:], blob[:1])
	if err != nil {
		return nil, errors.New("e2ee: the state does not open: wrong PickleKey or damaged data")
	}
	return plain, nil
}

// document is the state as loaded from a Store, with what is needed to save it.
type document struct {
	state    state
	revision uint64 // the revision that the next save replaces
	plain    []byte // the document as it is stored
}

// load reads the state from store. An empty Store gives an empty state.
func (c *codec) load(ctx context.Context, store Store) (*document, error) {
	blob, revision, err := store.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("e2ee: load the state: %w", err)
	}
	doc := &document{revision: revision}
	if len(blob) == 0 {
		// Starting over here would silently drop the pins.
		if revision != 0 {
			return nil, errors.New("e2ee: the store returned a revision but no state")
		}
		doc.state.Version = stateVersion
		if doc.plain, err = json.Marshal(&doc.state); err != nil {
			return nil, fmt.Errorf("e2ee: encode the state: %w", err)
		}
		return doc, nil
	}
	if doc.plain, err = c.open(blob); err != nil {
		return nil, err
	}
	// The JSON error is not wrapped: it can quote the state.
	if json.Unmarshal(doc.plain, &doc.state) != nil {
		return nil, errors.New("e2ee: the state is not a valid document")
	}
	if doc.state.Version != stateVersion {
		return nil, errors.New("e2ee: the state has an unknown format version")
	}
	return doc, nil
}

// save writes doc to store, unless it is unchanged. It returns ErrConflict,
// wrapped, if another writer saved since doc was loaded.
func (c *codec) save(ctx context.Context, store Store, doc *document) error {
	// encoding/json sorts map keys, so an unchanged state gives equal bytes.
	plain, err := json.Marshal(&doc.state)
	if err != nil {
		return fmt.Errorf("e2ee: encode the state: %w", err)
	}
	if bytes.Equal(plain, doc.plain) {
		return nil
	}
	if err := store.Save(ctx, c.seal(plain), doc.revision); err != nil {
		return fmt.Errorf("e2ee: save the state: %w", err)
	}
	doc.revision++
	doc.plain = plain
	return nil
}
