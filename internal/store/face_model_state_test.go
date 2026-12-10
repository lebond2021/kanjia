package store

import (
	"context"
	"testing"
)

func vecOf(v float32, n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = v + float32(i)*0.001
	}
	return out
}

// On the first run after the upgrade there is no state row: the vectors that
// exist were made by whatever was installed then. They are adopted under the
// current file and the count is returned, so the assumption can be reported.
func TestLegacyVectorsAreAdoptedOnce(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	p, err := s.CreatePerson(ctx, "老王", "")
	if err != nil {
		t.Fatalf("person: %v", err)
	}
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.1, 128), "", "upload"); err != nil {
		t.Fatalf("face: %v", err)
	}

	if _, ok, err := s.GetFaceModelState(ctx, "sface-128"); err != nil || ok {
		t.Fatalf("state before adoption: ok=%v err=%v", ok, err)
	}
	n, err := s.AdoptLegacyFaces(ctx, "sface-128", "aaa")
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if n != 1 {
		t.Fatalf("adopted %d rows, want 1", n)
	}
	// Adoption is not repeatable into a different identity: the WHERE clause
	// only touches empty fingerprints, so a second call with another hash is a
	// no-op rather than a silent relabel.
	again, err := s.AdoptLegacyFaces(ctx, "sface-128", "bbb")
	if err != nil {
		t.Fatalf("adopt again: %v", err)
	}
	if again != 0 {
		t.Fatalf("second adoption touched %d rows, want 0", again)
	}
}

// The core of D2: after the recognizer file changes, old vectors stop taking
// part in matching — but they are not deleted, and the person keeps its name.
func TestChangedModelQuarantinesInsteadOfMixing(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	p, err := s.CreatePerson(ctx, "老王", "")
	if err != nil {
		t.Fatalf("person: %v", err)
	}

	// Vectors written under the first file.
	s.SetFaceModelFingerprint("sface-128", "fp-one")
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.2, 128), "", "upload"); err != nil {
		t.Fatalf("add face: %v", err)
	}
	if known, err := s.KnownFaces(ctx, "sface-128"); err != nil || len(known) != 1 {
		t.Fatalf("known under fp-one: %d %v", len(known), err)
	}

	// The file is replaced. New vectors carry the new identity; the old row
	// keeps its own and drops out of matching.
	s.SetFaceModelFingerprint("sface-128", "fp-two")
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.3, 128), "", "upload"); err != nil {
		t.Fatalf("add face 2: %v", err)
	}
	known, err := s.KnownFaces(ctx, "sface-128")
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("matching sees %d vectors, want only the new one", len(known))
	}

	total, usable, quarantined, err := s.FaceModelSplit(ctx, "sface-128", "fp-two")
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if total != 2 || usable != 1 || quarantined != 1 {
		t.Fatalf("split = total %d usable %d quarantined %d, want 2/1/1", total, usable, quarantined)
	}

	// Nothing was deleted: the person and both vectors are still there, so a
	// rebuild has something to rebuild and an operator can see what happened.
	faces, err := s.ListFaces(ctx, p.ID)
	if err != nil {
		t.Fatalf("list faces: %v", err)
	}
	if len(faces) != 2 {
		t.Fatalf("faces = %d, want 2 (quarantine must not delete)", len(faces))
	}
	persons, err := s.ListPersons(ctx)
	if err != nil || len(persons) != 1 {
		t.Fatalf("persons = %d (%v), want 1", len(persons), err)
	}
}

// An unknown identity matches only vectors that are equally unverified.
//
// The old behaviour was name-only matching, which mixed a fingerprinted vector
// into a space nobody could name. Two unknowns are at least the same kind of
// unknown; a vector whose producing file is known does not belong in a
// comparison whose current file is not.
func TestUnknownIdentityMatchesOnlyUnverifiedVectors(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	p, err := s.CreatePerson(ctx, "老王", "")
	if err != nil {
		t.Fatalf("person: %v", err)
	}
	// One vector with a known origin.
	s.SetFaceModelFingerprint("sface-128", "fp-one")
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.4, 128), "", "upload"); err != nil {
		t.Fatalf("face: %v", err)
	}
	// One vector written while the identity was unknown, which is the shape of
	// a row that predates fingerprints.
	s.SetFaceModelFingerprint("sface-128", "")
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.5, 128), "", "upload"); err != nil {
		t.Fatalf("legacy face: %v", err)
	}

	// "" means the identity could not be established.
	s.SetFaceModelFingerprint("sface-128", "")
	known, err := s.KnownFaces(ctx, "sface-128")
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("unknown identity matched %d vectors, want only the unverified one", len(known))
	}

	// A known identity matches its own vectors and nothing else.
	s.SetFaceModelFingerprint("sface-128", "fp-one")
	known, err = s.KnownFaces(ctx, "sface-128")
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("known identity matched %d vectors, want 1", len(known))
	}
}

