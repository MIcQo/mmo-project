package db

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func reload(t *testing.T, pool *pgxpool.Pool, ch Character) Character {
	t.Helper()
	loaded, err := LoadCharacter(context.Background(), pool, ch.AccountID, ch.ID)
	if err != nil {
		t.Fatalf("load character: %v", err)
	}
	return loaded
}

func progressFor(ch Character, version int64, level int, exp int64) CharacterProgress {
	return CharacterProgress{
		CharID: ch.ID, Version: version, X: ch.X, Y: ch.Y, Level: level, Exp: exp,
		ST: ch.ST, HT: ch.HT, DX: ch.DX, IQ: ch.IQ, StatusPoints: ch.StatusPoints,
		MaxHP: ch.MaxHP, MaxSP: ch.MaxSP, HP: ch.MaxHP, SP: ch.MaxSP,
	}
}

func TestCreateCharacterStoresProgressionAndLoadReadsItBack(t *testing.T) {
	pool := testPool(t)
	ch := newTestCharacter(t, pool, "progression")
	got := reload(t, pool, ch)

	want := Character{Level: 1, Exp: 0, ST: 6, HT: 4, DX: 3, IQ: 3, StatusPoints: 0,
		HP: 796, MaxHP: 796, SP: 304, MaxSP: 304, ProgressVersion: 0}
	if got.Level != want.Level || got.Exp != want.Exp ||
		got.ST != want.ST || got.HT != want.HT || got.DX != want.DX || got.IQ != want.IQ ||
		got.StatusPoints != want.StatusPoints ||
		got.HP != want.HP || got.MaxHP != want.MaxHP || got.SP != want.SP || got.MaxSP != want.MaxSP ||
		got.ProgressVersion != want.ProgressVersion {
		t.Fatalf("fresh character loaded as %+v", got)
	}
	list, err := ListCharacters(context.Background(), pool, ch.AccountID)
	if err != nil || len(list) != 1 || list[0].MaxSP != 304 || list[0].ST != 6 {
		t.Fatalf("ListCharacters = %+v, %v", list, err)
	}
}

// Eight critical workers can apply two snapshots for one character in either
// order. The version is what makes the older one a no-op.
func TestProgressWriteIsVersionGuarded(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "version")

	applied, rowVersion, err := SaveCharacterProgress(ctx, pool, progressFor(ch, 2, 3, 10))
	if err != nil || !applied || rowVersion != 2 {
		t.Fatalf("first snapshot: applied %v, row version %d, err %v", applied, rowVersion, err)
	}
	applied, rowVersion, err = SaveCharacterProgress(ctx, pool, progressFor(ch, 1, 2, 500))
	if err != nil {
		t.Fatalf("stale snapshot errored: %v", err)
	}
	if applied {
		t.Fatal("a snapshot with an older version was applied")
	}
	// The refusal reports what the row holds, so a caller that is merely
	// behind can climb past it.
	if rowVersion != 2 {
		t.Fatalf("refused snapshot reported row version %d, want 2", rowVersion)
	}
	if got := reload(t, pool, ch); got.Level != 3 || got.Exp != 10 || got.ProgressVersion != 2 {
		t.Fatalf("after a stale write: level %d exp %d version %d, want 3 10 2", got.Level, got.Exp, got.ProgressVersion)
	}
	// The same version twice is a replay, not progress.
	if applied, _, _ = SaveCharacterProgress(ctx, pool, progressFor(ch, 2, 4, 0)); applied {
		t.Fatal("a snapshot with an equal version was applied")
	}
}

// The lossy checkpoint is guarded on the level the zone believed the character
// had: a stale one can move the position and nothing else.
func TestLossyCheckpointNeverRegressesExpOrTouchesLevel(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "lossy")

	snap := progressFor(ch, 1, 2, 10)
	snap.HP, snap.SP = 500, 100
	if applied, _, err := SaveCharacterProgress(ctx, pool, snap); err != nil || !applied {
		t.Fatalf("progress: %v %v", applied, err)
	}

	// Queued before the level-up, applied after it: the wrong level.
	if err := SaveCharacterState(ctx, pool, CharacterState{CharID: ch.ID, X: 7, Y: 8, HP: 5, SP: 1, Level: 1, Exp: 999}); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	got := reload(t, pool, ch)
	if got.Level != 2 || got.Exp != 10 || got.HP != 500 || got.SP != 100 {
		t.Fatalf("a stale checkpoint changed level/exp/vitals: %+v", got)
	}
	if got.X != 7 || got.Y != 8 {
		t.Fatalf("a stale checkpoint did not move the position: %+v", got)
	}

	// Right level, older exp: vitals move, exp does not go backwards.
	if err := SaveCharacterState(ctx, pool, CharacterState{CharID: ch.ID, X: 7, Y: 8, HP: 400, SP: 90, Level: 2, Exp: 5}); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	got = reload(t, pool, ch)
	if got.Exp != 10 || got.HP != 400 || got.SP != 90 {
		t.Fatalf("a same-level checkpoint with older exp: %+v", got)
	}

	// Right level, newer exp: it lands.
	if err := SaveCharacterState(ctx, pool, CharacterState{CharID: ch.ID, X: 7, Y: 8, HP: 400, SP: 90, Level: 2, Exp: 20}); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if got = reload(t, pool, ch); got.Exp != 20 {
		t.Fatalf("a newer exp did not land: %+v", got)
	}
}

// An allocation's snapshot can carry an exp older than a checkpoint that
// already committed at the same level; the larger one stays. A new level
// always takes the snapshot's exp, because it is a remainder, not a total.
func TestProgressWriteKeepsALargerExpAtTheSameLevel(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	ch := newTestCharacter(t, pool, "greatest")

	if applied, _, err := SaveCharacterProgress(ctx, pool, progressFor(ch, 1, 2, 10)); err != nil || !applied {
		t.Fatalf("progress v1: %v %v", applied, err)
	}
	if err := SaveCharacterState(ctx, pool, CharacterState{CharID: ch.ID, Level: 2, Exp: 80}); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if applied, _, err := SaveCharacterProgress(ctx, pool, progressFor(ch, 2, 2, 50)); err != nil || !applied {
		t.Fatalf("progress v2: %v %v", applied, err)
	}
	if got := reload(t, pool, ch); got.Exp != 80 || got.ProgressVersion != 2 {
		t.Fatalf("same-level snapshot regressed exp: %+v", got)
	}
	if applied, _, err := SaveCharacterProgress(ctx, pool, progressFor(ch, 3, 3, 5)); err != nil || !applied {
		t.Fatalf("progress v3: %v %v", applied, err)
	}
	if got := reload(t, pool, ch); got.Level != 3 || got.Exp != 5 {
		t.Fatalf("a level-up snapshot did not take its remainder: %+v", got)
	}
}
