package e2ee

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"maunium.net/go/mautrix/id"
)

// fakeStore is an in-memory Store.
type fakeStore struct {
	mu       sync.Mutex
	blob     []byte
	revision uint64
	saves    int
	loadErr  error
	saveErr  error
	// conflicts is how many saves find that another writer was first.
	conflicts int
	// fail, if set, is asked about each save before it is made. With an error,
	// apply says whether the blob is stored all the same.
	fail     func(attempt int) (apply bool, err error)
	attempts int
}

var _ Store = (*fakeStore)(nil)

func (s *fakeStore) Load(context.Context) ([]byte, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.blob), s.revision, s.loadErr
}

func (s *fakeStore) Save(_ context.Context, blob []byte, revision uint64) error {
	s.mu.Lock()
	s.attempts++
	attempt, fail := s.attempts, s.fail
	s.mu.Unlock()
	var apply bool
	var failure error
	if fail != nil {
		// Called without the lock, so that it may use the store.
		if apply, failure = fail(attempt); failure != nil && !apply {
			return failure
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return s.saveErr
	}
	if s.conflicts > 0 {
		s.conflicts--
		s.revision++
		return ErrConflict
	}
	if revision != s.revision {
		return ErrConflict
	}
	s.blob = slices.Clone(blob)
	s.revision++
	s.saves++
	return failure
}

func TestLoadEmptyStore(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}

	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if doc.state.Version != stateVersion || doc.state.UserID != "" || doc.state.Account != nil || doc.revision != 0 {
		t.Errorf("document = %+v at revision %d, want an empty state", doc.state, doc.revision)
	}
	if err := c.save(t.Context(), store, doc); err != nil {
		t.Fatal(err)
	}
	if store.saves != 0 {
		t.Errorf("an unchanged empty state was saved %d times", store.saves)
	}
}

func TestSaveOnlyWhenChanged(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}

	for i, userID := range []id.UserID{"@bot:example.org", "@bot:example.org", "@other:example.org"} {
		doc.state.UserID = userID
		if err := c.save(t.Context(), store, doc); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	if store.saves != 2 || doc.revision != 2 {
		t.Errorf("saves = %d, revision = %d, want 2 and 2", store.saves, doc.revision)
	}

	reloaded, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.state.UserID != "@other:example.org" || reloaded.revision != 2 {
		t.Errorf("reloaded %q at revision %d", reloaded.state.UserID, reloaded.revision)
	}
	if err := c.save(t.Context(), store, reloaded); err != nil {
		t.Fatal(err)
	}
	if store.saves != 2 {
		t.Errorf("an unchanged loaded state was saved again")
	}
}

func TestSaveConflict(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}
	first, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	first.state.UserID = "@first:example.org"
	second.state.UserID = "@second:example.org"

	if err := c.save(t.Context(), store, first); err != nil {
		t.Fatal(err)
	}
	if err := c.save(t.Context(), store, second); !errors.Is(err, ErrConflict) {
		t.Errorf("error = %v, want ErrConflict", err)
	}
	if second.revision != 0 {
		t.Errorf("revision after a failed save = %d, want 0", second.revision)
	}
}

func TestStoreErrorsAreWrapped(t *testing.T) {
	c := testCodec(t)
	boom := errors.New("boom")

	if _, err := c.load(t.Context(), &fakeStore{loadErr: boom}); !errors.Is(err, boom) {
		t.Errorf("load error = %v, want it to wrap %v", err, boom)
	}

	store := &fakeStore{saveErr: boom}
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	doc.state.UserID = "@bot:example.org"
	for range 2 { // a failed save must not count as saved
		if err := c.save(t.Context(), store, doc); !errors.Is(err, boom) {
			t.Errorf("save error = %v, want it to wrap %v", err, boom)
		}
	}
}

func TestLoadRejectsEmptyStateWithRevision(t *testing.T) {
	if _, err := testCodec(t).load(t.Context(), &fakeStore{revision: 3}); err == nil {
		t.Error("no error for a store that lost the state of revision 3")
	}
}

func TestLoadRejectsDamagedState(t *testing.T) {
	c, store := testCodec(t), &fakeStore{}
	doc, err := c.load(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	doc.state.UserID = "@bot:example.org"
	if err := c.save(t.Context(), store, doc); err != nil {
		t.Fatal(err)
	}

	if _, err := c.load(t.Context(), store); err != nil {
		t.Fatalf("the undamaged state does not load: %v", err)
	}
	good := store.blob
	flip := func(i int) []byte {
		blob := slices.Clone(good)
		blob[i] ^= 1
		return blob
	}
	for name, blob := range map[string][]byte{
		"unknown format version": flip(0),
		"changed nonce":          flip(1),
		"changed ciphertext":     flip(len(good) / 2),
		"changed tag":            flip(len(good) - 1),
		"truncated":              good[:len(good)-1],
		"version byte only":      good[:1],
		"not sealed":             []byte(`{"version":1,"user_id":"@evil:example.org"}`),
		"unknown inner version":  c.seal([]byte(`{"version":2}`)),
		"no inner version":       c.seal([]byte(`{}`)),
		"not JSON":               c.seal([]byte("not JSON")),
	} {
		if _, err := c.load(t.Context(), &fakeStore{blob: blob, revision: 1}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}

	other, err := newCodec([]byte("another pickle key of 32+ bytes!!"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.load(t.Context(), store); err == nil {
		t.Error("the state opened with another PickleKey")
	}
}