func TestFaceModelStateRoundTrips(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	if _, ok, err := s.GetFaceModelState(ctx, "sface-128"); err != nil || ok {
		t.Fatalf("empty state: ok=%v err=%v", ok, err)
	}
	in := FaceModelState{Name: "sface-128", FP: "abc", Dim: 128, State: FaceModelOK, UpdatedMS: 1700000000000}
	if err := s.SaveFaceModelState(ctx, in); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, ok, err := s.GetFaceModelState(ctx, "sface-128")
	if err != nil || !ok {
		t.Fatalf("get: ok=%v err=%v", ok, err)
	}
	if got.FP != in.FP || got.Dim != in.Dim || got.State != in.State || got.UpdatedMS != in.UpdatedMS {
		t.Fatalf("round trip lost data: %+v", got)
	}
	// A change updates in place rather than inserting a second row.
	if err := s.SaveFaceModelState(ctx, FaceModelState{
		Name: "sface-128", FP: "def", Dim: 128, State: FaceModelChanged, UpdatedMS: 1700000001000,
	}); err != nil {
		t.Fatalf("save 2: %v", err)
	}
	got, _, _ = s.GetFaceModelState(ctx, "sface-128")
	if got.FP != "def" || got.State != FaceModelChanged {
		t.Fatalf("state not replaced: %+v", got)
	}
}

// Legacy vectors keep matching while the model is in the legacy state, and stop
// once an administrator confirms the identity. Without the second half the state
// would be decoration; without the first half an upgrade would silently stop
// recognising everybody.
func TestLegacyStateKeepsMatchingUntilConfirmed(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	p, err := s.CreatePerson(ctx, "老王", "")
	if err != nil {
		t.Fatalf("person: %v", err)
	}
	// Two vectors from before fingerprints existed.
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.4, 128), "", "upload"); err != nil {
		t.Fatalf("face: %v", err)
	}
	s.SetFaceModelFingerprint("sface-128", "fp-new")
	s.SetFaceModelLegacy("sface-128", true)

	known, err := s.KnownFaces(ctx, "sface-128")
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("legacy state matched %d vectors, want 1", len(known))
	}

	n, err := s.AdoptLegacyFaces(ctx, "sface-128", "fp-new")
	if err != nil || n != 1 {
		t.Fatalf("adopt = %d (%v), want 1", n, err)
	}
	s.SetFaceModelLegacy("sface-128", false)
	known, err = s.KnownFaces(ctx, "sface-128")
	if err != nil {
		t.Fatalf("known: %v", err)
	}
	if len(known) != 1 {
		t.Fatalf("confirmed state matched %d vectors, want 1", len(known))
	}
	if legacy, err := s.CountLegacyFaces(ctx, "sface-128"); err != nil || legacy != 0 {
		t.Fatalf("legacy left = %d (%v), want 0", legacy, err)
	}
}

// A same-name model swap quarantines vectors without changing their model name,
// so the rebuild path has to look at the fingerprint too. Otherwise those rows
// could never be repaired and FacesStale would keep reporting 0.
func TestStaleFacesIncludeSameNameOtherFingerprint(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	p, err := s.CreatePerson(ctx, "老王", "")
	if err != nil {
		t.Fatalf("person: %v", err)
	}
	s.SetFaceModelFingerprint("sface-128", "fp-old")
	if _, err := s.AddFace(ctx, p.ID, vecOf(0.4, 128), "", "upload"); err != nil {
		t.Fatalf("face: %v", err)
	}
	s.SetFaceModelFingerprint("sface-128", "fp-new")

	n, err := s.CountFacesWithOtherModel(ctx, "sface-128", "fp-new")
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 1 {
		t.Fatalf("stale count = %d, want the quarantined vector", n)
	}
	rows, err := s.FacesWithOtherModel(ctx, "sface-128", "fp-new")
	if err != nil || len(rows) != 1 {
		t.Fatalf("stale rows = %d (%v), want 1", len(rows), err)
	}
	// With no identity there is nothing to compare against, so nothing is stale.
	if n, err := s.CountFacesWithOtherModel(ctx, "sface-128", ""); err != nil || n != 0 {
		t.Fatalf("unknown identity reported %d stale (%v), want 0", n, err)
	}
}
