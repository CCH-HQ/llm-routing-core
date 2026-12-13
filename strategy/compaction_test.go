// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import (
	"testing"
	"time"
)

func TestCompactionSupportThresholds(t *testing.T) {
	cases := []struct {
		native, miss float64
		want         CompactionSupport
	}{
		{0, 0, CompactionUnknown},
		{2, 0, CompactionUnknown},
		{3, 0, CompactionSupported},
		{0, 2, CompactionUnknown},
		{0, 3, CompactionUnsupported},
		{3, 3, CompactionUnknown},
		{10, 1, CompactionSupported},
	}
	for _, c := range cases {
		e := CompactionEvidence{Native: c.native, Miss: c.miss}
		if got := e.Support(); got != c.want {
			t.Fatalf("native %v miss %v: support %s (P = %.4f), want %s", c.native, c.miss, got, e.NativeProbability(), c.want)
		}
	}
}

func TestCompactionMissIsNotAnAttempt(t *testing.T) {
	cell := CellKey{OrganizationID: "org", ProviderKeyID: "k", ModelID: "m", Operation: "conversation.responses.create"}
	miss := MomentsOf(Outcome{Cell: cell, Compaction: CompactionNativeMiss, Failed: true, DurationSeconds: 30, Basis: TimingBasisTTFB})
	if miss != (Moments{CompactMiss: 1}) {
		t.Fatalf("miss moments = %+v, want only one compaction miss", miss)
	}
	hit := MomentsOf(Outcome{Cell: cell, Compaction: CompactionNativeHit, DurationSeconds: 30, TTFBSeconds: 1, Basis: TimingBasisTTFB, OutputTokens: 300})
	if hit.Attempts != 1 || hit.Failures != 0 || hit.CompactNative != 1 || hit.CompactMiss != 0 {
		t.Fatalf("hit moments = %+v, want one successful attempt and one native compaction", hit)
	}
}

func TestCompactionUnsupportedDecaysBackToUnknown(t *testing.T) {
	var cell DecayedCell
	cell.Fold(30*time.Second, Moments{CompactMiss: 4}, TimingBasisTTFB)
	evidence := func() CompactionEvidence {
		return CompactionEvidence{Native: cell.CompactNative, Miss: cell.CompactMiss, RatePerHour: cell.CompactRatePerHour()}
	}
	if got := evidence().Support(); got != CompactionUnsupported {
		t.Fatalf("after 4 misses: %s, want unsupported", got)
	}
	elapsed := time.Duration(0)
	for evidence().Support() == CompactionUnsupported {
		cell.Fold(time.Minute, Moments{}, TimingBasisTTFB)
		elapsed += time.Minute
		if elapsed > 7*24*time.Hour {
			t.Fatal("the unsupported mark never decays")
		}
	}
	if evidence().Support() != CompactionUnknown {
		t.Fatalf("decayed evidence %+v: %s, want unknown", evidence(), evidence().Support())
	}
	if cell.Prunable() {
		t.Fatal("a cell still carrying compaction evidence must not be pruned")
	}
	if elapsed < time.Hour || elapsed > 24*time.Hour || cell.TauCompactSeconds != maxDecayTau.Seconds() {
		t.Fatalf("4 misses decay back to unknown after %v (tau %.0fs), want within a day and not within the hour", elapsed, cell.TauCompactSeconds)
	}
}

func TestCompactionEvidenceForAndFloor(t *testing.T) {
	subject := Subject{ModelID: "m", Operation: "conversation.responses.create"}
	snap := &Snapshot{Keys: map[string]Estimate{KeyID("k", subject): {CompactNative: 2, CompactRatePerHour: 4}}}
	got := snap.CompactionEvidenceFor("k", subject, Moments{CompactNative: 1})
	if got.Native != 3 || got.Miss != 0 || got.RatePerHour != 4 || got.Support() != CompactionSupported {
		t.Fatalf("evidence = %+v (%s)", got, got.Support())
	}
	if none := (*Snapshot)(nil).CompactionEvidenceFor("k", subject, Moments{}); none.Support() != CompactionUnknown {
		t.Fatalf("no snapshot: %s, want unknown", none.Support())
	}
	if f := CompactionExplorationFloor(0, 4); f != 0.25 {
		t.Fatalf("floor without data = %v, want 1/k", f)
	}
	if f := CompactionExplorationFloor(100, 4); f != MinExplorationRatePerHour/100 {
		t.Fatalf("floor = %v, want λ_min / Λ", f)
	}
}
