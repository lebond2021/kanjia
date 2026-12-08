package store

import (
	"context"
	"testing"
)

// A label is an upsert: the operator may change their mind about the same
// candidate, and the sweep must see one row, not two.
func TestSetFaceLabelReplacesTheOldVerdict(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	if err := s.SetFaceLabel(ctx, 7, 0); err != nil {
		t.Fatalf("set negative: %v", err)
	}
	if err := s.SetFaceLabel(ctx, 7, 42); err != nil {
		t.Fatalf("set positive: %v", err)
	}
	labels, err := s.ListFaceLabels(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(labels) != 1 {
		t.Fatalf("want 1 label, got %d", len(labels))
	}
	if labels[0].CandidateID != 7 || labels[0].PersonID != 42 {
		t.Fatalf("unexpected label: %+v", labels[0])
	}
	if labels[0].TSMS <= 0 {
		t.Fatalf("label has no timestamp: %+v", labels[0])
	}
}

func TestSetFaceLabelIgnoresAnEmptyCandidate(t *testing.T) {
	s := openTemp(t)
	ctx := context.Background()
	if err := s.SetFaceLabel(ctx, 0, 3); err != nil {
		t.Fatalf("set: %v", err)
	}
	labels, err := s.ListFaceLabels(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(labels) != 0 {
		t.Fatalf("a zero candidate must not be stored, got %+v", labels)
	}
}
